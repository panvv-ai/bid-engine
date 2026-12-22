# Tasks

## 1. 数据库表结构变更、测试数据清理与模型生成

- [x] 1.1 在本地 MySQL `smart-bid` 中清理历史测试审核与招标解析数据，并清理 `agent-postgres` 对应 `idx_bid_pages` 与审标 Checkpointer 残留记录；查询确认 `bid_review_v2_project`、`bid_analysis_v3_project` 行数为 0。
- [x] 1.2 在 `smart-bid` 执行无外键约束的表结构变更：新建 `bid_review_v2_fact_ledger` 表并建立普通索引；为 `bid_review_v2_checklist_item` 新增 `risk_tier` 列及索引；为 `bid_review_v2_project` 新增 `blocker_count`、`deduction_count`、`advisory_count`、`seal_readiness`、`score_secured`、`score_recoverable`、`score_lost`、`metrics_json` 列；通过 `SHOW COLUMNS` 与 `SHOW CREATE TABLE` 验证无任何外键约束且索引完备。
- [x] 1.3 向 `smart-bid` 的 `bid_analysis_v3_field_catalog` 写入 5 条新固定必提字段（`delivery_period`、`procurement_items_table`、`warranty_period`、`payment_terms`、`key_personnel_requirements`），同步更新 `docs/sql/smart-bid.sql`；执行 `SELECT` 验证 27 条固定字段目录顺序、分类与描述完整。
- [x] 1.4 在 `bid-engine-backend/cmd/db/gen.go` 中补充 `bid_review_v2_fact_ledger` 模型生成配置并运行 `gorm.io/gen` 重新生成 `pkg/db/model/` 与 `pkg/db/query/` 代码，执行 `go build ./...` 确认编译通过。

## 2. 招标基准抽取、补遗覆盖与投标表格结构化入库（Go 后端）

- [x] 2.1 扩展 `bid-engine-backend/pkg/handler/bidreview/snapshot.go` 中的 `analysisSnapshot`（增加统一 `Baseline` 键值映射、`OverriddenFrom` 覆盖记录与 `ProcurementItems` 采购清单结构）及从 `bidanalysisv3` 解析库加载逻辑，补充单元测试验证新基准字段与采购清单表解析正确。
- [x] 2.2 升级 `bid-engine-backend/pkg/handler/bidreview/tender_direct.go` 的抽取提示词与合并逻辑，支持完整 17 项核心基准字段与采购清单表直抽，并实现 `file_role = 'addendum'` 补遗文件按 `sort_order` 顺序高优覆写原招标基准与条款；编写单元测试覆盖“主招标 + 多份补遗覆写与溯源”场景。
- [x] 2.3 改造 `bid-engine-backend/pkg/handler/bidreview/handlers.go` 的 `CreateProject` 与 `CreateFromGen` 接口，支持接收可选 multipart 参数 `tender_addendum_files` 并以 `file_type="tender", file_role="addendum"` 落库；执行接口层单测或请求验证确认主/补遗文件角色与排序正确保存。
- [x] 2.4 在 `bid-engine-backend/pkg/handler/bidreview/parse.go` 与 `pipeline.go` 的 `stageBidParse` 中启用投标文件精准表格提取（`IncludeTables: true`），将 Docling `table.Data.Grid` 序列化写入 `bid_review_v2_document_block.table_json`；通过单测验证表格 JSON 序列化与 `GetBlocksByProjectType(ctx, projectID, "table", ...)` 读取正常。

## 3. MECE 五维体系、流水线编排与通用“规范与版式”扫描（Go 后端）

- [x] 3.1 更新 `bid-engine-backend/pkg/repo/bidreview/const.go`、`pkg/handler/bidreview/consts.go` 与 `pkg/repo/bidreview/review.go` / `review_impl.go`：新增 `DimensionConsistency = "consistency"`、调整五维顺序与中文名（`format` 改名为“规范与版式”）、新增 `StageConsistencyScan = "consistency_scan"` 及 8 阶段权重与幂等清理逻辑，并实现 `bid_review_v2_fact_ledger` 的增删查 Repo 方法；验证 `go test ./pkg/repo/bidreview/...` 通过。
- [x] 3.2 重构 `bid-engine-backend/pkg/handler/bidreview/checklist.go`：将原零散一致性项收编至 `consistency` 维度并生成完整一致性清单（招投标基准、内部 6 大类前后一致、他项目串标残留、报价算术复核、采购清单/技术参数对表），将 `format` 清单拆分为明暗标通用规范项 + 暗标叠加项，并为所有清单项赋予默认 `risk_tier`（`blocker / deduction / advisory`）；编写单测验证明标与暗标项目的五维清单生成无重键、分类正确。
- [x] 3.3 升级 `bid-engine-backend/pkg/handler/bidreview/format_scan.go`：让 `runFormatScanStage` 对明标与暗标项目均生效，实现模板占位符/异常年份扫描、空白/无文本层扫描页统计（输出具体页码列表）与目录页码核对，并在暗标项目继续执行身份词与页眉页脚扫描；编写覆盖明标与暗标样本的单元测试并全部通过。

## 4. 全书一致性与确定性算术引擎（Python `bid-agent` + Go 后端）

