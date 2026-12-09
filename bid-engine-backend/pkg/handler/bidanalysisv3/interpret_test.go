package bidanalysisv3

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"bid-engine/pkg/db/model"
	repollm "bid-engine/pkg/repo/llm"
)

func TestIsClauseNoiseTitle(t *testing.T) {
	cases := []struct {
		title string
		want  bool
	}{
		{"剔除：正文片段", true},
		{"剔除：目录", true},
		{"排除：页眉页脚", true},
		{"删除：模板重复内容", true},
		{"忽略：过渡段落", true},
		{"跳过：非条款内容", true},
		{"非条款：章节说明", true},
		{"无关：封面页", true},
		{"目录与页码说明", true},
		{"正文片段", true},
		{"投标保证金提交要求", false},
		{"第一章 总则", false},
		{"履约保函开具时限", false},
	}
	for _, tc := range cases {
		require.Equalf(t, tc.want, isClauseNoiseTitle(tc.title), "title=%q", tc.title)
	}
}

func TestParseInterpretationResponse(t *testing.T) {
	content := `{"items":[
		{"item_id":0,"interpretation":"投标人须在开标前递交保证金"},
		{"item_id":1,"interpretation":"   "},
		{"item_id":2,"interpretation":"AI 判断：本项目未披露分标段金额"}
	]}`
	got, err := parseInterpretationResponse(content)
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, "投标人须在开标前递交保证金", got[0])
	require.Equal(t, "AI 判断：本项目未披露分标段金额", got[2])
	_, ok := got[1]
	require.False(t, ok, "空白解读应被忽略")
}

func TestParseInterpretationResponseIgnoresUnknownKeysLocally(t *testing.T) {
	result, err := parseInterpretationResponse(`{"items":[{"item_id":0,"interpretation":"x","extra":1}]}`)
	require.NoError(t, err)
	require.Equal(t, "x", result[0])
}

func TestParseInterpretationResponseRejectsOversizedText(t *testing.T) {
	long := strings.Repeat("很长的解读", 300)
	_, err := parseInterpretationResponse(`{"items":[{"item_id":0,"interpretation":"` + long + `"}]}`)
	require.Error(t, err)
}

func TestRunInterpretationBranchesRunsConcurrently(t *testing.T) {
	var active int32
	var maxActive int32
	start := make(chan struct{})
	branch := func(context.Context) error {
		current := atomic.AddInt32(&active, 1)
		for {
			observed := atomic.LoadInt32(&maxActive)
			if current <= observed || atomic.CompareAndSwapInt32(&maxActive, observed, current) {
				break
			}
		}
		<-start
		atomic.AddInt32(&active, -1)
		return nil
	}
	var once sync.Once
	go func() {
		for atomic.LoadInt32(&active) < 2 {
			time.Sleep(time.Millisecond)
		}
		once.Do(func() { close(start) })
	}()
	require.NoError(t, runInterpretationBranches(context.Background(), branch, branch))
	require.Equal(t, int32(2), maxActive)
}

func TestExtractionPromptBansTichiMarkerClauses(t *testing.T) {
	specs := &extractionSpecs{list: []systemFieldSpec{{FieldKey: "project_name", DisplayName: "项目名称", CategoryKey: "project_parties", ValueType: "text"}}, index: map[string]systemFieldSpec{}}
	prompt := buildExtractionSystemPrompt(specs, "chapter")
	require.Contains(t, prompt, "剔除")
	require.Contains(t, prompt, "非条款内容")
}

func TestClauseExtractionPromptOmitsFixedFieldCatalog(t *testing.T) {
	specs := &extractionSpecs{list: []systemFieldSpec{{FieldKey: "project_name", DisplayName: "项目名称", CategoryKey: "project_parties", ValueType: "text"}}}
	prompt := buildExtractionSystemPrompt(specs, "clauses")
	require.NotContains(t, prompt, "project_name")
	require.Contains(t, prompt, "本轮不提取字段")
}

