# Design

## Context

本设计服务于 `proposal.md` 中定义的“标书审核五维重构、全书一致性引擎与决策指标体系”工程闭环，跨四个子系统协作：
- **MySQL `smart-bid`**：招标解析 V3（`bid_analysis_v3_*`）与标书审核 V2（`bid_review_v2_*`）主存；
- **Go 后端（`bid-engine-backend`）**：任务队列编排、文件/表格解析入库、确定性扫描、事实聚合与算术验算、指标汇总与 API/Excel 导出；
- **Python Agent（`bid-agent` + `agent-postgres`）**：长文档并行语义事实抽取、候选冲突语义消歧、采购清单/技术参数智能对表，以及既有单条目多跳取证子图；
- **Next.js 前端（`bid-engine-frontend`）**：审核创建（含补遗文件）、五维工作台、封标决策看板、多页冲突 PDF 溯源与规则库。

现有架构的关键事实与约束（经 CodeGraph 与实库验证）：
1. `bid_analysis_v3_field_catalog` 现有 22 条系统必提字段，其中 `technical_delivery`、`commercial_contract`、`qualification_performance` 三个分类下无固定必提字段；`tender_direct.go` 仅提取 3 个基础字段。
2. `bid_review_v2_file` 已存在 `file_role` 列（`main / addendum`），但创建接口与解析流水线尚未消费补遗角色。
3. `bid_review_v2_document_block` 已存在 `table_json` 列，但 `stageBidParse` 调用 Docling 时未开启 `IncludeTables: true`，导致投标文件未落盘结构化表格网格。
4. `bid_review_v2_evidence` 原生支持一条检查项关联多条 `tender / bid / material` 证据，前端 `source-pdf-panel.tsx` 已支持按页跳转定位。
5. 数据库建表严禁使用外键约束，所有关联由应用层维护并建立普通索引。
6. 当前环境仅包含测试数据，无需历史审核/解析数据迁移兼容，可直接清理旧测试记录并执行干净表结构升级。

## Goals / Non-Goals

**Goals:**
- 实现覆盖 100% 投标页的“全书事实账本 + 确定性计算/扫描 + 语义消歧”混合一致性引擎，彻底摆脱单次 RAG Top-K 漏页与 LLM 算术幻觉。
- 打通招标解析 V3 与审核直抽双路径的统一“招标基准卡（Tender Baseline）”，并原生支持补遗文件（`addendum`）高优覆盖。
- 将审核维度重构为 MECE 五维（`compliance / consistency / completeness / competitiveness / format`），使明标与暗标项目在所有维度均有高价值产出。
- 落地封标红绿灯（`blocker / deduction / advisory` 三层风险）、一致性健康度、审标覆盖度与竞争力三段得分拆解，并在工作台与 Excel 报告完整透出。

**Non-Goals:**
- 本期不引入多模态视觉大模型（VLM）对扫描图片进行公章真伪识别或印章像素级检测（无文本层扫描页通过 `coverage_metrics` 与 `format` 扫描精准标注页码交人工兜底）。
- 本期不做跨投标人/多份标书之间的外部围标查重引擎（聚焦单项目内“他项目/他甲方串标残留词”自查）。
- 本期不修改标书生成（`bidgen`）主链路逻辑。

## Decisions

### Decision 1: 新增独立阶段 `consistency_scan`，采用“Go 确定性引擎 + `bid-agent` 全书 Map-Reduce 抽取与消歧”混合架构

- **选型理由**：一致性审查天然包含两类截然不同的工作负载——确定性计算（报价表算术、大小写转换、项目编号/占位符全书正则扫描）与语义理解（跨 200 页识别不同表述的工期/质保期/人员承诺、区分合理分阶段拆解与实质矛盾、清单逐行语义对齐）。如果全部交给既有 `ReviewItemSubgraph`（Top-K RAG），必然漏页且算术不可靠；如果全部堆在 Go 后端裸调 LLM，会丢失 `bid-agent` 的并发限流、LangFuse 可观测性与 `verify_citation` 引文校验基础设施。
- **架构流转**：

