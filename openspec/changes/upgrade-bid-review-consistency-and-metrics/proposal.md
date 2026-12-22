# Proposal

## Why

当前标擎“标书审核”模块以单条目 RAG 检索（`top_k=6`）为核心，仅提供合规性、完整性、竞争力与暗标版式四个维度，缺少真实招投标封标前最核心的“全书前后一致性审核”、“招投标双向基准/清单参数对表”、“报价表确定性算术复核”、“招标补遗覆盖”与“封标决策级风险指标”能力；同时原“暗标版式”维度在占业务多数的明标项目中完全空转，导致产品在真实业务推广与封标评审场景下存在明显短板。本次变更旨在将标书审核模块升级为贴合真实招投标业务的完整工程闭环，从根本上解决跨页漏检、算术幻觉与风险信号扁平化问题。

## What Changes

- **BREAKING** 升级标书审核维度为 MECE 五维体系：保留 `compliance`（合规性）、`completeness`（完整性）、`competitiveness`（竞争力），**新增 `consistency`（一致性）核心维度**，并将原 `format`（暗标版式）改造升级为明暗标通用的 **“规范与版式”** 维度（明标默认执行模板占位符残留、空页/无文本层扫描页、目录与页码规范检查；暗标项目自动叠加身份词泄露与页眉页脚脱敏检查）。
- **招标解析基准能力联动补齐**：扩展 `smart-bid` 库中 `bid_analysis_v3_field_catalog` 固定必提字段，补齐工期/交货期（`delivery_period`）、质保期（`warranty_period`）、付款方式（`payment_terms`）、核心人员配置要求（`key_personnel_requirements`）及采购清单/技术参数表（`procurement_items_table`）；同步对齐审核直抽通道（`tender_direct.go`）与快照冻结结构（`analysisSnapshot`），并打通 `bid_review_v2_file.file_role = 'addendum'` 招标澄清/补遗文件高优覆盖原招标基准的完整链路。
- **投标文件表格结构化入库**：开启投标文件 Docling 精准表格解析（`IncludeTables: true`），将结构化二维网格持久化至 `bid_review_v2_document_block.table_json`，为报价表算术复核与招投标清单逐行对表提供零幻觉数据源。
- **全书事实账本 + 双轨一致性引擎**：新增 `consistency_scan` 审核阶段（融合确定性扫描层 + `bid-agent` 全书 Map-Reduce 事实抽取与语义消歧层），覆盖 100% 投标页，实现：
  1. 招投标双向基准一致性核对（项目身份、限价、保证金、有效期、工期、质保、核心人员）；
  2. 投标文件内部 6 大类跨页前后一致性核对（报价总额与大小写、工期与进度计划、质保与售后、投标有效期与授权/签署日期、项目经理及团队简历/证书/社保、偏离表与正文口径）；
  3. 他项目/他甲方串标残留词排查；
  4. 报价表确定性代码算术复核（单价 × 数量 = 合价、分项之和 = 小计/总计、大小写换算、超限价/分项限价校验）；
  5. 招投标采购清单/核心技术参数逐行对表（漏报项、数量/单位偏差、★/▲ 参数负偏离）。
- **决策级指标体系、工作台交互与报告升级**：扩展后端汇总模型、API 返回字段、前端审核详情工作台与多 Sheet Excel 导出报告，提供“废标阻断红线分层（封标红绿灯）”、“一致性健康度与扫描覆盖度指标”、“竞争力得分三段拆解（已稳拿 / 待整改可挽回 / 硬性失分）”以及多页冲突证据一键对比溯源。
- **测试历史数据清理**：本阶段无需兼容旧测试数据，实施时按需清理 `smart-bid` 与 `agent-postgres` 中的历史测试审核与招标解析记录及对应表结构升级。

## Capabilities

### New Capabilities
- `tender-baseline-extraction`: 招标解析固定基准字段补齐、审核直抽口径统一与招标澄清/补遗文件（`addendum`）高优覆盖基准能力。
- `bid-review-five-dimensions`: 标书审核 MECE 五维体系、明暗标通用“规范与版式”扫描、流水线阶段编排与清单收编规则。
- `bid-review-consistency-engine`: 全书事实账本、双轨一致性交叉核验（招投标基准 + 投标内部 6 大类 + 串项目残留）、报价表确定性算术复核、招投标清单/核心技术参数逐行对表及多页防幻觉证据链。
- `bid-review-decision-metrics`: 封标红绿灯与废标阻断级红线分层、一致性健康度与覆盖度指标、竞争力三段得分拆解、前端多页冲突溯源工作台与多 Sheet Excel 报告升级。

### Modified Capabilities
<!-- 当前 openspec/specs/ 下尚无既有能力规范，全部作为 New Capabilities 建档 -->

## Impact

- **数据库（MySQL `smart-bid` & Postgres `agent-postgres`）**：扩展 `bid_analysis_v3_field_catalog` 固定字段种子；扩展 `bid_review_v2_project` 指标列与 `bid_review_v2_checklist_item` 风险阻断级别列，新增 `bid_review_v2_fact_ledger`（或持久化事实账本表）；重跑 `gorm.io/gen` 生成模型与查询代码；同步清理测试期历史审核/解析记录与对应 `agent-postgres` 向量/Checkpointer 数据。
- **Go 后端（`bid-engine-backend`）**：影响 `pkg/handler/bidanalysisv3/`、`pkg/handler/bidreview/`、`pkg/repo/bidreview/`、`pkg/repo/agentclient/` 及相关路由/DTO。
- **Python Agent（`bid-agent`）**：影响 `app/graphs/review/`（新增全书事实抽取与冲突消歧接口 `/v1/review/consistency` 及清单/参数对表工作流）与 `app/core/models.py`。
- **Next.js 前端（`bid-engine-frontend`）**：影响 `components/audit/`（创建弹窗支持补遗文件上传、五维工作台、封标决策看板、多页冲突证据卡片、规范与版式/一致性筛选、规则库五维选项）与 `service/audit/`。
