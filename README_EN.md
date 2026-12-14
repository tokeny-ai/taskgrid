<div align="center">

# TaskGrid (事格)

**A fast, self-hostable personal 15-minute timeboxing & team agile execution workbench — with native bidirectional interoperability for PhaseGrid.**

[![Go 1.26](https://img.shields.io/badge/Go-1.26%20(CGO__ENABLED=0)-00ADD8?logo=go&logoColor=white)](#)
[![React 19](https://img.shields.io/badge/React-19%20%2B%20TypeScript%205.8-4F46E5)](#)
[![Binary Size](https://img.shields.io/badge/Single%20Binary-15.29%20MiB-10B981)](#verified-engineering-benchmarks)
[![License](https://img.shields.io/badge/License-Apache--2.0%20(No--SaaS)-F59E0B)](./LICENSE)

[Live Cloud](https://taskgrid.tokeny-ai.com) · [中文说明](./README.md) · [Architecture Docs](./docs/03-技术方案.md) · [POC Benchmarks](./docs/poc/POC-summary.md)

</div>

---

## Live Screenshots (Desktop 1440×900 Viewport · 1024×640 Export)

![TaskGrid Landing Page](./docs/images/01-landing-hero.png)
![TaskGrid Workspace Hub](./docs/images/02-workspace-hub.png)
![TaskGrid 15-Minute Timebox Planner and AI Copilot](./docs/images/03-editor-timebox-ai.png)
![TaskGrid List, Triage and Flat Checklists Drawer](./docs/images/04-editor-list-checklists.png)

| 5-Column Agile Kanban Flow | PhaseGrid Bidirectional Bridge Modal |
| :---: | :---: |
| ![Kanban Flow](./docs/images/05-editor-kanban-board.png) | ![PhaseGrid Bridge](./docs/images/06-phasegrid-bridge-modal.png) |

---

## Highlights

- **Strict Personal Private Vault × Team Shared Workspace Isolation**: Manage private routines alongside shared team triage in one workbench. A 4-parameter visibility guard ensures private items never leak into team boards, weekly PDFs, standup summaries, WebSockets, or offboarding transfers.
- **Zero-Backtracking Bilingual Quick-Add & Statutory Holiday Recurrence**: Instantly extracts dates, durations (`~45m`), priorities (`!p0`), tags (`#core`), assignees (`@user`), and CN statutory workday rules while protecting `#2F`, `C#`, and email addresses.
- **15-Minute Timebox Planner & Auto-Solver**: Bit-exact 96-tick daily scheduling with fixed-obstacle avoidance, lunch breaks, daily capacity guard, and built-in Pomodoro focus logging.
- **Zero-Intrusion PhaseGrid Bidirectional Bridge**: Discovers PhaseGrid workspaces via `/api/v1/auth/me`, imports critical-path tasks, syncs status/progress via a 7-state shortest-path adapter + Origin Mutation Ledger (zero ping-pong loops), and pushes D09 timesheet drafts.
- **Human-Confirmed AI Action Copilot & Streamable HTTP MCP**: 4 typed workflows (chaos/screenshot extraction, auto-timebox, micro-step breakdown, EOD standup) producing checkable Dry-Run proposals, plus a workspace-bound `POST /mcp` server.
- **Zero-Chrome Vector CJK PDF & Safe Codecs**: Built-in TrueType subsetting renders crisp A4 Daily Planner and Weekly Report PDFs without Headless Chrome, alongside privacy-masked read-only `.ics` feeds and formula-safe CSV import/export.
- **Single-Binary Dual-Engine Core**: Ships as one `15.29 MiB` static binary (`CGO_ENABLED=0`, `-tags timetzdata`) supporting SQLite WAL out of the box and MySQL 8.0 (`InnoDB utf8mb4_bin`) for multi-tenant SaaS deployments.

---

## 30-Second Quickstart

```bash
# 1. Build embedded React 19 UI
cd web && pnpm install && pnpm run build && cd ..

# 2. Build static Go binary (CGO_ENABLED=0, -tags timetzdata)
CGO_ENABLED=0 go build -tags timetzdata -trimpath -ldflags="-s -w" -o taskgrid ./cmd/taskgrid

# 3. Run locally on http://127.0.0.1:8096 (SQLite WAL + demo workspace + 16 SOP templates)
./taskgrid
```

For Docker & MySQL 8.0 self-hosted deployment, see [Dockerfile](./Dockerfile), [docker-compose.yml](./docker-compose.yml), [.env.example](./.env.example), and [deploy/init-mysql.sql](./deploy/init-mysql.sql).

---

## Verified Engineering Benchmarks

Measured on `Windows/amd64` · `Go 1.26.4` (`CGO_ENABLED=0`) · `Intel Core Ultra 9 185H` (full methodology & reports in [docs/poc/POC-summary.md](./docs/poc/POC-summary.md)):

| Capability | Measured Result | Target Gate |
| :--- | :--- | :---: |
| Embedded Single Static Binary (`-tags timetzdata`) | **`15.29 MiB`** (`16,032,768 B`) | `<= 19.0 MiB` |
| 120B Bilingual Quick-Add Lexer | **`1.74 μs/op` (`1 allocs/op`, `P99=7.60 μs`)** | `< 25 μs` |
| 1,000 Statutory Holiday RRULEs × 365d | **`0.673 ms/op`** | `< 1.0 ms` |
| 500 Tasks + 200 Obstacles 15m Timebox Solver + Verifier | **`0.199 ms/op` (`P95=1.01 ms`)** | `P50 < 0.38 ms · P95 < 0.85 ms · P99 < 1.2 ms` |
| 50-Member × 14-Day Team Free-Slot Intersection | **`1.35 μs/op` (`1 allocs/op`)** | `P50 < 1.2 μs · P95 < 2.5 μs · P99 < 5.0 μs` |
| 2,000-Task PhaseGrid Gzip Snapshot Decode + WBS Depth Check | **`2.47 ms/op` (`P50=2.06 ms / P95=3.54 ms`)** | `P50 < 2.8 ms · P95 < 5.5 ms · P99 < 8.0 ms` |
| 50-Round Bidirectional Chaos Sync | **`0` redundant reverse PATCHes** | `0` loops |
| Zero-Chrome 284-CJK (300+ Glyphs) Vector Daily Planner PDF | **`82.4 KB` / `6.09 ms/op` (`P99=16.55 ms`)** | `< 100 KB` & `< 35 ms` |
| SQLite WAL 50 Goroutines × 5 Chained HMAC Audit Writes | **`0 SQLITE_BUSY` / 100% chain intact** | `0` lock failures |

---

## License

TaskGrid is licensed under **Apache-2.0 with Additional SaaS Restriction Conditions (No-SaaS)**. See [LICENSE](./LICENSE) and [THIRD-PARTY-LICENSES.md](./THIRD-PARTY-LICENSES.md). Free for personal use, research, and internal enterprise self-hosting; offering multi-tenant hosted SaaS to third-party customers requires a commercial license from Tokeny Cloud.