func TestIsFieldLikeClauseRejectsFieldKeyProjection(t *testing.T) {
	specs := &extractionSpecs{index: map[string]systemFieldSpec{"project_name": {FieldKey: "project_name", DisplayName: "项目名称"}}}
	require.True(t, isFieldLikeClause(extractedClause{Title: "项目名称", Content: "project_name"}, specs))
	require.True(t, isFieldLikeClause(extractedClause{Title: "企业营业执照复印件", Content: "企业营业执照复印件"}, specs))
	require.False(t, isFieldLikeClause(extractedClause{Title: "递交截止时间", Content: "投标文件须于17时前递交"}, specs))
}

func TestFieldRowCarriesAiInterpretation(t *testing.T) {
	row := buildFieldRow(&model.BidAnalysisV3Field{ID: 1, FieldKey: "project_name", AiInterpretation: "AI 解读内容"}, nil)
	require.Equal(t, "AI 解读内容", row["ai_interpretation"])
}

func TestClauseRowCarriesAiInterpretation(t *testing.T) {
	row := buildClauseRow(&model.BidAnalysisV3Clause{ID: 1, Title: "条款", AiInterpretation: "条款 AI 解读"}, nil)
	require.Equal(t, "条款 AI 解读", row["ai_interpretation"])
}

func TestInterpretationUses8192OutputCapAndSmallerProviderSetting(t *testing.T) {
	require.Equal(t, 8192, llmOutputCapInterpret)
	require.Equal(t, 8192, resolveMaxOutput(0, llmOutputCapInterpret))
	require.Equal(t, 2048, resolveMaxOutput(2048, llmOutputCapInterpret))
}

func TestFieldInterpretationPayloadIncludesFullDocumentAndNotFoundField(t *testing.T) {
	fields := []*model.BidAnalysisV3Field{
		{ID: 1, FieldKey: "project_name", DisplayName: "项目名称", ExtractStatus: "found"},
		{ID: 2, FieldKey: "deadline", DisplayName: "投标截止时间", ExtractStatus: "not_found"},
	}
	payload, err := marshalFieldInterpretationPayload(fields, map[int64]fieldInterpretationValues{1: {Current: "标擎项目", Active: []string{"标擎项目"}, HasValue: true}}, "[BLOCK block_ref=b-full page=9]\n全文唯一证据")
	require.NoError(t, err)
	require.Contains(t, payload, "全文唯一证据")
	require.Contains(t, payload, `"extract_status":"not_found"`)
	require.Contains(t, payload, `"current_value":""`)
}

func TestClauseInterpretationPayloadKeepsCompleteContentAndFullDocument(t *testing.T) {
	content := strings.Repeat("完整条款正文", 300)
	payload, err := marshalClauseInterpretationPayload([]*model.BidAnalysisV3Clause{{ID: 1, Title: "履约要求", Content: content}}, map[int64]string{}, "全文背景")
	require.NoError(t, err)
	require.Contains(t, payload, content)
	require.Contains(t, payload, "全文背景")
}

func TestFormatFieldInterpretationPreservesNotFoundAndFlagsConflict(t *testing.T) {
	notFound := formatFieldInterpretation(fieldInterpretationItem{ItemID: 0, InterpretedValue: "模型臆测", Explanation: "原文没有明确期限", Relation: "not_found"}, true, false)
	require.Equal(t, "说明：原文没有明确期限", notFound)

	conflict := formatFieldInterpretation(fieldInterpretationItem{ItemID: 1, InterpretedValue: "2026年1月1日", Explanation: "日期来源不同", Relation: "conflict"}, false, false)
	require.Contains(t, conflict, " 2026年1月1日")
	require.Contains(t, conflict, "与已提取值不一致，需核验")
}

func TestFormatFieldInterpretationDoesNotTreatModelNotFoundAsAbsenceForExtractedField(t *testing.T) {
	got := formatFieldInterpretation(fieldInterpretationItem{ItemID: 1, InterpretedValue: "", Explanation: "模型未定位", Relation: "not_found"}, false, true)
	require.NotContains(t, got, "")
	require.Contains(t, got, "与已提取值不一致，需核验")
}

