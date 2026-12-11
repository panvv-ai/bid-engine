<p align="center">
  <img src="./bid-engine-frontend/public/bid-engine-mark.png" width="88" alt="标擎 BidEngine Logo">
</p>

<h1 align="center">标擎 BidEngine</h1>

<p align="center">面向招投标全流程的 AI 工作台</p>

<p align="center"><strong>找标 · 评标 · 读标 · 写标 · 审标 · 沉淀</strong></p>

<p align="center">
  <a href="./README.md"><strong>简体中文</strong></a> ·
  <a href="./README.en.md">English</a>
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#功能概览">功能概览</a> ·
  <a href="#技术架构">技术架构</a> ·
  <a href="./CONTRIBUTING.md">参与贡献</a> ·
  <a href="./SECURITY.md">安全报告</a>
</p>

<p align="center">
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-%E2%89%A51.23-blue?logo=go" alt="Go 1.23+"></a>
  <a href="https://nextjs.org/"><img src="https://img.shields.io/badge/Next.js-14.2-black?logo=next.js" alt="Next.js 14.2"></a>
  <a href="https://chakra-ui.com/"><img src="https://img.shields.io/badge/Chakra%20UI-v2.8-teal?logo=chakraui" alt="Chakra UI v2.8"></a>
  <a href="https://langchain-ai.github.io/langgraph/"><img src="https://img.shields.io/badge/LangGraph-AI%20Agent-1C3C3C?logo=langchain" alt="LangGraph"></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-PolyForm%20Noncommercial%201.0.0-blue" alt="PolyForm Noncommercial 1.0.0"></a>
</p>

![招标解析交互演示：从字段结论直达 PDF 原文证据](./images/readme/demo-analysis-evidence.gif)

标擎把分散在多个工具中的招投标工作组织成一条可追溯、可协作的 AI 链路：先持续发现值得跟进的项目，再在标前借助 LangGraph 编排与混合检索完成 Go/No-Go 评标和文档溯源问答，随后将招标文件拆成可核验的字段、条款与风险，驱动 Agent 完成大纲编排、正文写作、口径核验与逐条合规审标，并把企业素材和审核规则沉淀为长期团队资产。

这是一个可本地私有部署、模型可按模块自由配置的专业工作台，而不是只负责生成一段文本的聊天工具。

