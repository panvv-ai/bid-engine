package bidreview

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"bid-engine/pkg/db/model"
)

// ================================================================
// 审核清单生成：固定清单 + 解析依据映射 + 企业规则库 + 材料齐套(LLM)
// ================================================================

// originMeta 清单项来源元数据（评分项分值等）
type originMeta struct {
	FileID    int64   `json:"file_id,omitempty"`
	FullScore float64 `json:"full_score,omitempty"`
	FieldKey  string  `json:"field_key,omitempty"`
	RuleID    int64   `json:"rule_id,omitempty"`
	Source    string  `json:"source,omitempty"`
	Page      int     `json:"page,omitempty"`
}

type presetChecklistDef struct {
	Key              string
	Dimension        string
	Category         string
	Title            string
	Requirement      string
	ExpectedEvidence string
	Severity         string
	RiskTier         string
}

// presetChecklist 通用审核清单（合规性与完整性；一致性项已收编至 consistencyChecklist）
var presetChecklist = []presetChecklistDef{
	// ── 合规性 ──
	{"preset:bid_security", DimensionCompliance, "保证金", "投标保证金合规", "投标保证金金额、形式与缴纳时限满足招标要求，并附缴纳凭证。", "保证金缴纳凭证、银行回单", "high", RiskTierBlocker},
	{"preset:bid_deadline", DimensionCompliance, "时效", "投标截止/开标时间时效", "投标文件签署日期与投标有效期应满足招标要求，不得晚于投标截止时间。", "投标函签署日期、投标有效期声明", "high", RiskTierBlocker},
	{"preset:signature_seal", DimensionCompliance, "签章", "签字盖章与授权合规", "法定代表人（或授权代表）签字、单位公章、授权委托书齐备且有效。", "法定代表人身份证明、授权委托书、签章页", "high", RiskTierBlocker},
	{"preset:star_clause", DimensionCompliance, "响应性", "★/▲星号条款逐条响应", "对招标文件标注为实质性要求的星号条款逐条响应，不得出现负偏离。", "技术/商务响应偏离表", "high", RiskTierBlocker},
	{"preset:deviation_table", DimensionCompliance, "响应性", "技术商务偏离表完整性", "技术、商务偏离表按招标要求格式逐条填写，无漏项、无负偏离未说明。", "技术偏离表、商务偏离表", "medium", RiskTierDeduction},
	// ── 完整性 ──
	{"preset:qualification", DimensionCompleteness, "资格材料", "资格审查材料齐套与有效性", "营业执照、资质证书、财务报告、社保与信用证明等按招标要求齐套提供且在有效期内。", "资格证明文件清单及附件", "high", RiskTierBlocker},
	{"preset:performance", DimensionCompleteness, "业绩", "类似项目业绩材料完整与时效", "按招标要求的数量与时间范围提供合同/中标通知书/验收证明等业绩材料。", "业绩一览表与证明材料", "medium", RiskTierDeduction},
	{"preset:format_completeness", DimensionCompleteness, "编制要求", "投标文件组成与份数符合要求", "投标文件按招标要求的组成、顺序、份数、装订与封装方式编制。", "目录、装订与封装说明", "medium", RiskTierDeduction},
	{"preset:technical_response", DimensionCompleteness, "技术方案", "技术方案对招标需求全覆盖", "技术方案覆盖招标文件的全部技术规范与服务要求条目，无遗漏章节。", "技术方案正文", "high", RiskTierDeduction},
	{"preset:commercial_response", DimensionCompleteness, "商务条款", "商务条款响应完整", "付款方式、交付期、质保与售后等商务条款均明确响应。", "商务响应表", "medium", RiskTierDeduction},
}