func TestFormatFieldInterpretationUsesActiveValueAsAuthorityEvenWithStaleNotFoundStatus(t *testing.T) {
	got := formatFieldInterpretation(fieldInterpretationItem{Explanation: "与已提取值不一致", Relation: "not_found"}, true, true)
	require.NotContains(t, got, "")
	require.Contains(t, got, "与已提取值不一致")
	require.Contains(t, got, "需核验")
}

func TestOrderedUniqueClauseInsightsRetainsDistinctInsightsInOrder(t *testing.T) {
	insights := orderedUniqueClauseInsights([]string{"第一段风险。", "第二段时限。", "第一段风险。"})
	require.Equal(t, []string{"第一段风险", "第二段时限"}, insights)
}

func TestOrderedUniqueClauseInsightsCollectsOverflowWithoutDroppingLaterConstraints(t *testing.T) {
	insights := orderedUniqueClauseInsights([]string{
		"第一约束" + strings.Repeat("甲", 600) + "。",
		"第二约束" + strings.Repeat("乙", 600) + "。",
		"第三约束" + strings.Repeat("丙", 600) + "。",
	})
	require.Len(t, insights, 3)
	require.Contains(t, insights[0], "第一约束")
	require.Contains(t, insights[1], "第二约束")
	require.Contains(t, insights[2], "第三约束")
}

func TestOrderedUniqueClauseInsightsDoesNotPanicOrDropTailWithOverThousandInsights(t *testing.T) {
	items := make([]string, 1001)
	for index := range items {
		items[index] = fmt.Sprintf("约束-%04d", index)
	}
	var insights []string
	require.NotPanics(t, func() { insights = orderedUniqueClauseInsights(items) })
	require.Len(t, insights, 1001)
	require.Equal(t, "约束-0000", insights[0])
	require.Equal(t, "约束-1000", insights[1000])
}

func TestInterpretationRequestInputTokensFitsResolvedBudgetAfterActualSerialization(t *testing.T) {
	budget := resolveLLMBudget(12000, 4096, llmOutputCapInterpret, defaultLLMInputChunkCeiling)
	fields := []*model.BidAnalysisV3Field{{ID: 1, FieldKey: "deadline", DisplayName: "截止时间", ExtractStatus: "found"}}
	format := fieldInterpretationResponseFormat(len(fields))
	overhead, err := interpretationPayloadOverhead(fieldInterpretationSystemPrompt, format, func(document string) (string, error) {
		return marshalFieldInterpretationPayload(fields, map[int64]fieldInterpretationValues{1: {Current: "2026-01-01", Active: []string{"2026-01-01"}, HasValue: true}}, document)
	})
	require.NoError(t, err)
	document := testInterpretationDocument(strings.Repeat("全文正文", 800))
	segments, err := planInterpretationSegments(document, budget.InputBudget, overhead)
	require.NoError(t, err)
	for _, segment := range segments {
		payload, err := marshalFieldInterpretationPayload(fields, map[int64]fieldInterpretationValues{1: {Current: "2026-01-01", Active: []string{"2026-01-01"}, HasValue: true}}, segment.Content)
		require.NoError(t, err)
		tokens, err := interpretationRequestInputTokens(fieldInterpretationSystemPrompt, format, payload)
		require.NoError(t, err)
		require.LessOrEqual(t, tokens, budget.InputBudget)
	}
}

func TestFitInterpretationSegmentsResplitsEscapedPayloadWithoutDroppingText(t *testing.T) {
	escaped := strings.Repeat("\"\\\n\t\x01", 500)
	segments, err := fitInterpretationSegments([]plainTextSegment{{Content: escaped}}, 2200, func(segment plainTextSegment) (int, error) {
		payload, err := json.Marshal(map[string]string{"document_text": segment.Content})
		if err != nil {
			return 0, err
		}
		return interpretationRequestInputTokens("系统提示", interpretationResponseFormat(1), string(payload))
	})
	require.NoError(t, err)
	var restored string
	for _, segment := range segments {
		tokens, err := func() (int, error) {
			payload, err := json.Marshal(map[string]string{"document_text": segment.Content})
			if err != nil {
				return 0, err
			}
			return interpretationRequestInputTokens("系统提示", interpretationResponseFormat(1), string(payload))
		}()
		require.NoError(t, err)
		require.LessOrEqual(t, tokens, 2200)
		restored += segment.Content
	}
	require.Equal(t, escaped, restored)
}

