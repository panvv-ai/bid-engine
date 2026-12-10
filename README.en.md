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

![BidEngine workspace](./images/readme/hero-workbench.png)

BidEngine connects the fragmented work of tender discovery, pre-bid Go/No-Go evaluation and Q&A, document analysis, bid drafting, compliance review, and enterprise knowledge reuse into one traceable workflow.

It is a self-hostable professional workbench with configurable language models, not a chat interface that only produces isolated blocks of text.

> This repository is source-available. Its license restricts commercial use and is not an OSI-approved open-source license. See [License and Usage](#license-and-usage).

The Chinese [README](./README.md) is the canonical version. This English document follows the same structure and is maintained in parallel. Product screenshots currently show the Chinese interface.

---

## Why BidEngine

- **Connected workflow**: Intelligence, evaluation, analysis, drafting, review, and materials share context instead of requiring repeated uploads and manual copying.
- **Verifiable output**: Fields, clauses, risks, and review findings retain page-level source evidence that can be checked in the original PDF.
- **Reusable knowledge**: Qualifications, project experience, templates, images, tags, and review rules become persistent team assets.
- **Deployment and model control**: Infrastructure can run locally, and OpenAI-compatible LLM endpoints can be configured independently for each business module.

---

## Feature Overview

| Module | Problem | Outcome |
|---|---|---|
| Tender Intelligence | Opportunities are scattered across many sources | Multi-source collection, filtering, and subscriptions |
| Bid Evaluation & Q&A | Pre-bid feasibility is hard to judge and document Q&A lacks citations | Go/No-Go assessment, qualification/experience checks, redline memory, and cited Q&A |
| Tender Analysis | Long documents are difficult to inspect consistently | Structured fields, clauses, risks, scoring, and outlines |
| Bid Generation | Writing from scratch is slow and materials are hard to reuse | Outline review, streaming generation, editing, and export |
| Bid Review | Manual requirement-by-requirement checks miss issues | Checklist review, source tracing, and remediation |
| Material Library | Enterprise evidence is fragmented and difficult to reuse | Centralized qualifications, experience, templates, and images |
| Operations and Collaboration | Models, users, sources, and feedback need governance | Model configuration, roles, collector operations, and administration |

Screenshots are for product illustration. Business content has been redacted or comes from public procurement announcements.

### Tender Intelligence

Replace manual browsing with continuous opportunity discovery based on your areas of interest.

- Collect public tender notices from multiple sources and filter by keyword, region, industry, value, and publication date.
- Describe subscription criteria in natural language and receive in-app alerts, with optional Feishu delivery.
- Start tender analysis directly from a notice and carry the opportunity into the downstream workflow.
- Let administrators manage sources, inspect collection runs, retry failures, and trigger collection manually.

![Tender Intelligence: notice filtering and subscriptions](./images/readme/feature-intel.png)

### Bid Evaluation & Q&A

Before investing effort in drafting, run pre-bid Go/No-Go evaluations, audit enterprise readiness, and ask cited questions powered by LangGraph orchestration and hybrid retrieval.

- Works across three scopes—the global evaluation workbench, embedded inside tender notices, and as a side drawer in tender analysis—with unified multi-turn session history.
- Pre-bid Go/No-Go feasibility evaluation: cross-checks qualification thresholds, contract values, budget, and risks against your material library to flag expired certificates and experience gaps in a structured comparison table.
- Cited document Q&A: combines `pgvector` semantic and keyword hybrid search to answer questions on payment milestones, scoring criteria, and disqualification clauses, with clickable page citations that jump straight to the PDF source.
- Cross-project redline memory: persists long-term no-bid redlines and review preferences in LangGraph Store and automatically warns during future evaluations.
- Human-in-the-loop workspace actions: pauses for explicit user approval before executing write actions such as adding watch items, starting tender analysis, or creating a bid project from an outline.

![Bid Evaluation & Q&A: pre-bid feasibility assessment and material inventory](./images/readme/feature-bid-ask.png)

### Tender Document Analysis

Upload a PDF, DOC, or DOCX file and turn the source document into verifiable, traceable structured data.

- The pipeline covers document normalization, chapter detection, field extraction, clause extraction, risk assessment, bid outline generation, and summarization.
- Fields and clauses retain source page numbers, coordinates, and multiple evidence links for human verification.
- Support multi-value fields, cross-page tables, warning resolution, custom focus areas, pause, and stage-level retries.
- Once the bid outline is confirmed, generate a new bid project directly from it.

![Tender analysis: structured fields linked to source evidence](./images/readme/feature-analysis.png)

![Tender analysis demo: open source evidence from a field](./images/readme/demo-analysis-evidence.gif)

Open the source evidence from any extracted field and verify the conclusion in the original document without searching manually.

### Bid Document Generation

Organize the bid from an approved outline and reuse analysis results and enterprise materials in a single editor.

- Create a blank bid, generate from a tender document, or start from a template.
- Add, edit, reorder, and review outline nodes, or synchronize the outline from document headings.
- Generate an entire bid or a single chapter through SSE streaming; interrupt generation, rewrite a selected passage, and autosave changes.
- Export to DOCX or PDF with a second pagination pass for page-numbered tables of contents and traceability indexes.

![Bid generation: outline, editor, and chapter materials](./images/readme/feature-file-gen.png)

### Bid Document Review

Bring requirements, responses, risks, and remediation into one review workflow before submission.

- Upload tender and bid documents, attach an existing analysis project, or start a review directly from a generated bid.
- Generate structured checklists across compliance, completeness, and competitiveness, with human confirmation, rejection, notes, and rechecks.
- Open the relevant bid source evidence for each finding and close remediation items with an owner and status.
- Save enterprise review rules for reuse and export reports to multi-sheet Excel workbooks.

![Bid review: checklist compared with the bid document](./images/readme/feature-audit.png)

### Material Library

Turn fragmented enterprise evidence into searchable and reusable bid assets.

- Organize qualifications, project experience, document templates, and images.
- Upload, preview, download, reorder, move, and edit materials.
- Review, confirm, or retry automatic tags, image descriptions, and OCR results.
- Use parsed materials during bid generation and as supporting evidence during review.

![Material library: qualifications and parsed content](./images/readme/feature-material.png)

### System Management and Collaboration

- Configure OpenAI-compatible Base URL, API key, model ID, and response type per business module, with connectivity tests.
- Maintain platform-level fallback models for background jobs without a user context, including ordering and automatic failover.
- Manage companies, users, system roles, tender sources, collection runs, and subscription matching jobs.
- Support Feishu sign-in, account binding, tender alerts, and screenshot-based issue feedback.
- Protect OpenAPI endpoints with an independent token; access is disabled when no token is configured.

![Model configuration: per-module LLM settings](./images/readme/feature-system.png)

---

## Quick Start

This section describes a clean local development deployment from a fresh GitHub clone.

Default ports:

- Frontend: `http://localhost:3000`
- Backend: `http://localhost:1022`
- MySQL: `127.0.0.1:3306`, with local credentials `root/root` and database `smart-bid`

### 1. Prerequisites

| Dependency | Requirement | Purpose |
|---|---|---|
| Git | A recent version | Clone the repository |
| Go | `>= 1.23` | Run the backend locally |
| Node.js | `>= 22` recommended, with npm | Run the frontend locally |
| MySQL | `8.0+` | Application database |
| `mysql` client | Must be available in `PATH` | Import the schema and satisfy `start.sh` preflight checks |
| Docker Desktop | With `docker compose` | Redis, MinIO, Docling, conversion, collection, LangGraph agent orchestration, and optional observability |

We recommend at least 8 GB of memory (12 GB+ if enabling Langfuse observability) and 12 GB of free disk space. The first build of `tender-intel-collector`, `doc-converter`, and `bid-agent` downloads dependencies and can take several minutes.

Verify the tools:

```bash
go version
node --version
npm --version
mysql --version
docker --version
docker compose version
```

### 2. Clone the Repository

```bash
git clone https://github.com/panviviplus/bid-engine.git
cd bid-engine
```

### 3. Create and Initialize the Database

The repository contains the schema but no application data or default user. Import
[`docs/sql/smart-bid.sql`](./docs/sql/smart-bid.sql) into a new database.

If a compatible local MySQL instance already exists:

```bash
mysql -h 127.0.0.1 -P 3306 -u root -proot \
  -e "CREATE DATABASE IF NOT EXISTS \`smart-bid\` CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci;"

mysql -h 127.0.0.1 -P 3306 -u root -proot \
  smart-bid < docs/sql/smart-bid.sql
```

If MySQL is not installed, start a local-only instance with Docker:

```bash
docker run -d \
  --name bid-engine-mysql \
  --restart unless-stopped \
  -p 3306:3306 \
  -e MYSQL_ROOT_PASSWORD=root \
  -e MYSQL_DATABASE=smart-bid \
  -e TZ=Asia/Shanghai \
  mysql:8.0 \
  --character-set-server=utf8mb4 \
  --collation-server=utf8mb4_general_ci
```

Wait for MySQL and import the schema:

```bash
until docker exec bid-engine-mysql \
  mysqladmin ping -h 127.0.0.1 -uroot -proot --silent; do
  sleep 2
done

docker exec -i bid-engine-mysql \
  mysql -uroot -proot smart-bid < docs/sql/smart-bid.sql
```

Verify the import:

```bash
mysql -h 127.0.0.1 -P 3306 -u root -proot \
  -N -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='smart-bid';"
```

The complete schema currently creates 104 tables. `bid-agent` uses a dedicated `agent-postgres` instance (PostgreSQL 16 + `pgvector`) for LangGraph Checkpointer state, long-term Store memory, and rebuildable vector indexes, completely decoupled from MySQL and initialized automatically on container startup.

To use a different MySQL endpoint or credentials, create
`bid-engine-backend/conf/conf-local.override.yml` and override the DSN:

```yaml
mysql:
  dsn: user:password@tcp(127.0.0.1:3306)/smart-bid?charset=utf8mb4&parseTime=true&loc=Asia%2FShanghai
```

URL-encode special characters in the password according to MySQL DSN rules. The override file is ignored by Git and must not contain committed credentials.

### 4. Start the Supporting Services

From the repository root:

```bash
docker compose up -d --build
docker compose ps
```

| Service | Port | Purpose |
|---|---|---|
| Redis | 6379 | Task queues, leases, and progress events |
| MinIO | 9000 / 9001 | Uploaded files and object storage |
| Docling | 5002 | Structured PDF, DOC, and DOCX parsing |
| Doc-Converter | 5010 | Legacy DOC/DOCX to PDF conversion |
| Tender Collector | 5011 | Public tender notice collection |
| Agent Postgres | 5432 | PostgreSQL 16 + `pgvector` for LangGraph Checkpointer/Store and hybrid vector indexes |
| Bid Agent | 5012 | LangGraph AI orchestration and hybrid retrieval service (evaluation/Q&A, bid generation, review) |

MySQL is managed separately and is not included in `docker-compose.yml`. The current compose file uses the maintainer's local paths for Redis, MinIO, and Agent Postgres data. When moving to another machine, change those `volumes` to writable local directories first.

#### Optional: Enable Langfuse Observability

`langfuse` is isolated under the Docker Compose `observability` profile and is not started by default with `docker compose up -d`. To trace LangGraph node execution, prompts, and latency, start it on demand:

```bash
docker compose --profile observability up -d langfuse
```

Open `http://localhost:3001` to create a project and generate keys, then configure these environment variables and restart `bid-agent`:

- `LANGFUSE_ENABLED=true`
- `LANGFUSE_PUBLIC_KEY=<your-public-key>`
- `LANGFUSE_SECRET_KEY=<your-secret-key>`
- `LANGFUSE_HOST=http://langfuse:3000` (default inside Docker network)

### 5. Start the Frontend and Backend

```bash
bash start.sh
```

The script checks dependencies, writes the local frontend proxy configuration, releases ports `3000` and `1022`, and starts the Go backend and Next.js frontend.

Open:

```text
http://localhost:3000/signin
```

> `start.sh` terminates processes currently using ports 3000 or 1022.

### 6. Sign Up for the First Account

1. Open the registration page and enter a company, name, phone number, and password.
2. No SMS gateway is connected in local development. The verification code appears directly in the page notification or the `debugCode` field of the API response.
3. A new company is created automatically, and the registering user becomes its owner.
4. The repository has no built-in demo account. Any test account belongs only to the local database where it was created.

### 7. Configure an LLM

Sign in and open **System Management > Model Configuration**. Configure at least one working OpenAI-compatible provider:

| Field | Description |
|---|---|
| Base URL | OpenAI-compatible endpoint, usually the provider's `/v1` URL |
| API Key | Stored in the local database and masked in the UI |
| Model ID | Model identifier from the provider console |
| Response type | Usually `Chat Completions` |

Use **Test Connection** before saving. Tender analysis, bid evaluation & Q&A, bid generation, review, and material OCR depend on a working model configuration. Background tender-intelligence jobs also require a super administrator to configure an available system model.

### 8. Optional Integrations

Feishu sign-in and notifications are optional:

```bash
cp .env.example .env.local
```

Set `FEISHU_APP_ID`, `FEISHU_APP_SECRET`, and, when needed, a publicly reachable
`FEISHU_PUBLIC_BASE_URL` in `.env.local`.

Use `bid-engine-backend/conf/conf-local.override.yml` for private PDF services, CORS domains, and other deployment-specific settings. See
[`conf-local.yml`](./bid-engine-backend/conf/conf-local.yml) for the complete configuration template.

### 9. Stop the Services

- Press `Ctrl+C` in the terminal running `start.sh` to stop the frontend and backend.
- Supporting containers keep running. Use `docker compose stop` to stop them.
- The optional Docker MySQL container must be stopped separately with `docker stop bid-engine-mysql`.

### Troubleshooting

| Symptom | Resolution |
|---|---|
| `start.sh` cannot reach MySQL | Verify `127.0.0.1:3306`, `root/root`, and that the `mysql` executable is in `PATH` |
| Database tables are missing or APIs return 500 | Create `smart-bid` and import all of `docs/sql/smart-bid.sql` |
| Document parsing is unavailable | Run `docker compose ps` and verify that `docling` and `doc-converter` are running and healthy |
| Tender collection is unavailable | Verify `tender-intel-collector` and open `http://localhost:5011/healthz` |
| Bid evaluation/Q&A or agent orchestration is unavailable | Run `docker compose ps` to verify `agent-postgres` and `bid-agent` are healthy, and check `http://localhost:5012/healthz` |
| AI jobs keep failing | Test the model configuration and verify Base URL, model ID, response type, and account quota |
| The frontend cannot reach the backend | Start the app from the repository root with `bash start.sh` |
| A required port is in use | `start.sh` terminates processes on 3000/1022, so save other work before running it |
| Docker reports a data-directory error | Change the Redis, MinIO, and Agent Postgres `volumes` in `docker-compose.yml` to writable local paths |

### Optional: Run the Frontend and Backend in Containers

After preparing MySQL and the supporting services:

```bash
docker build -t bid-engine-backend:local -f bid-engine-backend/Dockerfile bid-engine-backend/
docker build -t bid-engine-frontend:local -f bid-engine-frontend/Dockerfile bid-engine-frontend/
bash docker-start.sh local
```

Open `http://localhost:8080`. In container mode, the frontend uses `8080` and the backend uses `8081`. The backend connects to host-based MySQL, Redis, MinIO, and parsing services through `host.docker.internal`.

`start.sh` and `docker-start.sh` share the same MySQL, Redis, and MinIO instances. Do not run both frontend/backend stacks at the same time, or jobs may be consumed twice.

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
| LLM integration | OpenAI-compatible APIs with user-level and system-level configuration |

### End-to-End Data Flow

```text
Tender notice
  → Bid evaluation & Q&A: pre-bid Go/No-Go assessment, hybrid material search, redline memory, cited Q&A
  → Tender analysis: normalization, chapters, fields, clauses, risks, outline, summary
  → Bid generation: outline review, material matching, LangGraph streaming drafting, editing
  → Bid review: checklist generation, evidence tracing, human review, remediation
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
├── start.sh                   # Local full-stack launcher
├── docker-compose.yml         # Supporting services (including agent-postgres, bid-agent, and optional langfuse)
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