// consistencyChecklist 一致性核心检查清单（由 consistency_scan 全书事实账本 + 确定性算术引擎 + LangGraph 消歧对表执行）
var consistencyChecklist = []presetChecklistDef{
	{"consistency:project_identity", DimensionConsistency, "招投标基准", "项目身份与参与方全书一致性", "投标文件封面、投标函、开标一览表与正文中的项目名称、项目编号、标段/包号、招标人、代理机构须与招标基准完全一致，投标人名称须与营业执照/资质/公章完全一致。", "封面、投标函、开标一览表、主体证照", "high", RiskTierBlocker},
	{"consistency:external_residual", DimensionConsistency, "串项目排查", "他项目/他甲方串标残留词排查", "除历史业绩与合同案例章节外，投标文件正文中不得残留其他项目的甲方名称、项目名称、项目编号或无关地名。", "全书正文实体聚类与异常页定位", "high", RiskTierBlocker},
	{"consistency:price_arithmetic", DimensionConsistency, "报价算术", "报价表算术复核与大小写/限价校验", "报价表逐行单价×数量须等于合价、各分项之和须等于小计/总报价、大小写金额换算完全一致，且不得超过招标最高限价或分标段限价。", "开标一览表、分项报价表、投标函", "high", RiskTierBlocker},
	{"consistency:price_cross_page", DimensionConsistency, "内部一致", "投标报价跨页与税率口径一致性", "投标函总价、开标一览表总价、分项报价总计、折扣/让利声明及含税/不含税税率口径在全书前后完全一致。", "投标函、开标一览表、分项报价表、商务条款", "high", RiskTierBlocker},
	{"consistency:schedule", DimensionConsistency, "内部一致", "工期/交货期与进度计划前后一致性", "投标文件各处承诺的总工期/交货期/服务期须满足招标基准上限，且投标函、商务响应表与实施进度计划/里程碑总天数前后一致。", "投标函、商务响应表、项目实施进度计划", "high", RiskTierBlocker},
	{"consistency:warranty", DimensionConsistency, "内部一致", "质保期/维保期前后一致性", "投标文件各处承诺的免费质保期/维保期须满足招标最低年限要求，且商务表与售后服务承诺章节前后一致。", "商务响应表、售后服务承诺、维保方案", "high", RiskTierBlocker},
	{"consistency:validity_dates", DimensionConsistency, "时效逻辑", "投标有效期、授权期与签署日期一致性", "投标有效期须满足招标最低要求且全书口径一致；法定代表人授权委托有效期须覆盖投标有效期；投标文件签署日期不得晚于投标截止时间。", "投标函、授权委托书、法定代表人身份证明", "high", RiskTierBlocker},
	{"consistency:team_personnel", DimensionConsistency, "内部一致", "拟派项目经理与核心团队跨页一致性", "拟派项目经理、技术负责人及核心团队名单须满足招标配置要求，且人员一览表、个人简历、执业/职称证书及社保证明中的姓名与岗位前后一致。", "人员一览表、简历、证书复印件、社保证明", "high", RiskTierBlocker},
	{"consistency:deviation_vs_body", DimensionConsistency, "响应一致", "偏离表声明与正文方案口径一致性", "技术/商务偏离表中宣称的“无偏离/正偏离/完全响应”须与正文技术方案、产品配置说明及附件参数保持一致，不得自相矛盾。", "技术/商务偏离表、技术方案正文", "medium", RiskTierDeduction},
	{"consistency:procurement_match", DimensionConsistency, "清单对表", "招投标采购清单与核心技术参数逐行对表", "投标分项报价清单、配置表与技术偏离表须逐行对齐招标采购清单与核心技术参数表，不得漏报品目、少报数量、错填单位或对★/▲实质性参数负偏离。", "招标采购清单、投标分项报价表、技术偏离表", "high", RiskTierBlocker},
}

// universalFormatChecklist 明暗标通用“规范与版式”检查项（所有项目均执行）
var universalFormatChecklist = []presetChecklistDef{
	{"format:placeholder_residual", DimensionFormat, "文档规范", "模板占位符与异常日期残留检查", "投标文件正文不得残留未替换的模板占位符（如 XXX、待补充、待填写、请在此处、202X年、详见第X页）或明显的历史模板年份。", "全书正文确定性正则扫描结果", "high", RiskTierBlocker},
	{"format:blank_scan_pages", DimensionFormat, "版式覆盖", "空白页与无文本层扫描件占比检查", "识别投标文件中的空白页或无文本层纯图片扫描页，标明具体页码与占比，提醒人工对扫描附件做重点兜底核对。", "逐页文本层完整度统计", "low", RiskTierAdvisory},
	{"format:toc_page_match", DimensionFormat, "目录规范", "目录页码与正文实际页码一致性抽检", "当投标文件包含目录页时，抽样核对目录标注的章节页码与正文对应标题实际所在页码是否一致或存在异常偏移。", "目录页与正文标题页定位比对", "low", RiskTierAdvisory},
}

// anonymousChecklist 暗标防泄露叠加检查项（仅暗标项目追加生成）
var anonymousChecklist = []presetChecklistDef{
	{"format:identity_terms", DimensionFormat, "暗标防泄露", "投标人身份信息泄露检查", "暗标评审下，投标文件正文不得出现投标人名称、简称、LOGO、联系人、电话、邮箱、统一社会信用代码等身份信息。", "正文文本层关键词扫描结果", "high", RiskTierBlocker},
	{"format:header_footer", DimensionFormat, "暗标防泄露", "页眉页脚与装饰层脱敏检查", "暗标评审下，页眉、页脚（含解析出的装饰层文本）不得包含投标人身份信息或反复出现的可识别标识。", "PDF 页眉页脚文本（Docling furniture 层）", "medium", RiskTierDeduction},
	{"format:layout_consistency", DimensionFormat, "暗标防泄露", "暗标跨页重复标识行检查", "暗标评审下，正文不得出现贯穿全书的固定重复标识行或异常水印线索，避免暴露投标人身份。", "跨页重复行频次统计", "low", RiskTierAdvisory},
}

