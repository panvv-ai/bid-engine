<p align="center">
  <img src="./bid-engine-frontend/public/bid-engine-mark.png" width="88" alt="BidEngine logo">
</p>

<h1 align="center">BidEngine</h1>

<p align="center">An AI workbench for the complete tender and bid lifecycle</p>

<p align="center"><strong>Discover · Evaluate · Understand · Draft · Review · Reuse</strong></p>

<p align="center">
  <a href="./README.md">简体中文</a> ·
  <a href="./README.en.md"><strong>English</strong></a>
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> ·
  <a href="#feature-overview">Feature Overview</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="./CONTRIBUTING.md">Contributing</a> ·
  <a href="./SECURITY.md">Security</a>
</p>

<p align="center">
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-%E2%89%A51.23-blue?logo=go" alt="Go 1.23+"></a>
  <a href="https://nextjs.org/"><img src="https://img.shields.io/badge/Next.js-14.2-black?logo=next.js" alt="Next.js 14.2"></a>
  <a href="https://chakra-ui.com/"><img src="https://img.shields.io/badge/Chakra%20UI-v2.8-teal?logo=chakraui" alt="Chakra UI v2.8"></a>
  <a href="https://langchain-ai.github.io/langgraph/"><img src="https://img.shields.io/badge/LangGraph-AI%20Agent-1C3C3C?logo=langchain" alt="LangGraph"></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-PolyForm%20Noncommercial%201.0.0-blue" alt="PolyForm Noncommercial 1.0.0"></a>
</p>

![BidEngine product tour: Tender Intelligence, Bid Evaluation & Q&A, Tender Analysis, Bid Generation, Bid Review, Material Library, and System Settings](./images/readme/demo-bidengine-overview.gif)

BidEngine connects the fragmented work of tender discovery, pre-bid Go/No-Go evaluation and Q&A, document analysis, agent-driven bid drafting, compliance review, and enterprise knowledge reuse into one traceable workflow.

It is a self-hostable professional workbench with per-module configurable models, not a chat box that only generates isolated blocks of text.