func TestFitInterpretationSegmentsRejectsOversizedSerializedMinimumBeforeInvoke(t *testing.T) {
	_, err := fitInterpretationSegments([]plainTextSegment{{Content: "x"}}, 1, func(segment plainTextSegment) (int, error) { return 2, nil })
	require.ErrorContains(t, err, "无法容纳")
}

func TestChooseFieldSegmentInterpretationKeepsFoundResultOverLaterNotFound(t *testing.T) {
	found := fieldInterpretationItem{InterpretedValue: "已发现值", Explanation: "全文后段证据", Relation: "consistent"}
	notFound := fieldInterpretationItem{Explanation: "本段未发现", Relation: "not_found"}
	require.Equal(t, found, chooseFieldSegmentInterpretation(found, notFound, true))
}

func TestPlanInterpretationSegmentsKeepsSingleDocumentWhenWithinBudget(t *testing.T) {
	document := testInterpretationDocument("第一段全文")
	segments, err := planInterpretationSegments(document, 2000, 100)
	require.NoError(t, err)
	require.Len(t, segments, 1)
	require.Contains(t, segments[0].Content, "第一段全文")
}

func TestPlanInterpretationSegmentsKeepsEverySegmentAndInvokesAllInOrder(t *testing.T) {
	document := testInterpretationDocument(strings.Repeat("甲", 700), strings.Repeat("乙", 700))
	segments, err := planInterpretationSegments(document, 1200, 100)
	require.NoError(t, err)
	require.Len(t, segments, 2)
	var invoked []string
	err = runInterpretationSegments(context.Background(), segments, func(_ context.Context, segment plainTextSegment) error {
		invoked = append(invoked, segment.Content)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{segments[0].Content, segments[1].Content}, invoked)
	require.Contains(t, strings.Join(invoked, ""), strings.Repeat("甲", 700))
	require.Contains(t, strings.Join(invoked, ""), strings.Repeat("乙", 700))
}

func TestPlanInterpretationSegmentsSubtractsTargetOverhead(t *testing.T) {
	document := testInterpretationDocument(strings.Repeat("正文", 500))
	segments, err := planInterpretationSegments(document, 1800, 600)
	require.NoError(t, err)
	require.Greater(t, len(segments), 1)
}

func TestPlanInterpretationSegmentsFailsBeforeInvocationWhenMinimumCannotFit(t *testing.T) {
	document := testInterpretationDocument("最小正文")
	segments, err := planInterpretationSegments(document, 900, 900)
	require.ErrorContains(t, err, "不足")
	require.Nil(t, segments)
}

func TestParseFieldInterpretationResponseSalvagesCompleteItemsFromTruncatedOutput(t *testing.T) {
	complete := `{"item_id":0,"interpreted_value":"标擎","explanation":"项目主体","relation":"consistent"}`
	items, err := parseFieldInterpretationResponse(`{"items":[` + complete + `,{"item_id":1,"interpreted_value":"broken"`)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Len(t, items, 1)
	require.Equal(t, "标擎", items[0].InterpretedValue)
}

func TestParseInterpretationResponseRejectsMissingItems(t *testing.T) {
	_, err := parseInterpretationResponse(`{}`)
	require.Error(t, err)
}

func TestRunAdaptiveInterpretationRetainsLengthSalvageAndBoundsSmallMissingSet(t *testing.T) {
	targets := []int{10, 11, 12, 13}
	var calls [][]int
	var applied []int
	err := runAdaptiveInterpretation(context.Background(), targets, 8192, func(_ context.Context, batch []int) (*interpretationLLMResult, error) {
		copyBatch := append([]int(nil), batch...)
		calls = append(calls, copyBatch)
		if len(calls) == 1 {
			return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"first"},{"item_id":1,"interpretation":"second"},{"item_id":2,"interpretation":"broken"`, FinishReason: "length"}, nil
		}
		return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"retry"}]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) {
		return parseInterpretationResponse(content)
	}, func(batch []int, got map[int64]string) error {
		for index := range got {
			applied = append(applied, batch[index])
		}
		return nil
	})
	require.ErrorContains(t, err, "缺少 2 个条目")
	require.Equal(t, [][]int{{10, 11, 12, 13}}, calls)
	require.ElementsMatch(t, []int{10, 11}, applied)
}

func TestRunAdaptiveInterpretationRetriesMalformedOutputOnceWithSmallerBatch(t *testing.T) {
	var calls [][]int
	err := runAdaptiveInterpretation(context.Background(), []int{1, 2}, 8192, func(_ context.Context, batch []int) (*interpretationLLMResult, error) {
		calls = append(calls, append([]int(nil), batch...))
		if len(calls) == 1 {
			return &interpretationLLMResult{Content: `{"items":"wrong"}`}, nil
		}
		return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"ok"}]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) { return parseInterpretationResponse(content) }, func([]int, map[int64]string) error { return nil })
	require.NoError(t, err)
	require.Equal(t, [][]int{{1, 2}, {1}, {2}}, calls)
}

func TestRunAdaptiveInterpretationRetriesNearCapTruncatedOutputWithoutFinishReason(t *testing.T) {
	var calls int
	err := runAdaptiveInterpretation(context.Background(), []int{1, 2}, 100, func(_ context.Context, batch []int) (*interpretationLLMResult, error) {
		calls++
		if calls == 1 {
			return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"first"},{"item_id":1,"interpretation":"broken"`, Usage: &repollm.Usage{CompletionTokens: 95}}, nil
		}
		return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"retry"}]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) { return parseInterpretationResponse(content) }, func([]int, map[int64]string) error { return nil })
	require.ErrorContains(t, err, "缺少 1 个条目")
	require.Equal(t, 1, calls)
}