```text
tender_parse (主招标 + addendum补遗覆盖 -> 统一 Tender Baseline 快照)
    |
    v
bid_parse (PDF转换 + Docling含精准表格 -> MySQL pages/blocks[table_json] + pgvector)
    |
    v
checklist_build (MECE五维清单: compliance/consistency/completeness/competitiveness/format)
    |
    v
consistency_scan [新增阶段]
    |-- (A) Go 确定性层: 报价表算术复核 + 大小写验算 + 高频编号/实体统计
    |-- (B) bid-agent /v1/review/consistency (SSE/Batch):
    |       1) Map: 全书按页窗(每窗 6-8 页, 并发受限)并行抽取 7 类结构化事实 -> 0-Token 引文校验
    |       2) Reduce: 落库 bid_review_v2_fact_ledger + 按实体聚合成候选冲突 + 招投标基准比对
    |       3) Disambiguate: LLM 语义消歧(排除总分/阶段拆分与历史业绩中的他甲方)
    |       4) Line-Match: 招标采购清单/核心技术参数表 vs 投标报价/偏离表逐行对齐
    `-- 统一落库 consistency 维度 Finding + 多页 Evidence + Fact Ledger
    |
    v
agent_verdict (跳过 consistency 与 format，聚焦 compliance / completeness / competitiveness 多跳取证)
    |
    v
format_scan (明暗标通用: 占位符/空页与扫描页/目录页码；暗标叠加: 身份词/页眉页脚)
    |
    v
scoring (五维汇总 + 竞争力三段拆解: secured/recoverable/lost)
    |
    v