// BuildChecklist 生成审核清单（重跑时保留人工项）
func (s *svcImpl) buildChecklist(ctx context.Context, proj *model.BidReviewV2Project) (int32, error) {
	snap, err := s.loadFrozenSnapshot(ctx, proj.ID)
	if err != nil {
		return 0, err
	}

	if err := s.repo.DeleteChecklistItemsBySource(ctx, proj.ID,
		[]string{SourcePreset, SourceAnalysis, SourceRule, SourceFormat, SourceConsistency}); err != nil {
		return 0, err
	}

	rows := make([]*model.BidReviewV2ChecklistItem, 0, 96)
	order := int32(0)
	add := func(item *model.BidReviewV2ChecklistItem) {
		order++
		item.ProjectID = proj.ID
		item.SortOrder = order
		if item.ReviewStatus == "" {
			item.ReviewStatus = CheckPending
		}
		if item.RiskTier == "" {
			item.RiskTier = defaultRiskTierForItem(item)
		}
		rows = append(rows, item)
	}

	fieldByKey := make(map[string]snapshotField, len(snap.Fields))
	for _, f := range snap.Fields {
		fieldByKey[f.Key] = f
	}
	baselineVal := func(key string) (string, int, string, int64) {
		if snap.Baseline != nil {
			if b, ok := snap.Baseline[key]; ok && strings.TrimSpace(b.Value) != "" {
				return strings.TrimSpace(b.Value), b.Page, b.Quote, b.FileID
			}
		}
		if f, ok := fieldByKey[key]; ok && strings.TrimSpace(f.Value) != "" {
			return strings.TrimSpace(f.Value), f.Page, f.Quote, f.FileID
		}
		return "", 0, "", 0
	}

	// 1. 通用合规与完整性清单
	for _, def := range presetChecklist {
		requirement := def.Requirement
		page, quote, fileID := 0, "", int64(0)
		switch def.Key {
		case "preset:bid_security":
			if val, p, q, fid := baselineVal("bid_security"); val != "" {
				requirement = fmt.Sprintf("招标要求的投标保证金：%s；须按要求金额、形式与时限缴纳并附凭证。", val)
				page, quote, fileID = p, q, fid
			}
		case "preset:bid_deadline":
			if val, p, q, fid := baselineVal("bid_deadline"); val != "" {
				requirement = fmt.Sprintf("投标截止时间为 %s；投标文件签署日期与投标有效期须满足该时点要求。", val)
				page, quote, fileID = p, q, fid
			}
		case "preset:commercial_response":
			if val, p, q, fid := baselineVal("payment_terms"); val != "" {
				requirement = fmt.Sprintf("招标付款方式要求：%s；同时须完整响应交付期、质保与售后等商务条款。", truncateRunes(val, 220))
				page, quote, fileID = p, q, fid
			}
		}
		meta, _ := json.Marshal(originMeta{FileID: fileID, Source: SourcePreset, Page: page})
		add(&model.BidReviewV2ChecklistItem{
			ItemKey: def.Key, Dimension: def.Dimension, Category: def.Category, Title: def.Title,
			Requirement: requirement, ExpectedEvidence: def.ExpectedEvidence, Severity: def.Severity,
			RiskTier: def.RiskTier, Source: SourcePreset, TenderPage: int32(page), TenderQuote: quote, OriginJSON: string(meta),
		})
	}

	// 1.5 一致性核心清单（注入冻结招标基准值）
	for _, def := range consistencyChecklist {
		requirement := def.Requirement
		page, quote, fileID := 0, "", int64(0)
		switch def.Key {
		case "consistency:project_identity":
			parts := make([]string, 0, 4)
			if v, p, q, fid := baselineVal("project_name"); v != "" {
				parts = append(parts, "项目名称="+v)
				page, quote, fileID = p, q, fid
			}
			if v, p, q, fid := baselineVal("project_number"); v != "" {
				parts = append(parts, "项目编号="+v)
				if page == 0 {
					page, quote, fileID = p, q, fid
				}
			}
			if v, _, _, _ := baselineVal("tenderer_name"); v != "" {
				parts = append(parts, "招标人="+v)
			}
			if v, _, _, _ := baselineVal("tender_agency_name"); v != "" {
				parts = append(parts, "代理机构="+v)
			}
			if len(parts) > 0 {
				requirement = fmt.Sprintf("招标基准：%s。%s", strings.Join(parts, "；"), def.Requirement)
			}
		case "consistency:price_arithmetic", "consistency:price_cross_page":
			if v, p, q, fid := baselineVal("total_ceiling_amount"); v != "" {
				requirement = fmt.Sprintf("招标最高限价为 %s。%s", v, def.Requirement)
				page, quote, fileID = p, q, fid
			} else if v, p, q, fid := baselineVal("total_budget_amount"); v != "" {
				requirement = fmt.Sprintf("招标总预算为 %s。%s", v, def.Requirement)
				page, quote, fileID = p, q, fid
			}
		case "consistency:schedule":
			if v, p, q, fid := baselineVal("delivery_period"); v != "" {
				requirement = fmt.Sprintf("招标工期/交货期要求：%s。%s", v, def.Requirement)
				page, quote, fileID = p, q, fid
			}
		case "consistency:warranty":
			if v, p, q, fid := baselineVal("warranty_period"); v != "" {
				requirement = fmt.Sprintf("招标质保期/维保期要求：%s。%s", v, def.Requirement)
				page, quote, fileID = p, q, fid
			}
		case "consistency:validity_dates":
			parts := make([]string, 0, 2)
			if v, p, q, fid := baselineVal("bid_validity_period"); v != "" {
				parts = append(parts, "投标有效期="+v)
				page, quote, fileID = p, q, fid
			}
			if v, p, q, fid := baselineVal("bid_deadline"); v != "" {
				parts = append(parts, "投标截止时间="+v)
				if page == 0 {
					page, quote, fileID = p, q, fid
				}
			}
			if len(parts) > 0 {
				requirement = fmt.Sprintf("招标基准：%s。%s", strings.Join(parts, "；"), def.Requirement)
			}
		case "consistency:team_personnel":
			if v, p, q, fid := baselineVal("key_personnel_requirements"); v != "" {
				requirement = fmt.Sprintf("招标核心人员要求：%s。%s", truncateRunes(v, 260), def.Requirement)
				page, quote, fileID = p, q, fid
			}
		case "consistency:procurement_match":
			if len(snap.ProcurementItems) > 0 {
				first := snap.ProcurementItems[0]
				page, quote, fileID = first.Page, first.Quote, first.FileID
				requirement = fmt.Sprintf("招标已提取 %d 条采购清单/核心技术参数项。%s", len(snap.ProcurementItems), def.Requirement)
			}
		}
		meta, _ := json.Marshal(originMeta{FileID: fileID, Source: SourceConsistency, Page: page})
		add(&model.BidReviewV2ChecklistItem{
			ItemKey: def.Key, Dimension: def.Dimension, Category: def.Category, Title: def.Title,
			Requirement: requirement, ExpectedEvidence: def.ExpectedEvidence, Severity: def.Severity,
			RiskTier: def.RiskTier, Source: SourceConsistency, TenderPage: int32(page), TenderQuote: quote, OriginJSON: string(meta),
		})
	}

	// 2. 解析依据映射：否决/高风险条款 → 合规性
	highClauses := make([]snapshotClause, 0, 24)
	for _, c := range snap.Clauses {
		if c.Importance == "high" || containsAny(c.Content+c.Title, []string{"否决", "废标", "无效投标", "不予受理", "取消投标资格"}) {
			highClauses = append(highClauses, c)
		}
	}
	if len(highClauses) > 24 {
		highClauses = highClauses[:24]
	}
	for _, c := range highClauses {
		title := strings.TrimSpace(c.Title)
		if title == "" {
			title = truncateRunes(strings.TrimSpace(c.Content), 40)
		}
		meta, _ := json.Marshal(originMeta{FileID: c.FileID, Source: SourceAnalysis, Page: c.Page})
		add(&model.BidReviewV2ChecklistItem{
			ItemKey:   "clause:" + shortHash(title+c.Content),
			Dimension: DimensionCompliance, Category: "否决项",
			Title:            "否决/实质性条款响应：" + truncateRunes(title, 60),
			Requirement:      firstNonEmpty(strings.TrimSpace(c.Content), strings.TrimSpace(c.Quote), title),
			ExpectedEvidence: "投标文件中对该条款的直接响应内容",
			Severity:         severityFromImportance(c.Importance),
			RiskTier:         RiskTierBlocker,
			Source:           SourceAnalysis, TenderPage: int32(c.Page), TenderQuote: c.Quote, OriginJSON: string(meta),
		})
	}

	// 3. 解析依据映射：资格与业绩字段 → 完整性（同一字段多值时合并为一条）
	fieldOrder := make([]string, 0, 8)
	fieldValues := make(map[string][]string, 8)
	fieldRef := make(map[string]snapshotField, 8)
	for _, f := range snap.Fields {
		if f.Category != "qualification_performance" || strings.TrimSpace(f.Value) == "" {
			continue
		}
		identity := f.Key
		if f.FileID > 0 {
			identity = fmt.Sprintf("%d:%s", f.FileID, f.Key)
		}
		if _, ok := fieldValues[identity]; !ok {
			fieldOrder = append(fieldOrder, identity)
			fieldRef[identity] = f
		}
		dup := false
		for _, exist := range fieldValues[identity] {
			if exist == f.Value {
				dup = true
				break
			}
		}
		if !dup {
			fieldValues[identity] = append(fieldValues[identity], f.Value)
		}
	}
	for _, key := range fieldOrder {
		f := fieldRef[key]
		values := fieldValues[key]
		if len(values) > 3 {
			values = values[:3]
		}
		meta, _ := json.Marshal(originMeta{FileID: f.FileID, FieldKey: f.Key, Source: SourceAnalysis, Page: f.Page})
		add(&model.BidReviewV2ChecklistItem{
			ItemKey:   "field:" + key,
			Dimension: DimensionCompleteness, Category: "资格与业绩",
			Title:            "资格/业绩要求核对：" + f.DisplayName,
			Requirement:      fmt.Sprintf("招标要求：%s。请核对投标文件是否提供满足该要求的证明材料。", strings.Join(values, "；")),
			ExpectedEvidence: "对应资格/业绩证明材料",
			Severity:         "high",
			RiskTier:         RiskTierBlocker,
			Source:           SourceAnalysis, TenderPage: int32(f.Page), TenderQuote: f.Quote, OriginJSON: string(meta),
		})
	}

	// 4. 评分办法 → 竞争力（逐条对标）
	for idx, row := range snap.ScoringRows {
		full := parseScoreValue(row.Score)
		title := strings.TrimSpace(row.Item)
		if title == "" {
			title = fmt.Sprintf("评分项 %d", idx+1)
		}
		requirement := strings.TrimSpace(row.Criteria)
		if requirement == "" {
			requirement = "按招标评分办法提供对应支撑材料并说明响应。"
		}
		if strings.TrimSpace(row.Response) != "" {
			requirement += "\n响应材料要求：" + strings.TrimSpace(row.Response)
		}
		meta, _ := json.Marshal(originMeta{FileID: row.FileID, FullScore: full, Source: SourceAnalysis, Page: row.Page})
		add(&model.BidReviewV2ChecklistItem{
			ItemKey:   "score:" + shortHash(fmt.Sprintf("%d-%s", idx, title)),
			Dimension: DimensionCompetitiveness, Category: "评分对标",
			Title:            "评分对标：" + truncateRunes(title, 80),
			Requirement:      requirement,
			ExpectedEvidence: firstNonEmpty(strings.TrimSpace(row.Response), "对应的证明材料与说明"),
			Severity:         "medium",
			RiskTier:         RiskTierDeduction,
			Source:           SourceAnalysis, TenderPage: int32(row.Page), TenderQuote: row.Quote, OriginJSON: string(meta),
		})
	}

	// 5. 规范与版式清单（明暗标通用规范 + 暗标项目叠加防泄露检查）
	for _, def := range universalFormatChecklist {
		meta, _ := json.Marshal(originMeta{Source: SourceFormat})
		add(&model.BidReviewV2ChecklistItem{
			ItemKey: def.Key, Dimension: def.Dimension, Category: def.Category, Title: def.Title,
			Requirement: def.Requirement, ExpectedEvidence: def.ExpectedEvidence, Severity: def.Severity,
			RiskTier: def.RiskTier, Source: SourceFormat, OriginJSON: string(meta),
		})
	}
	if proj.IsAnonymous {
		for _, def := range anonymousChecklist {
			meta, _ := json.Marshal(originMeta{Source: SourceFormat})
			add(&model.BidReviewV2ChecklistItem{
				ItemKey: def.Key, Dimension: def.Dimension, Category: def.Category, Title: def.Title,
				Requirement: def.Requirement, ExpectedEvidence: def.ExpectedEvidence, Severity: def.Severity,
				RiskTier: def.RiskTier, Source: SourceFormat, OriginJSON: string(meta),
			})
		}
	}

	// 6. 企业规则库
	rules, err := s.repo.ListRules(ctx, proj.UserID, "", true, "")
	if err != nil {
		s.logger.Warnw("读取审核规则库失败", "project_id", proj.ID, "err", err)
	}
	hitRuleIDs := make([]int64, 0, len(rules))
	for _, rule := range rules {
		meta, _ := json.Marshal(originMeta{RuleID: rule.ID, Source: SourceRule})
		add(&model.BidReviewV2ChecklistItem{
			ItemKey:   fmt.Sprintf("rule:%d", rule.ID),
			Dimension: firstNonEmpty(rule.Dimension, DimensionCompliance), Category: firstNonEmpty(rule.Category, "企业规则"),
			Title: rule.Title, Requirement: rule.Requirement, ExpectedEvidence: firstNonEmpty(rule.ExpectedEvidence, "对应证明材料"),
			Severity: firstNonEmpty(rule.Severity, "medium"), Source: SourceRule, RuleID: rule.ID, OriginJSON: string(meta),
		})
		hitRuleIDs = append(hitRuleIDs, rule.ID)
	}
	if len(hitRuleIDs) > 0 {
		if err := s.repo.IncrRuleHit(ctx, hitRuleIDs); err != nil {
			s.logger.Warnw("更新规则命中次数失败", "err", err)
		}
	}

	// 7. 材料齐套清单（LLM，失败降级不阻塞）：传入已有检查项标题，避免重复生成已覆盖的材料项
	existingTitles := make([]string, 0, len(rows))
	for _, item := range rows {
		if item.Dimension == DimensionCompliance || item.Dimension == DimensionCompleteness {
			existingTitles = append(existingTitles, item.Title)
		}
	}
	if extra, llmErr := s.generateMaterialChecklist(ctx, snap, existingTitles); llmErr != nil {
		s.logger.Warnw("材料齐套清单生成降级（使用通用清单继续）", "project_id", proj.ID, "err", llmErr)
	} else {
		for _, item := range extra {
			add(item)
		}
	}

	if len(rows) == 0 {
		return 0, fmt.Errorf("未生成任何审核清单项")
	}
	// 先做同义/重复检查项合并（合并时保留更高风险等级与更完整的招标要求，绝不丢弃否决条件与评分项），
	// 再按 item_key 兜底去重并重排 sort_order。
	rows = mergeSemanticChecklistItems(rows)
	rows = dedupeChecklistItems(rows)
	for i, item := range rows {
		item.SortOrder = int32(i + 1)
	}
	if err := s.repo.BatchCreateChecklistItems(ctx, rows); err != nil {
		return 0, fmt.Errorf("保存审核清单失败: %w", err)
	}
	return int32(len(rows)), nil
}