func TestRunAdaptiveInterpretationBoundsSmallStructurallyValidOmissions(t *testing.T) {
	targets := []int{10, 11, 12}
	var calls [][]int
	var applied []int
	err := runAdaptiveInterpretation(context.Background(), targets, 8192, func(_ context.Context, batch []int) (*interpretationLLMResult, error) {
		calls = append(calls, append([]int(nil), batch...))
		if len(calls) == 1 {
			return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"first"}]}`}, nil
		}
		return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"retry"}]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) {
		return parseInterpretationResponse(content)
	}, func(batch []int, got map[int64]string) error {
		for index := range got {
			applied = append(applied, batch[index])
		}
		return nil
	})
	require.ErrorContains(t, err, "缺少 2 个条目")
	require.Equal(t, [][]int{{10, 11, 12}}, calls)
	require.ElementsMatch(t, []int{10}, applied)
}

func TestRunAdaptiveInterpretationBoundsSmallDuplicateItemIDs(t *testing.T) {
	targets := []int{10, 11, 12}
	var calls [][]int
	var applied []int
	err := runAdaptiveInterpretation(context.Background(), targets, 8192, func(_ context.Context, batch []int) (*interpretationLLMResult, error) {
		calls = append(calls, append([]int(nil), batch...))
		if len(calls) == 1 {
			return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"first"},{"item_id":0,"interpretation":"duplicate"},{"item_id":1,"interpretation":"second"}]}`}, nil
		}
		return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"retry"}]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) {
		return parseInterpretationResponse(content)
	}, func(batch []int, got map[int64]string) error {
		for index := range got {
			applied = append(applied, batch[index])
		}
		return nil
	})
	require.ErrorContains(t, err, "缺少 2 个条目")
	require.Equal(t, [][]int{{10, 11, 12}}, calls)
	require.ElementsMatch(t, []int{11}, applied)
}