> 仓库采用源码公开模式，许可证限制商业使用范围；这不等同于 OSI 定义的开源许可。详见[许可与使用范围](#许可与使用范围)。

---

## 为什么是标擎

- **全链路衔接**：情报、评标、解析、生成、审核和素材之间的数据连续流转，避免反复上传、复制和手工整理。
- **Agent 深度编排**：基于 LangGraph + `pgvector` 混合检索驱动评标问标、写标和审标，支持多步取证、人工确认（Human-in-the-Loop）与断点续跑。
- **结论可核验**：字段、条款、风险、问答引用与审核问题均保留原文证据，可直接定位到 PDF 页码与区域。
- **经验可复用**：企业资质、业绩、模板、图片自动构建向量与关键词混合索引，搭配长期投标红线记忆与审核规则持续沉淀。
- **部署与模型可控**：全套服务支持本地容器一键部署，LLM 与 Embedding 均支持 OpenAI 兼容接口，可按业务模块独立配置。

---

## 功能概览

| 模块 | 解决的问题 | 核心能力与产出 |
|---|---|---|
| 标擎驾驶舱 | 多项目并行时进度分散、风险难一眼掌握 | 全局队列监控、待处理预警、业务链路入口与推进漏斗 |
| 招标情报站 | 公告分散，人工筛选成本高 | 多源采集、语义订阅匹配、站内/飞书提醒与内嵌标前评标 |
| 评标 / 问标 | 标前可投性难判断，长文档问答缺依据 | Go/No-Go 评估、资质业绩核验、长期红线记忆与溯源问答 |
| 招标解析 | 长文档难读，关键要求与扣分点易遗漏 | 结构化解析、块级向量索引、PDF 原文联动与右侧问标助手 |
| 投标文件生成 | 从零写标耗时，素材难复用、口径易冲突 | LangGraph 章节编排、精写确认、暗标模式、一致性核验与导出 |
| 投标文件审核 | 人工逐条比对容易漏项，复核成本高 | LangGraph 逐条深核、投标页混合检索、人工复核与整改闭环 |
| 素材库 | 企业材料散落，难以被 AI 稳定检索复用 | 资质/业绩/模板/图片管理、OCR 打标与 `pgvector` 混合索引 |
| 系统管理与协作 | 模型、权限、采集源与追踪治理困难 | 分模块模型配置、失败降级、飞书集成与可选 Langfuse 追踪 |

> 截图用于功能说明，敏感业务信息已脱敏或来自公开招标公告。

### 标擎驾驶舱

打开工作台即可全局掌控当前投标推进状态，无需在多个页面间反复切换。

- 顶部汇总实时执行中任务、待处理/告警风险、当月累计推进与未读情报提醒，支持按今日/近 7 天/本月/今年切换统计周期。
- 六大业务模块卡片直观呈现核心指标，一键直达对应工作区。
- 近期工作支持按模块与状态筛选，失败和待确认任务自动置顶；右侧提供近期活跃趋势柱状图与从寻标收藏到导出成稿的投标推进漏斗。

![标擎驾驶舱：全局任务状态、业务链路与推进漏斗](./images/readme/hero-workbench.png)

### 招标情报站

从人工浏览招标网站，升级为按关注范围持续发现机会并在公告页内直接预评估。

- 多源采集公开招标公告，支持关键词、地区、行业、金额和发布时间筛选。
- 用自然语言描述关注条件，命中订阅后生成站内提醒，并可同步推送到飞书。
- 公告详情内嵌评标/问标面板，可先做标前 Go/No-Go 可行性评估，再一键转入招标解析工作台。
- 管理员可维护采集源、查看批次结果、重试失败任务并手工触发采集。

![招标情报站：公告筛选与订阅提醒](./images/readme/feature-intel.png)

### 评标 / 问标

在正式投入写标前，基于 LangGraph 状态图与 `pgvector` 混合检索完成标前 Go/No-Go 评估、企业素材盘点与文档溯源问答。

- 支持全局工作台、招标情报公告内嵌和招标解析抽屉三类作用域，集中管理多轮评标会话。
- **标前 Go/No-Go 评估**：逐项核对资格条件、业绩合同额、预算与风险，自动检索企业素材库排查资质过期和业绩缺口，输出结构化对照表与可投性结论。
- **跨项目长期红线记忆**：基于 LangGraph Store 持久化保存用户的拒投红线与评审偏好，后续评标自动预警。
- **人工确认联动**：涉及加入“我的关注”、转入招标解析或按蓝图创建标书项目等写操作时，先暂停等待人工确认再执行。

![评标 / 问标：标前可行性评估与企业素材盘点](./images/readme/feature-bid-ask.png)

### 招标解析

上传 PDF、DOC 或 DOCX，在完成结构化解析的同时自动构建招标块级混合索引，让整份招标书既可逐项核验，也可随时深度追问。

- 全流水线覆盖文档规范化、章节识别、字段提取、条款抽取、风险评估、标书蓝图和智能摘要，字段与条款保留原文页码、坐标及多处证据。
- 支持多值字段、跨页表格、告警处理、自定义关注点、暂停和按阶段重跑；确认蓝图后可直接创建标书生成项目。
- **内置文档问标与评标助手**：解析页右侧可随时拉起 Agent 抽屉，自动同步招标块索引（`idx_tender_blocks`），多步检索评分标准原表、付款节点与废标条款，答案附带页码并联动左侧 PDF 原文跳页。

<table>
  <tr>
    <td width="50%"><img src="./images/readme/feature-analysis.png" alt="招标解析：字段结论与 PDF 原文证据联动" /><br /><sub>字段结论与 PDF 原文证据联动</sub></td>
    <td width="50%"><img src="./images/readme/feature-analysis-qa.png" alt="招标解析：右侧内嵌文档问标与评标助手" /><br /><sub>右侧内嵌文档问标与多步取证助手</sub></td>
  </tr>
</table>

### 投标文件生成

基于 LangGraph 父图 + 单章子图编排，让标书写作从单轮文本拼接升级为“查条款、找素材、写正文、做核验”的闭环 Agent 写作。

- 支持空白标书、从招标文件创建和从模板创建；大纲支持增删改、层级调整、排序评审以及从文档标题反向同步。
- **多模式 Agent 写作**：支持整篇生成、按章生成与按章改写，提供精简（3000 字+）/ 标准（5000 字+）/ 详细（8000 字+）三档篇幅，并支持按需开启**精写确认**与**暗标模式**。
- **取证过程透明与自动质检**：写作期间自动混合检索招标条款与企业素材库，顶部实时展示 AI 思考与取证步骤，完成暗标合规、事实依据、评分覆盖与跨章口径一致性核验。
- 支持 TipTap 在线编辑、选区 AI 重写、一键生成审核项目，以及带页码回读的 DOCX / PDF 导出。

<table>
  <tr>
    <td width="50%"><img src="./images/readme/feature-file-gen.png" alt="投标文件生成：大纲、编辑器与章节素材联动" /><br /><sub>大纲编排、在线编辑与章节素材联动</sub></td>
    <td width="50%"><img src="./images/readme/feature-file-gen-res.png" alt="投标文件生成：AI 取证质量核验与写作控制面板" /><br /><sub>AI 取证核验、篇幅档位与暗标/精写控制</sub></td>
  </tr>
</table>

### 投标文件审核

在交付前用 LangGraph 批量父图 + 单条目深核子图，把招标要求、投标响应、企业素材与整改闭环放在同一条检查链路上。

- 支持上传招标和投标文件、关联已有解析项目，或从生成项目一键发起审核；自动为投标文件构建页级混合索引（`idx_bid_pages`）。
- 按合规性、完整性和竞争力生成结构化审核清单，Agent 逐条取证并交叉核验企业资质/业绩素材与引用一致性。
- 支持人工提示复核（Human-in-the-Loop）、确认、驳回、备注与单条复检，差异项直达投标原文页码，整改状态与责任人在同一页面闭环。
- 企业审核规则可沉淀复用，审核报告可导出为多工作表 Excel。

![投标文件审核：审核清单与投标原文对照](./images/readme/feature-audit.png)

### 素材库

把分散的企业材料整理成可检索、可核验、可持续积累的 AI 投标资产库。

- 分类管理企业资质、企业业绩、文档模板和图片，支持上传、预览、下载、排序、移动和编辑。
- 自动打标、图片智能描述与 OCR 解析结果可查看、确认或重试。
- **混合向量索引构建**：素材入库与更新时自动同步至 `agent-postgres`（`pgvector` 向量 + 关键词混合索引），支持一键全量重建，直接服务于标前 Go/No-Go 资质过期排查、写标素材引用与审标事实核验。

![素材库：企业资质与解析结果](./images/readme/feature-material.png)

### 系统管理与协作

- 按业务模块独立配置 OpenAI 兼容模型的 Base URL、API Key、模型 ID 与响应类型（含 Chat 与 Embedding 模型），支持一键连通性测试。
- 平台级候选模型供无用户上下文的后台任务使用，支持排序与失败自动降级。
- 支持公司、用户、系统角色、招标情报源、采集批次和订阅匹配任务管理，以及飞书扫码登录、情报提醒和带截图的问题反馈。
- 开放接口使用独立令牌鉴权（未配置时默认关闭）；可选开启 Langfuse 追踪 LangGraph 全链路节点耗时与 Prompt 调用。

![模型配置：按业务模块独立配置 LLM](./images/readme/feature-system.png)

---

## 快速开始

### 环境准备

| 依赖 | 要求 | 用途 |
|---|---|---|
| Go | `>= 1.23` | 本地源码运行或构建后端 |
| Node.js | `>= 22`（含 npm） | 本地源码运行或构建前端 |
| Docker Desktop | 支持 `docker compose` | 一键运行全部基础服务与前后端容器 |

> 建议预留至少 8 GB 内存（启用 Langfuse 可观测时建议 12 GB+）和 12 GB 磁盘空间。

### 1. 克隆仓库

```bash
git clone https://github.com/panviviplus/bid-engine.git
cd bid-engine
```

### 2. 启动 8 个基础服务（含 MySQL）

在项目根目录执行：

```bash
docker compose -f docker-compose.yml -f docker-compose-mysql.yml up -d --build
```

MySQL 首次启动会自动创建 `smart-bid` 数据库并导入完整表结构（104 张表，默认账号密码 `root` / `root`），开箱即用；如需自定义密码，修改 `bid-engine-backend/conf/conf.yml` 中的 `mysql.dsn` 即可。

> 若本机已安装并运行 MySQL（`127.0.0.1:3306`），只需省略 `-f docker-compose-mysql.yml`，直接执行 `docker compose -f docker-compose.yml up -d --build` 启动其余 7 个基础服务，再手动导入 [`docs/sql/smart-bid.sql`](./docs/sql/smart-bid.sql)。

| 服务 | 端口 | 作用 |
|---|---|---|
| MySQL | 3306 | 主业务数据库（首次启动自动建表） |
| Redis | 6379 | 任务队列、任务租约与进度事件 |
| MinIO | 9000 / 9001 | 上传文件与对象存储 |
| Docling | 5002 | PDF、DOC、DOCX 结构化解析 |
| Doc-Converter | 5010 | 老旧 DOC / DOCX 转 PDF |
| Tender Collector | 5011 | 招标公告多源采集 |
| Agent Postgres | 5432 | PostgreSQL 16 + `pgvector`，承载 LangGraph 状态、记忆与向量索引 |
| Bid Agent | 5012 | LangGraph AI 编排与混合检索服务（评标/问标、写标、审标） |

> - 首次迁移到新机器时，如遇 Redis、MinIO 或 Agent Postgres 数据目录报错，请将 `docker-compose.yml` 中对应的 `volumes` 宿主机路径改为本机可写目录。
> - 如需启用可选的 **Langfuse 全链路可观测**（端口 `3001`，默认不随 `up -d` 启动），按需执行 `docker compose --profile observability up -d langfuse`，在 `http://localhost:3001` 创建项目密钥后配置 `LANGFUSE_ENABLED=true`、`LANGFUSE_PUBLIC_KEY`、`LANGFUSE_SECRET_KEY` 并重启 `bid-agent`。

### 3. 启动前后端（推荐容器部署）

使用现成的 [`docker-start.sh`](./docker-start.sh) 一键构建并容器部署 Web 前后端：

```bash
bash docker-start.sh local
```

启动完成后访问 `http://localhost:8080/signin`（容器模式前端 `8080`、后端 `8081`）。

> 提示：也支持用 [`start.sh`](./start.sh) 在宿主机直接本地运行前后端（`bash start.sh`，访问 `http://localhost:3000/signin`），日常试用推荐优先使用上方容器部署。两种模式共用同一套基础服务，请勿同时运行。

### 4. 完成首次注册与模型配置

1. 打开注册页创建本地账号与公司（本地不接短信网关，验证码直接显示在页面提示或接口 `debugCode` 字段中）。
2. 登录后进入 **系统管理 > 模型配置**，至少填写一个 OpenAI 兼容模型（Base URL、API Key、模型 ID），点击“测试连接”通过后保存，即可体验完整功能。

### 补充说明

- **停止服务**：基础服务执行 `docker compose -f docker-compose.yml stop`；前后端容器执行 `docker compose -f docker-compose-backend.yaml stop && docker compose -f docker-compose-frontend.yaml stop`；若使用 `start.sh` 本地运行，在对应终端按 `Ctrl+C` 即可。
- **可选飞书集成**：复制 `.env.example` 为 `.env.local`，填入 `FEISHU_APP_ID`、`FEISHU_APP_SECRET`（及按需配置 `FEISHU_PUBLIC_BASE_URL`）后重启前后端即可启用扫码登录与情报推送。
- **常见问题速查**：
  - 基础服务异常：执行 `docker compose ps` 检查状态，分别确认 `http://localhost:5011/healthz`（采集）和 `http://localhost:5012/healthz`（Agent）返回正常。
  - Docker 挂载目录报错：将 `docker-compose.yml` 中 Redis、MinIO、Agent Postgres 的 `volumes` 改为本机可写目录。
  - AI 任务失败：在“模型配置”重新测试连通性，检查 Base URL、模型 ID、响应类型与账户额度。

---

## 技术架构

![标擎技术架构图](./images/ArchitectureDiagram.png)

| 层级 | 技术 |
|---|---|
| 前端 | Next.js 14 App Router、TypeScript、Chakra UI v2.8、TipTap v3 |
| 后端 | Go 1.23+、Gin v1.9、GORM v1.24、gorm.io/gen |
| 数据与队列 | MySQL 8.0+、PostgreSQL 16 (`pgvector`)、Redis 7、MinIO |
| AI 编排与检索 | Python 3.11、FastAPI、LangGraph（Checkpointer / Store）、`pgvector` 混合检索、Langfuse（可选） |
| 文档处理 | Docling、doc-converter |
| 招标情报采集 | Python、FastAPI、Playwright、trafilatura |
| 身份与集成 | JWT Cookie、飞书扫码/IAM 回调、OpenAPI Token |
| 大模型 | OpenAI 兼容 API（Chat / Embedding），用户级与系统级模型配置 |

### 典型数据流

```text
招标公告
  → 评标 / 问标：标前 Go/No-Go 评估、资质业绩混合检索、长期红线记忆、文档溯源问答
  → 招标解析：规范化、章节、字段、条款、风险、蓝图、摘要 + 招标块向量索引
  → 标书生成：大纲确认、LangGraph 父子图编排、素材混合检索、精写/暗标与一致性核验
  → 标书审核：投标页索引、LangGraph 逐条深核、证据定位、人工复核与整改闭环
  → 导出交付与知识沉淀
```

---

## 项目结构

```text
bid-engine/
├── README.md                  # 中文说明（默认）
├── README.en.md               # English documentation
├── bid-engine-frontend/       # Next.js 前端
├── bid-engine-backend/        # Go 后端
├── bid-agent/                 # LangGraph AI 编排与混合检索服务
├── tender-collection/         # 招标公告采集服务
├── docs/sql/                  # 数据库表结构与迁移 SQL
├── images/                    # README 截图与架构图
├── docker-start.sh            # 前后端容器一键构建与部署（推荐）
├── start.sh                   # 本地前后端一键启动
├── docker-compose.yml         # 基础服务（Redis、MinIO、Docling、转换、采集、agent-postgres、bid-agent 及可选 langfuse）
├── docker-compose-mysql.yml   # 可选 MySQL 8.0 容器（首次启动自动导入建表 SQL）
└── docker-compose-*.yaml      # 前后端容器编排
```

---

## 开发与验证

```bash
# 后端
cd bid-engine-backend
go build ./...

# 前端
cd ../bid-engine-frontend
npm install --legacy-peer-deps
npx tsc --noEmit

# Agent 编排服务（可选，本地需 Python 3.11+）
cd ../bid-agent
pytest
```

- 分支与提交约定见 [CONTRIBUTING.md](./CONTRIBUTING.md)。
- 安全问题请通过 [SECURITY.md](./SECURITY.md) 描述的私密渠道报告。
- 修改前端页面布局、UI 渲染效果或组件交互逻辑时，需要按项目规范进行设计审查并至少完成一次编译检查。
- 修改 GORM 数据模型后，应确认是否需要重新生成 `gorm.io/gen` 查询代码。

---

## 项目状态与已知边界

- 当前定位为本地研发与测试环境；公网生产部署还需要自行配置 HTTPS、反向代理、备份、监控和密钥管理。
- 本仓库只提供表结构，不附带演示账号或业务数据。
- 素材产品库等能力仍在持续完善，界面中标记为“规划中”或“开发中”的功能不代表已交付。
- AI 生成的招标解析、合规审核、风险评估和标书内容仅供参考，提交前必须由专业人员核验。
- 招标情报来自公开网站，实际投标前应以招标公告和招标文件的官方原文为准。

---

## 许可与使用范围

本项目采用 **PolyForm Noncommercial License 1.0.0**，属于源码公开（source-available），不是 OSI 定义的开源许可。

| 场景 | 是否允许 |
|---|---|
| 个人学习、研究、实验、私有部署、非商业二次开发 | 允许 |
| 慈善、教育、公共研究、公共安全或健康、环保、政府机构的非商业使用 | 允许 |
| 在 `main` 基础上 Fork、修改并提交 PR | 允许 |
| 对外提供收费服务、集成进商业产品、企业内部经营性使用 | 禁止；需取得另行书面授权 |

完整条款见 [LICENSE](./LICENSE)，名称与 Logo 授权见 [NOTICE](./NOTICE)。

**免责声明**：本软件按“现状”提供，不附带任何明示或默示担保。AI 结果不构成法律、合规或专业建议。