// ── 材料齐套清单（LLM）────────────────────────────────────────────

type materialItem struct {
	Name             string `json:"name"`
	Requirement      string `json:"requirement"`
	ExpectedEvidence string `json:"expected_evidence"`
	Severity         string `json:"severity"`
}

type materialResp struct {
	Items []*materialItem `json:"items"`
}

const materialSystemPrompt = `你是招投标评审专家。请从招标文件中提取“投标人必须随投标文件提交的材料/证明清单”，用于审核投标文件是否齐套。

输出规则：
- 只提取招标文件明确要求的材料、证明、表格、附件（含格式要求、份数、盖章要求）
- 请避开“已有审核清单项”中已经完整覆盖的常规项（如已列出的保证金、法定代表人授权、偏离表或同主题资格项），仅补充尚未覆盖的独立必备材料
- name 用简短中文概括（≤ 30 字）
- requirement 写清楚要求（含数量、时间范围、盖章等约束）
- expected_evidence 写清楚应提供的证明材料
- severity：缺项会导致否决/废标的填 high，否则 medium 或 low
- 最多输出 18 项，只输出 JSON，不要解释文字`

const materialUserPrompt = `以下是招标文件的解析要点，请提取尚未被已有清单覆盖的必须提交材料清单。

已有审核清单项（避免重复输出）：
%s

关键字段：
%s

关键条款：
%s

JSON Schema：
{
  "items": [
    {"name": "材料名称", "requirement": "招标要求", "expected_evidence": "应提供的证明", "severity": "high"}
  ]
}`