> This repository is source-available. Its license restricts commercial use and is not an OSI-approved open-source license. See [License and Usage](#license-and-usage).

The Chinese [README](./README.md) is the canonical version. This English document follows the same structure and is maintained in parallel. Product screenshots currently show the Chinese interface.

---

## Why BidEngine

- **Connected workflow**: Intelligence, evaluation, analysis, drafting, review, and materials share context continuously without repeated uploads or manual copying.
- **Agent orchestration**: LangGraph and `pgvector` hybrid retrieval power bid evaluation, chapter drafting, and deep compliance review with multi-step evidence gathering, human-in-the-loop approval, and checkpoint recovery.
- **Verifiable output**: Fields, clauses, risks, Q&A citations, and review findings retain page-level source evidence linked straight to the original PDF.
- **Reusable knowledge**: Qualifications, project experience, key personnel, products & IP, and bid templates are automatically indexed for hybrid search alongside persistent no-bid redline memory and review rules.
- **Deployment and model control**: The full stack runs locally via Docker, with OpenAI-compatible Chat and Embedding endpoints configurable per module.

---

## Feature Overview

| Module | Problem | Key Capabilities & Outcome |
|---|---|---|
| BidEngine Cockpit | Progress and risks are scattered across parallel projects | Live queue status, risk alerts, six lifecycle shortcuts, and bid funnel |
| Tender Intelligence | Opportunities are scattered across many sources | Multi-source collection, multi-facet filters, semantic alerts, and embedded pre-bid copilot |
| Bid Evaluation & Q&A | Pre-bid feasibility is hard to judge and Q&A lacks citations | Go/No-Go assessment, material gap checks, redline memory, and cited Q&A |
| Tender Analysis | Long documents are difficult to inspect thoroughly | Structured extraction, PDF evidence sync, blueprint planning, and built-in Q&A assistant |
| Bid Generation | Writing from scratch is slow and cross-chapter consistency is hard | Chat outline assistant, LangGraph chapter graphs, four length tiers, blind-bid mode, and pre-export material checks |
| Bid Review | Manual requirement-by-requirement checks miss issues | Five-dimension deep review, full-book consistency & arithmetic checks, dual-pane PDF view, and remediation |
| Material Library | Enterprise evidence is fragmented and hard for AI to retrieve | Unified asset center (qualifications, experience, personnel, products/IP, templates), expiry filters, OCR auto-fill, and `pgvector` hybrid indexing |
| System Settings | Models, roles, sources, and collaboration need governance | Separate Chat & Embedding LLM config, automatic failover, source governance, Feishu binding, and optional Langfuse tracing |

> Screenshots are for product illustration. Sensitive business content has been redacted or comes from public procurement notices.

### BidEngine Cockpit

Monitor active bidding work from a single command center without jumping across modules.

- Displays running queues, pending/risk items, period progress, and unread tender alerts at a glance, with day/7-day/month/year filters.
- Provides six lifecycle cards showing live counts and one-click entry to each workspace.
- Lists recent work across modules with incomplete, running, and failed tasks pinned to the top, paired with activity trend charts and an end-to-end bid conversion funnel.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/cockpit-1.png" alt="BidEngine Cockpit: live queue status, lifecycle shortcuts, and recent work" /><br /><sub>Live queue status, six lifecycle modules, and recent work</sub></td>
    <td width="50%"><img src="./images/readme/cockpit-2.png" alt="BidEngine Cockpit: activity trend chart and bid conversion funnel" /><br /><sub>Recent activity trend chart and end-to-end bid funnel</sub></td>
  </tr>
</table>

### Tender Intelligence

Replace manual browsing with continuous opportunity discovery and inline pre-bid screening.

- Collect public tender notices from multiple sources and filter by keyword, region, notice type, source site, collection time, publication date, budget range, multi-select industries, and favorites.
- Define subscription criteria to continuously match incoming notices and receive in-app unread alerts, with optional Feishu push delivery.
- Use the embedded **Pre-bid Evaluation & Q&A Copilot** inside the notice detail page to run one-click Go/No-Go screening, check qualification expiry and contract thresholds, and hand off to Tender Analysis.
- Manage collection sources, inspect runs, retry failures, and trigger manual collection.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/intelligence-station-1.png" alt="Tender Intelligence: multi-source public tender notice feed" /><br /><sub>Intelligence hall: multi-source notice cards with industry and budget tags</sub></td>
    <td width="50%"><img src="./images/readme/intelligence-station-2.png" alt="Tender Intelligence: multi-dimensional filter panel" /><br /><sub>Multi-facet filtering by region, notice type, budget range, and industries</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="./images/readme/intelligence-station-3.png" alt="Tender Intelligence: subscriptions and hit alerts" /><br /><sub>Subscriptions and alerts: custom criteria and hit tracking</sub></td>
    <td width="50%"><img src="./images/readme/bid-intelligence-detail-1.png" alt="Tender Intelligence: notice detail with embedded pre-bid Go/No-Go copilot" /><br /><sub>Notice detail: embedded pre-bid copilot for one-click Go/No-Go screening</sub></td>
  </tr>
</table>

### Bid Evaluation & Q&A

Before investing effort in drafting, run pre-bid Go/No-Go assessments, enterprise readiness audits, and cited Q&A powered by LangGraph and `pgvector` hybrid retrieval.

- Works across three scopes—the global evaluation workbench, embedded inside tender notices, and as a drawer inside tender analysis—with unified multi-turn session history.
- **Pre-bid Go/No-Go evaluation**: Cross-checks eligibility thresholds, contract values, budget, and risks against your material library to flag expired certificates and experience gaps in a structured comparison table.
- **Long-term redline memory**: Persists cross-project no-bid redlines and review preferences (such as financing caps or minimum budgets) in LangGraph Store and automatically warns during future evaluations.
- **Human-in-the-loop actions**: Pauses for explicit confirmation before executing write actions such as adding watch items, starting tender analysis, or creating a bid project from an outline.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/bid-ask-1.png" alt="Bid Evaluation & Q&A: pre-bid Go/No-Go report and session management" /><br /><sub>Global workbench: multi-scope sessions and structured Go/No-Go report</sub></td>
    <td width="50%"><img src="./images/readme/bid-intelligence-detail-2.png" alt="Bid Evaluation & Q&A: persistent no-bid redline and preference memory" /><br /><sub>Long-term no-bid redlines and preference memory for automatic warnings</sub></td>
  </tr>
</table>

### Tender Analysis

Upload a PDF, DOC, or DOCX to produce verifiable structured data and automatically build block-level hybrid indexes for deep follow-up Q&A.

- Pipeline covers normalization, chapter detection, field extraction, clause extraction, risk assessment, bid blueprint planning, and summarization, preserving source page numbers, coordinates, and multiple evidence links with whole-table binding and drag-to-bind selection.
- Supports multi-value fields, cross-page tables, warning resolution, custom focus areas, pause, and stage retries, with workspace cards summarizing page coverage, fields, clauses, evidence, tables, and alerts.
- **Bid blueprint planning & outline assistant**: Uses LangGraph multi-step planning to check scoring-criteria coverage, mandatory items, original-format template attachment, and material readiness (ready vs. missing), with conversational outline refinement and one-click handoff to Bid Generation.
- **Built-in document Q&A assistant**: Open the side drawer inside any analysis project to sync `idx_tender_blocks` and run multi-step agent searches over scoring tables, payment milestones, and disqualification clauses, with clickable page citations linked to the PDF viewer.

![Tender Analysis: structured fields, AI interpretation, and linked PDF source evidence](./images/readme/bid-analysis-3.png)

<table>
  <tr>
    <td width="50%"><img src="./images/readme/bid-analysis-1.png" alt="Tender Analysis workbench: full-page coverage and extraction metrics" /><br /><sub>Workbench: full-page coverage and field/clause/table metrics</sub></td>
    <td width="50%"><img src="./images/readme/bid-analysis-2.png" alt="Tender Analysis overview: AI summary and key facts" /><br /><sub>Analysis overview: AI tender summary and extracted key points</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="./images/readme/bid-analysis-4.png" alt="Tender Analysis: bid blueprint planning and conversational outline assistant" /><br /><sub>Bid blueprint: scoring coverage, material pre-check, and outline assistant</sub></td>
    <td width="50%"><img src="./images/readme/bid-analysis-5.png" alt="Tender Analysis: side drawer Q&A and multi-step evidence retrieval" /><br /><sub>Built-in Q&A drawer: multi-step search over scoring tables and redline clauses</sub></td>
  </tr>
</table>

### Bid Generation

Powered by LangGraph parent and chapter subgraphs, bid drafting evolves from raw text generation into an evidence-backed writing workflow.

- Create a blank bid, generate from Tender Analysis, or start from a template; includes a **conversational outline assistant** to plan and iterate commercial bid outlines from scratch via multi-turn chat, with industry quick-starts and heading sync.
- **Flexible agent drafting**: Generate full documents, draft or rewrite individual chapters, choose among four length tiers—**Quick Draft (5k+)**, **Concise (8k+)**, **Standard (20k+)**, and **Detailed (40k+)**—and toggle **guided confirmation** or **blind-bid mode** on demand.
- **Transparent evidence & quality checks**: Automatically retrieves tender clauses and enterprise materials during drafting, displays live AI reasoning and evidence steps, and verifies blind-bid compliance, factual grounding, scoring coverage, and cross-chapter consistency.
- **Pre-export readiness check & export**: Includes TipTap rich-text editing, selection AI rewrite, one-click Bid Review creation, and paginated DOCX/PDF export, with pre-export missing-material placeholder detection to locate gaps or keep visible placeholders in exported files.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/bid-gen-1.png" alt="Bid Generation workbench: project cards and chapter progress" /><br /><sub>Workbench: multi-source bid projects and chapter progress tracking</sub></td>
    <td width="50%"><img src="./images/readme/bid-gen-2.png" alt="Bid Generation: outline blueprint confirmation with conversational outline assistant" /><br /><sub>Outline confirmation: plan commercial bid structure from scratch via chat</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="./images/readme/bid-gen-3.png" alt="Bid Generation: AI reasoning trace, length tiers, and drafting control panel" /><br /><sub>Bid editor: AI evidence trace, four length tiers, and drafting controls</sub></td>
    <td width="50%"><img src="./images/readme/bid-gen-4.png" alt="Bid Generation: pre-export missing-material placeholder guard" /><br /><sub>Pre-export check: detect missing material placeholders before export</sub></td>
  </tr>
</table>

### Bid Review

Bring requirements, responses, enterprise materials, and remediation into one workflow powered by LangGraph batch and per-item deep-check agents.

- Upload tender and bid files, attach an existing analysis project, or launch directly from Bid Generation; automatically builds page-level hybrid indexes (`idx_bid_pages`) and displays 8-stage execution progress and timings.
- **Five-dimension deep review & full-book consistency**: Evaluates **Compliance, Consistency, Completeness, Competitiveness, and Formatting**, supports a **blind-bid review** toggle, and builds a full-book fact ledger to catch cross-page contradictions, stray text from other projects, and arithmetic discrepancies.
- **Dual-pane source sync & human-in-the-loop remediation**: Synchronizes tender and bid PDF viewers side by side, categorizes disqualification blockers, point deductions, and remediation items, and supports human hints, confirmation, rejection, notes, and single-item rechecks.
- Maintain a reusable enterprise review rule library and export findings as multi-sheet Excel reports.

![Bid Review: five-dimension checklist, stage progress board, and dual-pane tender/bid PDF comparison](./images/readme/bid-review-2.png)

<table>
  <tr>
    <td width="50%"><img src="./images/readme/bid-review-1.png" alt="Bid Review workbench: risk breakdown, sealing advice, and rule library" /><br /><sub>Workbench: risk severity summary, sealing recommendation, and rule library</sub></td>
    <td width="50%"><img src="./images/readme/bid-review-3.png" alt="Bid Review detail: full-book consistency ledger and human-in-the-loop sign-off" /><br /><sub>Check item detail: full-book fact consistency verification and manual review</sub></td>
  </tr>
</table>

### Material Library

Turn scattered enterprise records into a unified, AI-ready bidding asset center.

- Manage five structured asset categories—**Enterprise Qualifications, Project Experience, Key Personnel, Products & IP, and Bid Templates**—with validity filters (valid, expiring within 30 days, expired) alongside upload, preview, download, and editing.
- Upload certificates, software copyrights, patents, test reports, or scanned proofs for automatic tagging, image captioning, and OCR extraction that auto-fills structured attributes (brand, model/version, registration number, issuer, expiry date, and search tags).
- **Hybrid vector indexing**: Automatically syncs materials into `agent-postgres` (`pgvector` semantic + keyword hybrid search), displays live vector index readiness with one-click rebuild, and powers pre-bid checks, blueprint pre-checks, drafting citations, and compliance cross-verification.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/material-repo-1.png" alt="Material Library: enterprise qualifications, validity filters, and vector index status" /><br /><sub>Unified asset center: qualifications, expiry filters, and vector index readiness</sub></td>
    <td width="50%"><img src="./images/readme/material-repo-2.png" alt="Material Library: add product and IP with automatic OCR attribute extraction" /><br /><sub>Add Products & IP: upload proof files for automatic OCR structured auto-fill</sub></td>
  </tr>
</table>

### System Settings

- **Personal and system-level LLM governance**: Separate personal **Model Configuration** from platform-level **System Model Configuration**, configuring OpenAI-compatible **Chat** and **Embedding** models independently with connectivity testing, priority ordering, and automatic failover for background jobs.
- **Organization and source administration**: Manage companies, users, system roles, tender collection sources, runs, and subscription matching tasks.
- **Profile and Feishu collaboration**: Edit user profiles, generate one-click binding codes to link Feishu accounts for QR sign-in and tender alerts, and submit screenshot-backed issue feedback.
- Protect OpenAPI endpoints with an independent token (disabled by default); optionally connect Langfuse to trace LangGraph node execution and prompts.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/system-config-1.png" alt="System Settings: Chat and Embedding model configuration with automatic failover" /><br /><sub>System model configuration: separate Chat & Embedding models with failover</sub></td>
    <td width="50%"><img src="./images/readme/user-info-edit.png" alt="System Settings: user profile editing and Feishu account binding" /><br /><sub>Profile & Feishu integration: edit user profile and bind Feishu with one-click code</sub></td>
  </tr>
</table>

---

## Quick Start

### Prerequisites

| Dependency | Requirement | Purpose |
|---|---|---|
| Go | `>= 1.23` | Run or build the backend locally |
| Node.js | `>= 22` (with npm) | Run or build the frontend locally |
| Docker Desktop | With `docker compose` | Run all supporting services and app containers |

> Recommended resources: at least 8 GB memory (12 GB+ when enabling Langfuse) and 12 GB free disk space.

### 1. Clone the Repository

```bash
git clone https://github.com/panviviplus/bid-engine.git
cd bid-engine
```

### 2. Start All 8 Supporting Services (Including MySQL)

From the repository root:

```bash
docker compose -f docker-compose.yml -f docker-compose-mysql.yml up -d --build
```

MySQL automatically creates the `smart-bid` database and imports the full 104-table schema on first startup (default credentials `root` / `root`). To use a custom password, update `mysql.dsn` in `bid-engine-backend/conf/conf.yml`.

> If you already run a local MySQL instance on `127.0.0.1:3306`, omit `-f docker-compose-mysql.yml` and run `docker compose -f docker-compose.yml up -d --build` to start the remaining 7 services, then import [`docs/sql/smart-bid.sql`](./docs/sql/smart-bid.sql) into your local MySQL.

| Service | Port | Purpose |
|---|---|---|
| MySQL | 3306 | Primary application database (auto-initialized on first boot) |
| Redis | 6379 | Task queues, leases, and progress events |
| MinIO | 9000 / 9001 | Uploaded files and object storage |
| Docling | 5002 | Structured PDF, DOC, and DOCX parsing |
| Doc-Converter | 5010 | Legacy DOC / DOCX to PDF conversion |
| Tender Collector | 5011 | Multi-source tender notice collection |
| Agent Postgres | 5432 | PostgreSQL 16 + `pgvector` for LangGraph state, memory, and vector indexes |
| Bid Agent | 5012 | LangGraph AI orchestration and hybrid retrieval (evaluation, drafting, review) |

> - On a new machine, if Docker reports volume path errors for Redis, MinIO, or Agent Postgres, update their host `volumes` paths in `docker-compose.yml` to writable local directories.
> - To enable optional **Langfuse observability** (port `3001`, not started by default), run `docker compose --profile observability up -d langfuse`, create project keys at `http://localhost:3001`, set `LANGFUSE_ENABLED=true`, `LANGFUSE_PUBLIC_KEY`, `LANGFUSE_SECRET_KEY`, and restart `bid-agent`.

### 3. Start the Frontend and Backend (Container Mode Recommended)

Build and launch both web containers in one command using [`docker-start.sh`](./docker-start.sh):

```bash
bash docker-start.sh local
```

Open `http://localhost:8080/signin` (frontend `8080`, backend `8081`).

> Tip: For local host development, you can also run `bash start.sh` ([`start.sh`](./start.sh), available at `http://localhost:3000/signin`), though container deployment is recommended for quick trials. Do not run both stacks at the same time.

### 4. Sign Up and Configure an LLM

1. Register your first account and company on the sign-up page (no SMS gateway is needed locally; the verification code is shown in the page toast or API `debugCode`).
2. Open **System Settings > Model Configuration**, enter an OpenAI-compatible provider (Base URL, API key, model ID), click **Test Connection**, and save.

### Additional Notes

- **Stop services**: Run `docker compose -f docker-compose.yml stop` for supporting services, and `docker compose -f docker-compose-backend.yaml stop && docker compose -f docker-compose-frontend.yaml stop` for the app containers (or `Ctrl+C` if using `start.sh`).
- **Optional Feishu integration**: Copy `.env.example` to `.env.local`, fill in `FEISHU_APP_ID` and `FEISHU_APP_SECRET` (plus `FEISHU_PUBLIC_BASE_URL` if needed), and restart the web services.
- **Quick troubleshooting**:
  - Supporting service issues: Run `docker compose ps` and verify `http://localhost:5011/healthz` (collector) and `http://localhost:5012/healthz` (agent).
  - Docker volume errors: Point Redis, MinIO, and Agent Postgres `volumes` in `docker-compose.yml` to writable local paths.
  - AI job failures: Re-test connectivity in **Model Configuration** and check Base URL, model ID, response type, and provider quota.

---

## Architecture

![BidEngine architecture](./images/ArchitectureDiagram.png)

| Layer | Technology |
|---|---|
| Frontend | Next.js 14 App Router, TypeScript, Chakra UI v2.8, TipTap v3 |
| Backend | Go 1.23+, Gin v1.9, GORM v1.24, gorm.io/gen |
| Data and queues | MySQL 8.0+, PostgreSQL 16 (`pgvector`), Redis 7, MinIO |
| AI orchestration and retrieval | Python 3.11, FastAPI, LangGraph (Checkpointer / Store), `pgvector` hybrid search, Langfuse (optional) |
| Document processing | Docling, doc-converter |
| Tender collection | Python, FastAPI, Playwright, trafilatura |
| Identity and integrations | JWT cookie, Feishu QR/IAM callback, OpenAPI token |
| LLM integration | OpenAI-compatible APIs (Chat / Embedding) with user-level and system-level configuration |

### End-to-End Data Flow

```text
Tender notice
  → Bid evaluation & Q&A: pre-bid Go/No-Go assessment, hybrid material search, redline memory, cited Q&A
  → Tender analysis: normalization, chapters, fields, clauses, risks, outline, summary + tender block vector index
  → Bid generation: outline review, LangGraph parent/chapter graphs, material search, blind-bid & consistency checks
  → Bid review: bid-page index, LangGraph deep-check agents, evidence tracing, human-in-the-loop remediation
  → Export and reusable knowledge
```

---

## Project Structure

```text
bid-engine/
├── README.md                  # Chinese README (default)
├── README.en.md               # English documentation
├── bid-engine-frontend/       # Next.js frontend
├── bid-engine-backend/        # Go backend
├── bid-agent/                 # LangGraph AI orchestration and hybrid retrieval service
├── tender-collection/         # Tender notice collection service
├── docs/sql/                  # Database schema and migrations
├── images/                    # README screenshots and architecture diagrams
├── docker-start.sh            # One-command container build & deploy for web stack (recommended)
├── start.sh                   # Local host full-stack launcher
├── docker-compose.yml         # Supporting services (Redis, MinIO, Docling, converter, collector, agent-postgres, bid-agent, optional langfuse)
├── docker-compose-mysql.yml   # Optional MySQL 8.0 container (auto-imports schema on first boot)
└── docker-compose-*.yaml      # Frontend and backend container manifests
```

---

## Development and Verification

```bash
# Backend
cd bid-engine-backend
go build ./...

# Frontend
cd ../bid-engine-frontend
npm install --legacy-peer-deps
npx tsc --noEmit

# Agent orchestration service (optional, requires Python 3.11+ locally)
cd ../bid-agent
pytest
```

- Contribution and commit conventions: [CONTRIBUTING.md](./CONTRIBUTING.md).
- Security reports: follow the private disclosure process in [SECURITY.md](./SECURITY.md).
- UI layout or interaction changes require the project design review process and at least one successful compile check.
- Regenerate the `gorm.io/gen` query code when GORM models require it.

---

## Project Status and Known Boundaries

- The project currently targets local development and test environments. Internet-facing production deployments require HTTPS, a reverse proxy, backups, monitoring, and secret management.
- The repository ships the schema only. It does not include demo users or business data.
- Some advanced capabilities are still evolving. Features marked as planned or in progress in the UI are not finished product commitments.
- AI-generated analysis, compliance findings, risk assessments, and bid content are advisory. Qualified personnel must verify all output before submission.
- Tender intelligence comes from public websites. Always verify against the official announcement and source tender documents before bidding.

---

## License and Usage

This project uses the **PolyForm Noncommercial License 1.0.0**. The source is available, but this is not an OSI-approved open-source license.

| Use case | Permitted |
|---|---|
| Personal learning, research, experiments, private deployment, and noncommercial derivative work | Yes |
| Noncommercial use by charities, educational institutions, public research organizations, public safety or health organizations, environmental organizations, and government institutions | Yes |
| Forking `main`, modifying the code, and submitting pull requests | Yes |
| Charging for a hosted service, embedding the software in a commercial product, or internal commercial use | No, unless separately licensed in writing |

See [LICENSE](./LICENSE) for the complete terms and [NOTICE](./NOTICE) for name and logo usage.

**Disclaimer**: This software is provided as is, without express or implied warranties. AI output does not constitute legal, compliance, or professional advice.