finalize (封标红绿灯 seal_readiness + 三层风险计数 + 一致性与覆盖度指标)
```

- **备选方案与权衡**：曾考虑把一致性作为 `agent_verdict` 内部的新增工具让子图自己去全书翻页，但子图 `max_steps=3` 无法覆盖 200 页全书，放大轮次则会导致每条清单项重复扫全书、Token 成本呈平方级增长。Map 一次建立全书事实账本、Reduce 复用于全部一致性检查项，成本线性可控且召回率接近 100%。

### Decision 2: 招标解析固定字段补齐与补遗（`addendum`）高优覆盖模型

- **招标解析 V3 扩展**：在 `bid_analysis_v3_field_catalog` 新增 5 条 `required_extract = 1` 系统字段（写入 MySQL 并同步维护在 SQL 初始化脚本中）：
  1. `delivery_period`（工期 / 交货期 / 服务期，`category_key = technical_delivery`，`value_type = text`）
  2. `procurement_items_table`（采购清单与核心技术参数表，`category_key = technical_delivery`，`value_type = table`，要求输出含“序号、品目/项名称、规格与核心参数、数量、单位、星号标记”的 GFM Markdown 表格）
  3. `warranty_period`（质保期 / 维保期，`category_key = commercial_contract`，`value_type = text`）
  4. `payment_terms`（付款方式与节点，`category_key = commercial_contract`，`value_type = text`）
  5. `key_personnel_requirements`（核心人员配置与社保要求，`category_key = qualification_performance`，`value_type = list`）
- **审核直抽对齐**：升级 `tender_direct.go` 的 `tenderExtractSystemPrompt`，使直抽模式输出与 V3 一致的 `fields` 键集合（17 个核心基准键 + 资格业绩）以及 `procurement_items` 表格；同时把 `snapshot.go` 中的 `analysisSnapshot` 扩展增加 `Baseline`（规范化键值映射，含来源文件 ID、角色 `main/addendum`、页码、引文与被覆盖历史 `OverriddenFrom`）与 `ProcurementItems []snapshotProcurementItem`。
- **补遗文件覆盖机制**：
  - 前端新建审核弹窗及 `POST /v2/projects`、`POST /v2/projects/from-gen` 新增可选 multipart 字段 `tender_addendum_files`；入库 `bid_review_v2_file` 时 `file_type = "tender"`、`file_role = "addendum"`，按上传顺序写入 `sort_order`。
  - 在 `stageTenderParse` 中：先加载主招标快照（复用 V3 或直抽 `file_role = 'main'` 文件），再按 `sort_order` 顺序对所有 `file_role = 'addendum'` 补遗文件执行直抽解析；若补遗提取到同 `field_key` 的有效新值或变更条款，则以补遗值覆写 `Baseline` 与 `Fields` 生效值，并将原主招标值记入 `OverriddenFrom`，同时自动同步更新 `IsAnonymous` 推断与 `ScoringRows` / `ProcurementItems`。

### Decision 3: 投标文件结构化表格入库与 0 幻觉算术复核引擎

- **表格结构化持久**：在 `stageBidParse` 中启用 `IncludeTables: true`（`TableMode: "accurate"`），扩展 `parse.go` 中的 `parsedBlock` 增加 `TableJSON string` 字段，把 Docling `table.Data.Grid` 序列化为标准二维 JSON 结构 `{"headers":[...],"rows":[[...]],"page_no":N}` 写入 `bid_review_v2_document_block.table_json`（`block_type = "table"`）。
- **确定性报价算术引擎（Go `pkg/handler/bidreview/arithmetic_scan.go`）**：
  - 通过表头关键词（`单价`、`数量`、`合价`/`小计`/`金额`、`总报价`/`投标总价`、`大写`）筛选候选报价表；
  - 纯 Go `decimal` / 定点数（分，精确到 0.01 元）执行：
    - 行校验：`|单价 × 数量 - 合价| > 0.01` → 记录行号、品目、期望值、实填值、差额；
    - 汇总校验：`|Σ分项合价 - 表尾合计| > 0.01`（自动识别分节小计避免重复累加）；
    - 中文大写转数值解析器（支持“人民币”“整/正”“万/亿/仟/佰/拾/元/角/分”及常见繁体写法），对表内与全文抓取的大小写对执行精确比对；
    - 最高限价比对：将识别出的最终总报价与招标 `total_ceiling_amount`（及分标段限价）做数值比较。
  - 所有算术判定直接以 `engine = "rule"`、`confidence = "high"` 落库，杜绝 LLM 心算错误。

### Decision 4: 数据模型变更（无外键约束，遵循 `gorm.io/gen` 规范）

所有表变更直接作用于本地 `smart-bid` MySQL，并同步更新 `docs/sql/smart-bid.sql` 保持文档一致，**严禁任何 `FOREIGN KEY` / `REFERENCES` 定义**：

1. **新增表 `bid_review_v2_fact_ledger`（全书事实账本表）**：
   - 列：`id BIGINT PK AUTO_INCREMENT`、`project_id BIGINT NOT NULL`、`fact_category VARCHAR(32) NOT NULL`（`identity/price/schedule/warranty/validity/team/deviation/external_entity`）、`fact_key VARCHAR(64) NOT NULL`、`raw_value TEXT`、`normalized_value VARCHAR(512) NOT NULL DEFAULT ''`、`file_id BIGINT NOT NULL DEFAULT 0`、`file_name VARCHAR(512) NOT NULL DEFAULT ''`、`page_no INT NOT NULL DEFAULT 0`、`quote TEXT`、`section_hint VARCHAR(128) NOT NULL DEFAULT ''`、`source_engine VARCHAR(16) NOT NULL DEFAULT 'llm'`（`rule/llm`）、`created_at DATETIME`。
   - 索引：`idx_project_cat_key(project_id, fact_category, fact_key)`、`idx_project_page(project_id, page_no)`。
2. **扩展表 `bid_review_v2_checklist_item`**：
   - 新增列：`risk_tier VARCHAR(16) NOT NULL DEFAULT 'deduction'`（`blocker / deduction / advisory`），更新 `dimension` 注释为 `compliance/consistency/completeness/competitiveness/format`，`source` 支持 `consistency`。
   - 新增索引：`idx_project_risk_tier(project_id, risk_tier)`。
3. **扩展表 `bid_review_v2_project`**：
   - 新增决策指标列：
     - `blocker_count INT NOT NULL DEFAULT 0`
     - `deduction_count INT NOT NULL DEFAULT 0`
     - `advisory_count INT NOT NULL DEFAULT 0`
     - `seal_readiness VARCHAR(16) NOT NULL DEFAULT ''`（`blocked / caution / ready`）
     - `score_secured DECIMAL(10,2) NOT NULL DEFAULT 0.00`
     - `score_recoverable DECIMAL(10,2) NOT NULL DEFAULT 0.00`
     - `score_lost DECIMAL(10,2) NOT NULL DEFAULT 0.00`
     - `metrics_json TEXT NULL`（存储 `consistency_metrics` 与 `coverage_metrics` 结构化 JSON，避免频繁加稀疏列）。
4. **更新 `bid_review_v2_stage_run` 与阶段权重**（总和 = 100）：
   - `tender_parse(25)` → `bid_parse(20)` → `checklist_build(5)` → `consistency_scan(18)` → `agent_verdict(24)` → `format_scan(4)` → `scoring(2)` → `finalize(2)`。

### Decision 5: `bid-agent` 新增 `/v1/review/consistency`（LangGraph SSE + Checkpointer + 条件回查循环）与 `query_fact_ledger` 协同

为充分释放系统已引入的 LangGraph（`StateGraph`、`Send`、`AsyncPostgresSaver`、`get_stream_writer`）在正确性与稳定性上的红利，在 `bid-agent/app/graphs/review/` 新增独立模块 `consistency.py` 与流式路由 `POST /v1/review/consistency`：
- **输入**：`project_id`、`llm_config`、`tender_baseline`（冻结的招标基准卡 + 采购清单表）、`bidder_company_name`、`pages`（投标全书页列表，带 `file_id / file_name / page_no / content`）、`bid_tables`（结构化表格摘要，用于清单/参数逐行对表）、`max_concurrency`。
- **LangGraph 状态图与稳定性保障（`ConsistencyGraph`，`thread_id = "review:{project_id}:consistency"`）**：
  1. **`AsyncPostgresSaver` 断点续跑 + SSE 实时流式推送**：与 `bidgen` 同款 Checkpointer 模式，支持长标书页窗扫描断点续跑，边执行边通过 `stream_mode="custom"` 推送 `progress`、`fact_batch`、`consistency_finding`、`done` 事件；Go 后端复用取消监听协程在 2 秒内断开 SSE 停止推理，消除网关超时与限流重头再来风险。
  2. **`extract_window_facts`（`Send` 动态扇出 + 单窗引文自检）**：按 6~8 页窗口（带 1 页重叠）`Send` 并发抽取 7 类事实与疑似外部机构/项目实体；每窗输出立即经 `citation.py` 做 0-Token 原文重合度校验，不合格可局部重试 1 次，最终由 Reducer 去重归约至全书事实账本。
  3. **`cluster_and_compare` → `disambiguate_node`（含条件回查边 `read_adjacent_pages`）**：按 `fact_key` 聚合多页取值并与 `tender_baseline` 比对生成候选冲突；语义消歧节点若判断某处冲突因页窗截断导致上下文不全（例如跨页总分拆分、需查上页标题确认是否属于历史业绩），通过条件边路由至 `read_adjacent_pages` 追读相邻 1~2 页原文后再终判（上限 1 轮回查）。
  4. **`procurement_match_node`**：当 `procurement_items_table` 非空时，将招标采购清单/核心技术参数与投标结构化表格及偏离表逐行对齐，输出漏报、数量/单位偏差与星号参数负偏离结果。
  5. **`verify_all_citations`**：终审 0-Token 引文防幻觉校验（不通过自动打回修正 1 次，仍不通过则剔除未证实页码并降级）；对高危且低置信度的一致性疑点标注 `needs_hitl = true`，由 Go 后端无缝落库为 `hitl_status = "waiting_input"` 复用现有人工介入闭环。
- **反哺既有 `ReviewItemSubgraph`**：在 Go 侧暴露内部接口 `GET /internal/agent/review/fact-ledger`，并在 `bid-agent/app/graphs/review/tools.py` 新增第 6 个 0-Token 工具 `query_fact_ledger`，使 `agent_verdict` 阶段审核合规性/完整性/竞争力项时可直接查询全书事实账本并精准定位全部关联页码。
- **清理联动**：重跑 `consistency_scan` 或删除项目时，同步清理 `review:{project_id}:consistency` Checkpointer 记录。

### Decision 6: 风险阻断层级 `risk_tier` 判定规则与动态刷新

- 清单生成时按默认规则赋予 `risk_tier`：
  - `blocker`：否决/废标条款、★星号条款、报价算术与大小写、超最高限价、项目身份与他项目串标残留、招投标/内部重大前后一致冲突、暗标身份硬泄露、资格材料缺失/过期；
  - `deduction`：竞争力评分项、业绩/商务响应不完整、非关键清单/参数偏差、一般材料待补强；
  - `advisory`：规范与版式（明标占位符若为高危可升 `blocker`，空白/扫描页与目录页码偏移为 `advisory`）、低风险建议项。
- 动态重算：在 `stageFinalize`、人工复核状态更新（`UpdateChecklistItem`）、单项复检/HITL 恢复（`RecheckItem / ResumeItem`）及整改状态更新（`UpdateRemediation`）后统一调用 `recomputeProjectMetrics`，确保关闭（`review_status = confirmed` 或整改 `done/ignored`）所有 `blocker` 项后，`blocker_count` 与 `seal_readiness` 实时刷新。

### Decision 7: 前端工作台升级原则（遵循 `$hallmark` 设计规范）

- 实施前端组件改造（`create-modal.tsx`、`detail.tsx`、`check-list-panel.tsx`、`check-item-card.tsx`、`project-card.tsx`、`rule-library.tsx`、`types.ts`）时，启用 `$hallmark` 技能规划视觉层次：
  - 顶部新增紧凑型“封标决策条”（红绿灯胶囊 + 阻断/扣分/提示三层计数 + 一致性健康度 + 扫描覆盖度提示 + 竞争力三段分值条），不挤压下方双栏主工作区；
  - 检查项卡片对多页证据按 `招标基准` / `投标定位` / `企业素材` 分组渲染，支持一键切换点击定位至右侧 PDF 面板；
  - 严格遵守产品文案规范，杜绝 `「」` / `『』`。

## Risks / Trade-offs

- **[长标书全书抽取耗时与 Token 成本]** → 每 6~8 页一个窗口并发抽取（复用 `max_concurrency` 限流），仅提取精简 JSON 事实卡（不复述正文）；对于 200 页标书约 28 个窗口，4 并发下耗时约 35~60 秒，成本与现有逐条取证相当且远低于多跳全书翻页。同时在 `consistency_scan` 阶段通过进度回调实时推送已完成页窗比例。
- **[投标文件开启 `IncludeTables: true` 后 Docling 解析时间增加]** → 精准表格模式对纯文字页开销极低，仅对含表格页增加耗时；保持现有 10 分钟单文件超时与分页分块保护，若 `table_json` 为空则算术复核优雅降级为文本层正则大小写/总价校验，不阻塞流水线。
- **[“他项目串标残留”易在“历史业绩/合同案例”章节产生误报]** → 在抽取阶段要求记录 `section_hint`（如“类似项目业绩/合同复印件”），并在语义消歧节点显式过滤业绩案例章节中出现的历史甲方与历史项目编号，仅对正文承诺/封面/投标函/实施方案/售后章节中的异类主体触发高风险告警。
- **[报价表结构多样（合并单元格、多级小计、含税/不含税双列）导致算术误报]** → 算术引擎采用保守精确原则：仅当明确识别到同一行的单价、数量、合价三列数值且非多级小计行时触发行算术告警；若检测到“小计”与“总计”并存则按层级求和，避免重复累加引发误报。
- **[招标补遗文件与原招标文件表述存在局部修订而非全文替换]** → 采用“字段级覆写 + 保留原值追溯（`OverriddenFrom`）+ 补遗条款置顶注入”的增量覆盖策略，不粗暴丢弃主招标未修改章节。

## Migration Plan

因当前环境均为测试数据（已与用户确认可清理历史审核与解析记录）：
1. **清理测试数据**：执行一次性清理脚本清空本地 MySQL `smart-bid` 中的历史 `bid_review_v2_*` 与 `bid_analysis_v3_*` 测试项目记录，并清理 `agent-postgres` 中对应的 `idx_bid_pages`、`checkpoints` 等残留审标数据。
2. **执行数据库 DDL 与目录初始化**：
   - 在 `smart-bid` 执行无外键约束的 DDL：新建 `bid_review_v2_fact_ledger`、扩展 `bid_review_v2_project` 与 `bid_review_v2_checklist_item` 列与索引；
   - 向 `bid_analysis_v3_field_catalog` 写入 5 条新系统必提字段；
   - 同步更新 `docs/sql/smart-bid.sql`；
   - 运行 `bid-engine-backend/cmd/db/gen.go` 重新生成 GORM 模型与查询代码。
3. **分模块发布与自检**：依次完成后端、Python `bid-agent` 与前端变更，执行 Go 单测/编译检查、Python `pytest`、前端 `npx tsc --noEmit` / `yarn build`，以及全改动文件文案自检（禁止 `「」`/`『』`）。