func (s *svcImpl) generateMaterialChecklist(ctx context.Context, snap *analysisSnapshot, existingTitles []string) ([]*model.BidReviewV2ChecklistItem, error) {
	var existingLines, fieldLines, clauseLines strings.Builder
	for _, t := range existingTitles {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		fmt.Fprintf(&existingLines, "- %s\n", truncateRunes(t, 80))
		if existingLines.Len() > 3000 {
			break
		}
	}
	if existingLines.Len() == 0 {
		existingLines.WriteString("（无）\n")
	}
	for _, f := range snap.Fields {
		if strings.TrimSpace(f.Value) == "" {
			continue
		}
		fmt.Fprintf(&fieldLines, "- %s：%s\n", f.DisplayName, truncateRunes(f.Value, 160))
		if fieldLines.Len() > 6000 {
			break
		}
	}
	for _, c := range snap.Clauses {
		line := strings.TrimSpace(c.Title + " " + truncateRunes(c.Content, 200))
		if line == "" {
			continue
		}
		fmt.Fprintf(&clauseLines, "- %s\n", line)
		if clauseLines.Len() > 12000 {
			break
		}
	}
	if fieldLines.Len() == 0 && clauseLines.Len() == 0 {
		return nil, fmt.Errorf("解析依据为空")
	}

	prompt := fmt.Sprintf(materialUserPrompt, existingLines.String(), fieldLines.String(), clauseLines.String())
	var resp materialResp
	if err := s.chatJSON(ctx, llmFeatureChecklist, materialSystemPrompt, prompt, 6*time.Minute, &resp); err != nil {
		return nil, err
	}

	out := make([]*model.BidReviewV2ChecklistItem, 0, len(resp.Items))
	seen := map[string]struct{}{}
	for _, it := range resp.Items {
		if it == nil || strings.TrimSpace(it.Name) == "" {
			continue
		}
		key := "material:" + shortHash(it.Name)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		meta, _ := json.Marshal(originMeta{Source: SourceAnalysis})
		out = append(out, &model.BidReviewV2ChecklistItem{
			ItemKey: key, Dimension: DimensionCompleteness, Category: "材料齐套",
			Title:       "材料齐套：" + truncateRunes(strings.TrimSpace(it.Name), 80),
			Requirement: strings.TrimSpace(it.Requirement), ExpectedEvidence: strings.TrimSpace(it.ExpectedEvidence),
			Severity: normalizeSeverity(it.Severity, "medium"), Source: SourceAnalysis, OriginJSON: string(meta),
		})
	}
	return out, nil
}