- [x] 4.1 在 `bid-engine-backend/pkg/handler/bidreview/arithmetic_scan.go` 实现确定性报价表算术复核引擎（候选报价表识别、`单价 × 数量 = 合价` 行验算、分项汇总验算、中文大写金额解析与大小写精确比对、超限价校验）；编写覆盖小数舍入、多级小计、大小写不符与超限价边界用例的 Go 单元测试并全部通过。
- [x] 4.2 在 `bid-agent/app/core/models.py`、`app/graphs/review/consistency.py` 与 `app/graphs/review/router.py` 实现 `POST /v1/review/consistency` SSE 流式接口与带 `AsyncPostgresSaver` 断点续跑的 LangGraph `ConsistencyGraph`（`thread_id = review:{project_id}:consistency`）：包含 `Send` 页窗并发抽取 7 类事实 + 单窗 0-Token 引文校验、实体聚类比对、含 `read_adjacent_pages` 条件回查边的语义消歧、采购清单/技术参数逐行对表、终审 `verify_all_citations` 与低置信高危 `needs_hitl` 标注；并在 `app/graphs/review/tools.py` 为既有 `ReviewItemSubgraph` 注入第 6 个工具 `query_fact_ledger`；在 `bid-agent/tests/test_review_consistency.py` 补充单元测试并运行 `pytest` 全部通过。
- [x] 4.3 在 `bid-engine-backend/pkg/repo/agentclient/review.go` 新增 `RunConsistencyStream` SSE 客户端契约，在 Go 内部路由暴露 `GET /internal/agent/review/fact-ledger` 供 `ReviewItemSubgraph` 查询事实账本，并在 `bid-engine-backend/pkg/handler/bidreview/consistency.go` 实现 `stageConsistencyScan`：串联 Go 确定性算术引擎与 `bid-agent /v1/review/consistency`（边收 SSE 边更新进度、支持 2 秒内取消与 `needs_hitl` 挂起落库、重跑时清理 consistency checkpoint），持久化全书事实账本至 `bid_review_v2_fact_ledger`，落库 `consistency` 维度多页证据与判定；同时更新 `verdict.go` 使 `agent_verdict` 跳过已由 `consistency_scan` / `format_scan` 判定的检查项，保留单项复检入口；执行 `go test ./pkg/handler/bidreview/...` 验证通过。

## 5. 决策级指标汇总、动态刷新与 Excel 报告升级（Go 后端）

- [x] 5.1 扩展 `bid-engine-backend/pkg/handler/bidreview/scoring.go` 与 `pipeline.go`：实现 `recomputeProjectMetrics`（计算 `blocker_count / deduction_count / advisory_count`、`seal_readiness`、`score_secured / score_recoverable / score_lost`、`consistency_metrics` 与 `coverage_metrics`），并在 `stageScoring`、`stageFinalize`、人工复核状态更新、单项复检/HITL 恢复与整改状态更新时统一触发重算；编写单元测试验证关闭全部 `blocker` 项后 `seal_readiness` 自动刷新。
- [x] 5.2 更新 `bid-engine-backend/pkg/handler/bidreview/handlers.go` 项目列表/详情 DTO（输出五维统计、封标决策指标、三段得分拆解、一致性健康度与覆盖度指标、`fact_ledger` 概要与检查项 `risk_tier`），并升级 `excel.go` 导出多 Sheet 报告（概览决策指标 + 五维明细含阻断层级与多页证据 + 新增“全书事实与冲突台账” Sheet + 整改清单）；编写导出单元测试验证全部 Sheet 名称与表头完整。

## 6. 前端审核工作台、补遗上传与多页冲突溯源（Next.js 前端）

- [x] 6.1 同步更新 `bid-engine-frontend/components/audit/types.ts`、`service/audit/`（及前端 API 代理检查）：补充 `consistency` 维度元数据与五维顺序、`format` 更名为“规范与版式”、新增 `consistency_scan` 阶段定义、扩展 `ReviewProject` / `ChecklistItem` / `ReviewDetail` 的决策指标与 `risk_tier` 字段类型，并支持新建请求携带 `tender_addendum_files`。
- [x] 6.2 启用 `$hallmark` 设计指导，升级 `bid-engine-frontend/components/audit/create-modal.tsx`（增加可选“招标澄清/补遗文件”上传区，支持顺序展示与移除）与 `project-card.tsx`（展示封标状态标签、阻断红线计数与 8 阶段进度条）。
- [x] 6.3 启用 `$hallmark` 设计指导，升级 `bid-engine-frontend/components/audit/detail.tsx`、`check-list-panel.tsx`、`check-item-card.tsx` 与 `rule-library.tsx`：
  - 详情页顶部增加紧凑型封标决策看板（封标红绿灯、阻断/扣分/提示三层计数、一致性健康度、无文本层扫描页覆盖度提示、竞争力三段分值拆解）；
  - 清单 Tab 切换升级为五维并新增“仅看阻断红线”快捷筛选；
  - 检查项卡片按“招标基准 / 投标多页定位 / 企业素材”分组呈现证据标签，支持一键点击切换至右侧 PDF 面板对应页；
  - 规则库与新增检查项弹窗支持五维选择。

## 7. 全链路联调验证、代码自审与文案合规检查

- [x] 7.1 执行 Go 后端编译与测试（`cd bid-engine-backend && go test ./pkg/repo/bidreview/... ./pkg/handler/bidreview/... ./pkg/handler/bidanalysisv3/... && go build ./...`），并按规范完成一轮后端 Code Review（分层、错误处理、事务边界、并发安全、无外键、前后端 DTO 对齐）。
- [x] 7.2 执行 Python `bid-agent` 测试（`cd bid-agent && pytest`）与前端类型检查/编译（`cd bid-engine-frontend && npx tsc --noEmit && yarn build`），确保零报错。
- [x] 7.3 对全部改动文件执行产品文案合规自检（确认无 `「`、`」`、`『`、`』` 符号），并按需同步刷新 `bid-engine-backend`、`bid-engine-frontend`、`bid-agent` 的 CodeGraph 索引。