func TestRunAdaptiveInterpretationBoundsSmallLowUsageEOFWithoutDiscardingSalvage(t *testing.T) {
	var calls [][]int
	var applied []int
	err := runAdaptiveInterpretation(context.Background(), []int{10, 11}, 8192, func(_ context.Context, batch []int) (*interpretationLLMResult, error) {
		calls = append(calls, append([]int(nil), batch...))
		if len(calls) == 1 {
			return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"first"},{"item_id":1`, Usage: &repollm.Usage{CompletionTokens: 20}}, nil
		}
		return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"retry"}]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) {
		return parseInterpretationResponse(content)
	}, func(batch []int, got map[int64]string) error {
		for index := range got {
			applied = append(applied, batch[index])
		}
		return nil
	})
	require.ErrorContains(t, err, "缺少 1 个条目")
	require.Equal(t, [][]int{{10, 11}}, calls)
	require.ElementsMatch(t, []int{10}, applied)
}

func TestRunAdaptiveInterpretationBoundsPersistentOmissionsAtSevenCalls(t *testing.T) {
	targets := make([]int, 20)
	var calls int
	err := runAdaptiveInterpretation(context.Background(), targets, 8192, func(_ context.Context, _ []int) (*interpretationLLMResult, error) {
		calls++
		return &interpretationLLMResult{Content: `{"items":[]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) {
		return parseInterpretationResponse(content)
	}, func([]int, map[int64]string) error { return nil })
	require.ErrorContains(t, err, "缺少")
	require.LessOrEqual(t, calls, 7)
}

func TestRunAdaptiveInterpretationMakesRetryMultiplierExplicitAcrossSegments(t *testing.T) {
	targets := make([]int, 20)
	segments := []plainTextSegment{{Content: "segment-1"}, {Content: "segment-2"}}
	var calls int
	err := runInterpretationSegments(context.Background(), segments, func(context.Context, plainTextSegment) error {
		return runAdaptiveInterpretation(context.Background(), targets, 8192, func(_ context.Context, _ []int) (*interpretationLLMResult, error) {
			calls++
			return &interpretationLLMResult{Content: `{"items":[]}`}, nil
		}, func(_ []int, content string) (map[int64]string, error) {
			return parseInterpretationResponse(content)
		}, func([]int, map[int64]string) error { return nil })
	})
	require.Error(t, err)
	require.Equal(t, 14, calls)
}

func TestRunAdaptiveInterpretationPersistsSuccessfulBatchAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	persisted := false
	err := runAdaptiveInterpretation(ctx, []int{10}, 8192, func(_ context.Context, _ []int) (*interpretationLLMResult, error) {
		cancel()
		return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"stable"}]}`}, nil
	}, func(_ []int, content string) (map[int64]string, error) {
		return parseInterpretationResponse(content)
	}, func(_ []int, _ map[int64]string) error {
		return runWithBoundedCleanupContext(ctx, func(writeCtx context.Context) error {
			require.NoError(t, writeCtx.Err())
			_, hasDeadline := writeCtx.Deadline()
			require.True(t, hasDeadline)
			persisted = true
			return nil
		})
	})
	require.NoError(t, err)
	require.True(t, persisted)
}

func TestRunInterpretationPersistenceBatchSharesContextAndContinuesAfterError(t *testing.T) {
	parentCtx, cancel := context.WithCancel(context.Background())
	cancel()
	var deadlines []time.Time
	err := runInterpretationPersistenceBatch(parentCtx, []func(context.Context) error{
		func(writeCtx context.Context) error {
			require.NoError(t, writeCtx.Err())
			deadline, ok := writeCtx.Deadline()
			require.True(t, ok)
			deadlines = append(deadlines, deadline)
			return errors.New("first write failed")
		},
		func(writeCtx context.Context) error {
			require.NoError(t, writeCtx.Err())
			deadline, ok := writeCtx.Deadline()
			require.True(t, ok)
			deadlines = append(deadlines, deadline)
			return nil
		},
	})
	require.ErrorContains(t, err, "first write failed")
	require.Len(t, deadlines, 2)
	require.Equal(t, deadlines[0], deadlines[1])
}

func TestRunClauseInsightReducerSkipsSingleSegment(t *testing.T) {
	clauses := []*model.BidAnalysisV3Clause{{ID: 1, Title: "递交要求"}}
	err := runClauseInsightReducer(context.Background(), 1, clauses, map[int64][]string{1: {"唯一分段解读"}}, 8192,
		func(context.Context, []*model.BidAnalysisV3Clause, string) (*interpretationLLMResult, error) {
			t.Fatal("one document segment must not invoke the reducer")
			return nil, nil
		},
		func([]*model.BidAnalysisV3Clause, map[int64]string) error {
			t.Fatal("one document segment must not persist a reducer result")
			return nil
		})
	require.NoError(t, err)
}

func TestRunClauseInsightReducerIncludesTailOnlyConstraintsInInput(t *testing.T) {
	clauses := []*model.BidAnalysisV3Clause{{ID: 1, Title: "递交要求"}}
	insights := map[int64][]string{1: {"前段要求。", "中段风险。", "仅末段出现的约束。"}}
	var payload string
	var persisted string
	err := runClauseInsightReducer(context.Background(), 3, clauses, insights, 8192,
		func(_ context.Context, _ []*model.BidAnalysisV3Clause, gotPayload string) (*interpretationLLMResult, error) {
			payload = gotPayload
			return &interpretationLLMResult{Content: `{"items":[{"item_id":0,"interpretation":"最终精炼结果"}]}`}, nil
		},
		func(_ []*model.BidAnalysisV3Clause, items map[int64]string) error {
			persisted = items[0]
			return nil
		})
	require.NoError(t, err)
	require.Contains(t, payload, "前段要求")
	require.Contains(t, payload, "仅末段出现的约束")
	require.Equal(t, "最终精炼结果", persisted)
}

func TestResolveFieldInterpretationValuesUsesCurrentIDAndKeepsActiveMultiValues(t *testing.T) {
	fields := []*model.BidAnalysisV3Field{
		{ID: 1, CurrentValueID: 22},
		{ID: 2},
	}
	values := []*model.BidAnalysisV3FieldValue{
		{ID: 23, FieldID: 1, DisplayValue: "补充值", ValueStatus: "active"},
		{ID: 31, FieldID: 2, DisplayValue: "较高ID", ValueStatus: "active"},
		{ID: 21, FieldID: 1, DisplayValue: "较早值", ValueStatus: "active"},
		{ID: 22, FieldID: 1, DisplayValue: "权威当前值", ValueStatus: "active"},
		{ID: 30, FieldID: 2, DisplayValue: "确定性回退值", ValueStatus: "active"},
	}

	resolved := resolveFieldInterpretationValues(fields, values)
	require.Equal(t, "权威当前值", resolved[1].Current)
	require.Equal(t, []string{"较早值", "权威当前值", "补充值"}, resolved[1].Active)
	require.Equal(t, "确定性回退值", resolved[2].Current)
	require.Equal(t, []string{"确定性回退值", "较高ID"}, resolved[2].Active)

	payload, err := marshalFieldInterpretationPayload(fields[:1], resolved, "全文")
	require.NoError(t, err)
	require.Contains(t, payload, `"current_value":"权威当前值"`)
	require.Contains(t, payload, `"active_values":["较早值","权威当前值","补充值"]`)
}

func TestRebalanceInterpretationBudgetUsesRealOverheadAndPreservesInvariant(t *testing.T) {
	base := resolveLLMBudget(8192, 8192, llmOutputCapInterpret, defaultLLMInputChunkCeiling)
	rebalanced, err := rebalanceInterpretationBudget(base, 1700)
	require.NoError(t, err)
	require.GreaterOrEqual(t, rebalanced.InputBudget, 1701)
	require.Less(t, rebalanced.MaxOutput, base.MaxOutput)
	require.LessOrEqual(t, rebalanced.MaxOutput+rebalanced.InputBudget+llmContextReserve, rebalanced.ContextWindow)

	_, err = rebalanceInterpretationBudget(base, base.ContextWindow)
	require.ErrorContains(t, err, "最小请求")
}

func testInterpretationDocument(parts ...string) plainTextDocument {
	document := plainTextDocument{}
	for index, part := range parts {
		page := int32(index + 1)
		unit := plainTextUnit{pageStart: page, pageEnd: page, marker: "[BLOCK block_ref=b" + string(rune('1'+index)) + "]", body: part}
		document.units = append(document.units, unit)
		document.Content += unit.marker + "\n" + part + "\n\n"
	}
	return document
}