// ── 小工具 ──────────────────────────────────────────────────────

var scoreNumberRe = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)`)

// parseScoreValue 从"3分 / 3.5 分 / 合计 20分"中提取分值
func parseScoreValue(raw string) float64 {
	m := scoreNumberRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) < 2 {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	return v
}

func severityFromImportance(importance string) string {
	switch strings.ToLower(strings.TrimSpace(importance)) {
	case "high", "高":
		return "high"
	case "low", "低":
		return "low"
	default:
		return "medium"
	}
}

func containsAny(text string, keywords []string) bool {
	for _, k := range keywords {
		if strings.Contains(text, k) {
			return true
		}
	}
	return false
}

// defaultRiskTierForItem 按维度、分类与风险级别推断默认阻断层级。
func defaultRiskTierForItem(item *model.BidReviewV2ChecklistItem) string {
	if item == nil {
		return RiskTierDeduction
	}
	switch item.Dimension {
	case DimensionCompliance, DimensionConsistency:
		if strings.EqualFold(item.Severity, "high") || item.Category == "否决项" || item.Category == "报价算术" || item.Category == "串项目排查" {
			return RiskTierBlocker
		}
		return RiskTierDeduction
	case DimensionCompetitiveness:
		return RiskTierDeduction
	case DimensionFormat:
		if item.ItemKey == "format:identity_terms" || item.ItemKey == "format:placeholder_residual" || strings.EqualFold(item.Severity, "high") {
			return RiskTierBlocker
		}
		if strings.EqualFold(item.Severity, "medium") {
			return RiskTierDeduction
		}
		return RiskTierAdvisory
	default:
		if strings.EqualFold(item.Severity, "high") {
			return RiskTierBlocker
		}
		if strings.EqualFold(item.Severity, "low") {
			return RiskTierAdvisory
		}
		return RiskTierDeduction
	}
}

func shortHash(text string) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:])[:10]
}

func truncateRunes(text string, max int) string {
	runes := []rune(strings.TrimSpace(text))
	if max <= 0 || len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// dedupeChecklistItems 按 item_key 去重（保留首次出现，顺序稳定）。
// 复用解析依据时（例如同一条款有多条证据、同一字段有多个取值）会出现同名 key，
// 若原样入库，多行 INSERT 会命中同一唯一键，MySQL 8.0.20+/9.x 直接报 1869。
func dedupeChecklistItems(items []*model.BidReviewV2ChecklistItem) []*model.BidReviewV2ChecklistItem {
	if len(items) <= 1 {
		return items
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]*model.BidReviewV2ChecklistItem, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		if _, dup := seen[item.ItemKey]; dup {
			continue
		}
		seen[item.ItemKey] = struct{}{}
		out = append(out, item)
	}
	return out
}

var (
	checklistPrefixRe = regexp.MustCompile(`^(?:否决/实质性条款响应：|资格/业绩要求核对：|材料齐套：|评分对标：)`)
	checklistNoiseRe  = regexp.MustCompile(`[\s\p{P}\p{S}]+`)
)

// mergeSemanticChecklistItems 对合规性与完整性维度中由预设/否决条款/字段/材料齐套重复生成的同义检查项进行归并。
// 约束：
//  1. consistency / format / competitiveness(评分对标) / rule / user 项一律原样保留，绝不合并；
//  2. 合并时保留更高风险等级（severity、risk_tier），补充招标页码与原文引用，并把被合并项独有的具体约束拼入 requirement，不丢失任何废标条件。
func mergeSemanticChecklistItems(items []*model.BidReviewV2ChecklistItem) []*model.BidReviewV2ChecklistItem {
	if len(items) <= 1 {
		return items
	}
	out := make([]*model.BidReviewV2ChecklistItem, 0, len(items))
	for _, cand := range items {
		if cand == nil {
			continue
		}
		if !isChecklistMergeable(cand) {
			out = append(out, cand)
			continue
		}
		merged := false
		for _, exist := range out {
			if !isChecklistMergeable(exist) {
				continue
			}
			if shouldMergeChecklistItems(exist, cand) {
				mergeChecklistInto(exist, cand)
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, cand)
		}
	}
	return out
}

func isChecklistMergeable(item *model.BidReviewV2ChecklistItem) bool {
	if item == nil {
		return false
	}
	if item.Dimension != DimensionCompliance && item.Dimension != DimensionCompleteness {
		return false
	}
	if item.Source != SourcePreset && item.Source != SourceAnalysis {
		return false
	}
	return !strings.HasPrefix(item.ItemKey, "score:") &&
		!strings.HasPrefix(item.ItemKey, "rule:") &&
		!strings.HasPrefix(item.ItemKey, "consistency:") &&
		!strings.HasPrefix(item.ItemKey, "format:")
}

func normalizeChecklistTopic(title string) string {
	s := strings.TrimSpace(checklistPrefixRe.ReplaceAllString(strings.TrimSpace(title), ""))
	s = checklistNoiseRe.ReplaceAllString(strings.ToLower(s), "")
	for _, suffix := range []string{
		"材料齐套与有效性", "齐套与有效性", "完整与时效", "响应完整", "完整性",
		"缴纳凭证", "复印件", "扫描件", "证明材料", "证明文件", "证明", "合规", "核对", "检查", "要求", "响应",
	} {
		trimmed := strings.TrimSuffix(s, suffix)
		if len([]rune(trimmed)) >= 3 {
			s = trimmed
		}
	}
	return s
}

// canonicalChecklistBucket 为少数高频重复的通用合规主题分配统一桶号，仅用于把 material:* 重复项收编回对应预设/条款项。
func canonicalChecklistBucket(item *model.BidReviewV2ChecklistItem) string {
	key := item.ItemKey
	switch key {
	case "preset:bid_security":
		return "bid_security"
	case "preset:signature_seal":
		return "signature_seal"
	case "preset:deviation_table":
		return "deviation_table"
	}
	topic := normalizeChecklistTopic(item.Title)
	switch {
	case strings.Contains(topic, "投标保证金") || topic == "保证金":
		return "bid_security"
	case strings.Contains(topic, "授权委托书") || strings.Contains(topic, "法定代表人身份") || strings.Contains(topic, "签字盖章"):
		return "signature_seal"
	case strings.Contains(topic, "偏离表"):
		return "deviation_table"
	default:
		return ""
	}
}

func shouldMergeChecklistItems(exist, cand *model.BidReviewV2ChecklistItem) bool {
	if exist.ItemKey == cand.ItemKey {
		return true
	}
	// preset 彼此之间保持独立，不互相合并
	if exist.Source == SourcePreset && cand.Source == SourcePreset {
		return false
	}
	// material:* 命中高频通用桶（保证金 / 签章授权 / 偏离表）时，归并到已有预设或条款项
	if strings.HasPrefix(cand.ItemKey, "material:") {
		if eb, cb := canonicalChecklistBucket(exist), canonicalChecklistBucket(cand); eb != "" && eb == cb {
			return true
		}
	}
	t1 := normalizeChecklistTopic(exist.Title)
	t2 := normalizeChecklistTopic(cand.Title)
	if len([]rune(t1)) < 3 || len([]rune(t2)) < 3 {
		return false
	}
	if t1 == t2 {
		return true
	}
	// 仅对较具体主题（>= 4 字）允许包含关系或高字符双元相似度归并，避免把细项误吞入泛化预设项
	if exist.ItemKey == "preset:qualification" || exist.ItemKey == "preset:technical_response" || exist.ItemKey == "preset:commercial_response" {
		return false
	}
	r1, r2 := []rune(t1), []rune(t2)
	if len(r1) >= 4 && len(r2) >= 4 && (strings.Contains(t1, t2) || strings.Contains(t2, t1)) {
		return true
	}
	return bigramJaccard(r1, r2) >= 0.72
}

func bigramJaccard(a, b []rune) float64 {
	if len(a) < 2 || len(b) < 2 {
		return 0
	}
	setA := make(map[string]struct{}, len(a)-1)
	for i := 0; i < len(a)-1; i++ {
		setA[string(a[i:i+2])] = struct{}{}
	}
	setB := make(map[string]struct{}, len(b)-1)
	inter := 0
	for i := 0; i < len(b)-1; i++ {
		bg := string(b[i : i+2])
		if _, dup := setB[bg]; dup {
			continue
		}
		setB[bg] = struct{}{}
		if _, ok := setA[bg]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func severityRank(s string) int {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "high":
		return 3
	case "medium":
		return 2
	default:
		return 1
	}
}

func riskTierRank(t string) int {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case RiskTierBlocker:
		return 3
	case RiskTierDeduction:
		return 2
	default:
		return 1
	}
}

func mergeChecklistInto(dst, src *model.BidReviewV2ChecklistItem) {
	if severityRank(src.Severity) > severityRank(dst.Severity) {
		dst.Severity = src.Severity
	}
	if riskTierRank(src.RiskTier) > riskTierRank(dst.RiskTier) {
		dst.RiskTier = src.RiskTier
	}
	if dst.TenderPage == 0 && src.TenderPage > 0 {
		dst.TenderPage = src.TenderPage
	}
	if strings.TrimSpace(dst.TenderQuote) == "" && strings.TrimSpace(src.TenderQuote) != "" {
		dst.TenderQuote = src.TenderQuote
	}
	srcReq := strings.TrimSpace(src.Requirement)
	dstReq := strings.TrimSpace(dst.Requirement)
	if srcReq != "" && !strings.Contains(dstReq, srcReq) && bigramJaccard([]rune(dstReq), []rune(srcReq)) < 0.75 {
		if dstReq == "" {
			dst.Requirement = srcReq
		} else {
			dst.Requirement = dstReq + "\n补充要求：" + truncateRunes(srcReq, 220)
		}
	}
	srcEv := strings.TrimSpace(src.ExpectedEvidence)
	dstEv := strings.TrimSpace(dst.ExpectedEvidence)
	if srcEv != "" && !strings.Contains(dstEv, srcEv) {
		if dstEv == "" {
			dst.ExpectedEvidence = srcEv
		} else {
			dst.ExpectedEvidence = truncateRunes(dstEv+"；"+srcEv, 240)
		}
	}
}
