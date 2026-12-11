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

![Tender analysis demo: jump directly from extracted fields to PDF source evidence](./images/readme/demo-analysis-evidence.gif)

BidEngine connects the fragmented work of tender discovery, pre-bid Go/No-Go evaluation and Q&A, document analysis, agent-driven bid drafting, compliance review, and enterprise knowledge reuse into one traceable workflow.

It is a self-hostable professional workbench with per-module configurable models, not a chat box that only generates isolated blocks of text.

> This repository is source-available. Its license restricts commercial use and is not an OSI-approved open-source license. See [License and Usage](#license-and-usage).

The Chinese [README](./README.md) is the canonical version. This English document follows the same structure and is maintained in parallel. Product screenshots currently show the Chinese interface.

---

## Why BidEngine

- **Connected workflow**: Intelligence, evaluation, analysis, drafting, review, and materials share context continuously without repeated uploads or manual copying.
- **Agent orchestration**: LangGraph and `pgvector` hybrid retrieval power bid evaluation, chapter drafting, and deep compliance review with multi-step evidence gathering, human-in-the-loop approval, and checkpoint recovery.
- **Verifiable output**: Fields, clauses, risks, Q&A citations, and review findings retain page-level source evidence linked straight to the original PDF.
- **Reusable knowledge**: Qualifications, project experience, templates, and images are automatically indexed for hybrid search alongside persistent no-bid redline memory and review rules.
- **Deployment and model control**: The full stack runs locally via Docker, with OpenAI-compatible Chat and Embedding endpoints configurable per module.

---

## Feature Overview

| Module | Problem | Key Capabilities & Outcome |
|---|---|---|
| BidEngine Cockpit | Progress and risks are scattered across parallel projects | Live queue status, risk alerts, lifecycle shortcuts, and bid funnel |
| Tender Intelligence | Opportunities are scattered across many sources | Multi-source collection, semantic subscriptions, alerts, and embedded pre-bid evaluation |
| Bid Evaluation & Q&A | Pre-bid feasibility is hard to judge and Q&A lacks citations | Go/No-Go assessment, material gap checks, redline memory, and cited Q&A |
| Tender Analysis | Long documents are difficult to inspect thoroughly | Structured extraction, block-level vector indexing, PDF evidence sync, and built-in Q&A assistant |
| Bid Generation | Writing from scratch is slow and cross-chapter consistency is hard | LangGraph chapter graphs, guided drafting, blind-bid mode, quality verification, and export |
| Bid Review | Manual requirement-by-requirement checks miss issues | LangGraph deep-check agents, bid-page hybrid search, human-in-the-loop rechecks, and remediation |
| Material Library | Enterprise evidence is fragmented and hard for AI to retrieve | Qualifications, experience, templates, images, OCR tagging, and `pgvector` hybrid indexing |
| Operations & Collaboration | Models, roles, sources, and AI tracing need governance | Per-module LLM config, failover, Feishu integration, and optional Langfuse tracing |

> Screenshots are for product illustration. Sensitive business content has been redacted or comes from public procurement notices.

### BidEngine Cockpit

Monitor active bidding work from a single command center without jumping across modules.

- Displays running queues, pending/risk items, monthly progress, and unread tender alerts at a glance, with day/7-day/month/year filters.
- Provides six lifecycle cards showing live counts and one-click entry to each workspace.
- Lists recent work across modules with failed and action-required tasks pinned to the top, paired with activity trend charts and an end-to-end bid conversion funnel.

![BidEngine Cockpit: live task status, workflow overview, and bid funnel](./images/readme/hero-workbench.png)

### Tender Intelligence

Replace manual browsing with continuous opportunity discovery and inline pre-bid screening.

- Collect public tender notices from multiple sources and filter by keyword, region, industry, budget, and publication date.
- Describe subscription criteria in natural language and receive in-app alerts, with optional Feishu push delivery.
- Run Go/No-Go pre-bid evaluation directly inside the notice detail page before handing the project off to Tender Analysis.
- Manage collection sources, inspect runs, retry failures, and trigger manual collection.

![Tender Intelligence: notice filtering and subscriptions](./images/readme/feature-intel.png)

### Bid Evaluation & Q&A

Before investing effort in drafting, run pre-bid Go/No-Go assessments, enterprise readiness audits, and cited Q&A powered by LangGraph and `pgvector` hybrid retrieval.

- Works across three scopes—the global evaluation workbench, embedded inside tender notices, and as a drawer inside tender analysis—with unified multi-turn session history.
- **Pre-bid Go/No-Go evaluation**: Cross-checks eligibility thresholds, contract values, budget, and risks against your material library to flag expired certificates and experience gaps in a structured comparison table.
- **Long-term redline memory**: Persists cross-project no-bid redlines and review preferences in LangGraph Store and automatically warns during future evaluations.
- **Human-in-the-loop actions**: Pauses for explicit confirmation before executing write actions such as adding watch items, starting tender analysis, or creating a bid project from an outline.

![Bid Evaluation & Q&A: pre-bid feasibility assessment and material inventory](./images/readme/feature-bid-ask.png)

### Tender Document Analysis

Upload a PDF, DOC, or DOCX to produce verifiable structured data and automatically build block-level hybrid indexes for deep follow-up Q&A.

- Pipeline covers normalization, chapter detection, field extraction, clause extraction, risk assessment, bid outline generation, and summarization, preserving source page numbers, coordinates, and multiple evidence links.
- Supports multi-value fields, cross-page tables, warning resolution, custom focus areas, pause, stage retries, and direct bid project creation from an approved outline.
- **Built-in document Q&A assistant**: Open the side drawer inside any analysis project to sync `idx_tender_blocks` and run multi-step agent searches over scoring tables, payment milestones, and disqualification clauses, with clickable page citations linked to the PDF viewer.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/feature-analysis.png" alt="Tender analysis: structured fields linked to PDF source evidence" /><br /><sub>Structured fields linked to PDF source evidence</sub></td>
    <td width="50%"><img src="./images/readme/feature-analysis-qa.png" alt="Tender analysis: side drawer Q&A and multi-step evidence assistant" /><br /><sub>Built-in Q&A assistant with multi-step retrieval</sub></td>
  </tr>
</table>

### Bid Document Generation

Powered by LangGraph parent and chapter subgraphs, bid drafting evolves from raw text generation into an evidence-backed writing workflow.

- Create a blank bid, generate from a tender document, or start from a template; edit, reorder, review outline nodes, or sync headings back from the document.
- **Flexible agent drafting**: Generate full documents, draft or rewrite individual chapters, choose among Concise (3k+), Standard (5k+), and Detailed (8k+) length tiers, and toggle **guided confirmation** or **blind-bid mode** on demand.
- **Transparent evidence & quality checks**: Automatically retrieves tender clauses and enterprise materials during drafting, displays live AI reasoning and evidence steps, and checks blind-bid compliance, factual grounding, scoring coverage, and cross-chapter consistency.
- Includes TipTap rich-text editing, selection AI rewrite, one-click review project creation, and DOCX/PDF export with page-number pagination pass.

<table>
  <tr>
    <td width="50%"><img src="./images/readme/feature-file-gen.png" alt="Bid generation: outline, editor, and chapter materials" /><br /><sub>Outline editing, rich-text editor, and chapter materials</sub></td>
    <td width="50%"><img src="./images/readme/feature-file-gen-res.png" alt="Bid generation: AI evidence verification and drafting controls" /><br /><sub>AI evidence verification, length tiers, and blind-bid controls</sub></td>
  </tr>
</table>

### Bid Document Review

Bring requirements, responses, enterprise materials, and remediation into one workflow powered by LangGraph batch and per-item deep-check agents.

- Upload tender and bid files, attach an existing analysis project, or launch directly from a generated bid; automatically builds page-level hybrid indexes (`idx_bid_pages`) for bid documents.
- Generates structured checklists across compliance, completeness, and competitiveness, cross-checking bid pages, citations, and enterprise material facts.
- Supports human-in-the-loop hints and rechecks, confirmation, rejection, source-page jumping, owner assignment, reusable enterprise review rules, and multi-sheet Excel export.

![Bid review: checklist compared with the bid document](./images/readme/feature-audit.png)

### Material Library

Turn scattered enterprise records into a searchable, AI-ready bidding asset library.

- Organize qualifications, project experience, templates, and images with upload, preview, download, reorder, move, and edit actions.
- Review, confirm, or retry automatic tags, image descriptions, and OCR results.
- **Hybrid vector indexing**: Automatically syncs materials into `agent-postgres` (`pgvector` semantic + keyword hybrid search) with one-click rebuild, powering pre-bid eligibility checks, bid drafting citations, and compliance cross-verification.

![Material library: qualifications and parsed content](./images/readme/feature-material.png)

### System Management and Collaboration

- Configure OpenAI-compatible Chat and Embedding providers per business module (Base URL, API key, model ID, response type) with connectivity testing.
- Maintain platform-level fallback models with ordering and automatic failover for background tasks.
- Manage companies, users, roles, tender sources, collection runs, subscription matching, Feishu sign-in/alerts, and screenshot-based feedback.
- Protect OpenAPI endpoints with an independent token (disabled by default); optionally connect Langfuse to trace LangGraph node execution and prompts.

![Model configuration: per-module LLM settings](./images/readme/feature-system.png)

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
2. Open **System Management > Model Configuration**, enter an OpenAI-compatible provider (Base URL, API key, model ID), click **Test Connection**, and save.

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
- Some capabilities, including the material product library, are still under development. Features marked as planned or in progress in the UI are not finished product commitments.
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
