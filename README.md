<div align="center">

# 事格 TaskGrid

**简单好用的个人与团队任务管理：「我的一天」智能清单 + 团队看板 + 中式农历日历，并与「序格 PhaseGrid」原生双向联通。**

[![Go 1.26](https://img.shields.io/badge/Go-1.26%20(CGO__ENABLED=0)-00ADD8?logo=go&logoColor=white)](#)
[![React 19](https://img.shields.io/badge/React-19%20%2B%20TypeScript%205.8-4F46E5)](#)
[![Binary Size](https://img.shields.io/badge/Single%20Binary-15.29%20MiB-10B981)](#核心工程实测指标)
[![License](https://img.shields.io/badge/License-Apache--2.0%20(No--SaaS)-F59E0B)](./LICENSE)

[在线云服务](https://taskgrid.tokeny-ai.com) · [English README](./README_EN.md) · [核心架构文档](./docs/03-技术方案.md) · [M0 压测报告](./docs/poc/POC-summary.md)

</div>

---

## 产品全景一览（桌面端 1440×900 视口实拍 · 1024×640 导出）

### 1. 交互式自然语言快录与时间块预览首页
![事格 TaskGrid 产品首页](./docs/images/01-landing-hero.png)

### 2. 工作台空间与行动清单中心
![事格 TaskGrid 工作台](./docs/images/02-workspace-hub.png)

### 3. 今日 15 分钟时间块排程 + 番茄专注 + Tokeny AI 助手（Dry-Run 预览方案）
![事格 TaskGrid 今日时间块与 AI 助手](./docs/images/03-editor-timebox-ai.png)

### 4. 清单与团队分诊 + 非挤压微步骤抽屉（进度自动封顶 99% 防误关序格）
![事格 TaskGrid 清单与微步骤抽屉](./docs/images/04-editor-list-checklists.png)

### 5. 看板流视图与序格 PhaseGrid 双向联通配置
| 5 列敏捷看板流 | 序格 PhaseGrid 双向联通弹窗 |
| :---: | :---: |
| ![看板流](./docs/images/05-editor-kanban-board.png) | ![序格双向联通](./docs/images/06-phasegrid-bridge-modal.png) |

---

## 为什么做「事格 TaskGrid」？

在日常研发与团队交付中，宏观项目排期软件（如甘特图/WBS）解决「项目何时上线」，却难以承接成员每天真实的 **15 分钟执行节奏、零散群聊待办、防拖延微步骤与个人私密日程**；而传统待办工具又与团队项目彻底割裂，导致同一件事要填两遍进度和工时。

**事格 TaskGrid** 作为 **Tokeny 云服务矩阵** 成员，专为「个人私密专注 + 团队敏捷行动」打造，并与兄弟产品 **[序格 PhaseGrid](https://phasegrid.tokeny-ai.com)** 形成天然互补：

- **个人私密 × 团队共享物理级四参隔离**：同一工作台内清晰划分个人私密空间与团队共享分诊池；私密任务绝不混入团队周报、共享看板、团队站会日报或离职交接；支持显式「公开至团队」二次确认。
- **一句话中英双语快录 + 中国法定调休重复**：实时识别 `明天下午3点 完成灰度验收 ~90m !p0 #核心交付 @林致远` 及 `每个法定工作日`、`每月最后一个法定工作日`（内置 2025–2027 国务院调休与补班日历），天然保护 `#2楼`、`C#`、`user@company.com` 不误判。
- **中式月历视图**：周一起始，每天显示农历（初一显示月名）、二十四节气、传统/公历节日，法定节假日标「休」、调休补班标「班」；任务按截止日落在格子里，双击/悬停「+」快速添加，拖动即可改期。
- **15 分钟时间块排程与一键智能求解**：自动避让锁定会议与午休时段，守住每日健康专注上限，搭配内置番茄专注计时与一键日志落盘。
- **序格 PhaseGrid 零侵入双向执行桥**：通过 `/api/v1/auth/me` 自动发现序格空间，拉取关键路径任务至今日时间块；采用 7 态最短路径跳板 + Origin Mutation Ledger 防回环账本实现双向零死循环同步，支持一键回填序格工时草稿。
- **先预览再落盘的 AI 行动助手与 MCP Server**：支持群聊文字/截图提炼、一键排今日时间块、防拖延微步骤拆解与收官站会日报，每项变更均生成可勾选确认的预览草案；同步内置 Streamable HTTP `POST /mcp`（强制单空间绑定与细粒度权限控制）。
- **零 Chrome 矢量 PDF 行动手账 + 脱敏日历订阅 + OWASP 安全 CSV**：单文件内嵌纯 Go TrueType 字体子集引擎，毫秒级生成零豆腐块、无水印 A4 每日时间块手账与团队周报 PDF；支持 `.ics` 只读脱敏日历订阅（默认隐藏私密标题为「个人专注时段（已占用）」）。
- **单机 30 秒开跑 + 云端 MySQL 8.0 双擎同构**：单机版默认 SQLite WAL，零外部依赖；云端 SaaS 生产版原生对接 MySQL 8.0（`InnoDB utf8mb4_bin`）与 Tokeny SSO 统一积分体系。

---

## 与序格 PhaseGrid 的协同定位

```text
┌─────────────────────────────────────────────────────────────────────────┐
│                    序格 PhaseGrid（宏观项目排期主阵地）                    │
│   WBS 树 · 关键路径(CPM) · 基线对比 · 资源负载 · 客户视图 · D09 工时审批   │
└───────────────────┬─────────────────────────────────▲───────────────────┘
                    │ CompactSnapshot (Gzip + ETag)   │ 7态最短路径 PATCH
                    │ + HMAC-SHA256 Outbound Webhook  │ + D09 工时草稿回填
┌───────────────────▼─────────────────────────────────┴───────────────────┐
│                    事格 TaskGrid（个人专注与团队日清工作台）                │
│   双语快录 · 15m 时间块 · 番茄专注 · 微步骤清单 · 团队分诊 · 矢量手账 PDF  │
└─────────────────────────────────────────────────────────────────────────┘
```

---

## 30 秒极速启动

### 方式一：源码一键编译运行（单机 SQLite WAL，零外部依赖）

需要 `Go 1.26+` 与 `Node.js 22+` / `pnpm 10+`：

```bash
# 1. 编译前端工作台（自动输出至 cmd/taskgrid/webui/dist）
cd web && pnpm install && pnpm run build && cd ..

# 2. 编译纯 Go 静态单文件二进制（CGO_ENABLED=0，含内嵌时区库实测 15.29 MiB）
CGO_ENABLED=0 go build -tags timetzdata -trimpath -ldflags="-s -w" -o taskgrid ./cmd/taskgrid

# 3. 启动服务（默认监听 127.0.0.1:8096，自动初始化示例空间与 16 套场景模板）
./taskgrid
```

浏览器打开 `http://127.0.0.1:8096` 即可立即体验！

### 方式二：Docker / MySQL 8.0 生产部署

仓库已提供开箱即用的多阶段非 root 最小镜像与双账号权限分离脚本：
- 数据库最小权限初始化：[deploy/init-mysql.sql](./deploy/init-mysql.sql)
- 容器镜像构建：[deploy/Dockerfile](./deploy/Dockerfile)
- 一键社区容器编排：[docker-compose.yml](./docker-compose.yml) 与环境变量模板 [.env.example](./.env.example)

---

## 核心工程实测指标

以下全部数据均来自本仓可复现基准测试（`Windows/amd64` · `Go 1.26.4` · `CGO_ENABLED=0` · `Intel Core Ultra 9 185H`），详见 [M0 压测总览](./docs/poc/POC-summary.md)：

| 核心能力 | 全规模夹具实测成绩 | 门禁要求 | 报告溯源 |
| :--- | :--- | :---: | :---: |
| 静态单文件总体积（含 React 19 + 字体子集 + 双库驱动 + 时区库） | **`15.29 MiB`** (`16,032,768 B`) | `<= 19.0 MiB` | [POC-summary](./docs/poc/POC-summary.md) |
| 120B 中英双语自然语言快录 | **`1.74 μs/op` (`1 allocs/op`, `P99=7.60 μs`)** | `< 25 μs` | [POC-1](./docs/poc/POC-1-双语快录词法器与法定调休RRULE压测报告.md) |
| 1,000 条中国法定调休 RRULE × 365 天展开 | **`0.673 ms/op`** | `< 1.0 ms` | [POC-1](./docs/poc/POC-1-双语快录词法器与法定调休RRULE压测报告.md) |
| 500 任务 + 200 固定障碍 15m 时间块求解 + 独立校验 | **`0.199 ms/op` (`P95=1.01 ms`)** | `P50 < 0.38 ms · P95 < 0.85 ms · P99 < 1.2 ms` | [POC-2](./docs/poc/POC-2-位图15m时间块求解与HLC合并压测报告.md) |
| 50 人 × 14 天团队空闲时间求交（精确 64-bit 掩码） | **`1.35 μs/op` (`1 allocs/op`)** | `P50 < 1.2 μs · P95 < 2.5 μs · P99 < 5.0 μs` | [POC-2](./docs/poc/POC-2-位图15m时间块求解与HLC合并压测报告.md) |
| 序格 2,000 任务 Gzip 快照解码 + WBS 深度校验 | **`2.47 ms/op` (`P50=2.06 ms / P95=3.54 ms`)** | `P50 < 2.8 ms · P95 < 5.5 ms · P99 < 8.0 ms` | [POC-3](./docs/poc/POC-3-序格PhaseGrid双向桥防回环与7态跳板压测报告.md) |
| 序格双向桥 50 轮并发混沌防回环压测 | **`0` 冗余反向 PATCH / `89` 回声精确吸收** | `0` 回环 | [POC-3](./docs/poc/POC-3-序格PhaseGrid双向桥防回环与7态跳板压测报告.md) |
| 零 Chrome 284 唯一汉字（300+ 字形）A4 矢量手账 PDF | **`82.4 KB` / `6.09 ms/op` (`P99=16.55 ms`)** | `< 100 KB` & `< 35 ms` | [POC-4](./docs/poc/POC-4-零Chrome矢量手账PDF与SQLite并发审计压测报告.md) |
| SQLite WAL 50 并发协程 × 5 写事务（250 条 HMAC 审计链） | **`0 SQLITE_BUSY` / 100% 链完整** | `0` 锁冲突 | [POC-4](./docs/poc/POC-4-零Chrome矢量手账PDF与SQLite并发审计压测报告.md) |

---

## Tokeny 云服务产品矩阵

| 产品 | 定位 | 官网 |
| :--- | :--- | :--- |
| **事格 TaskGrid** | 个人 15 分钟时间块专注与团队敏捷行动工作台（当前仓库） | https://taskgrid.tokeny-ai.com |
| **序格 PhaseGrid** | 团队项目排期、关键路径与工时协同（与事格原生双向联通） | https://phasegrid.tokeny-ai.com |
| **墨格 InkGrid** | 复杂报表与精准矢量套打引擎 | https://inkgrid.tokeny-ai.com |
| **光格 LumaGrid** | AI 在线影像与无损修图工作台 | https://lumagrid.tokeny-ai.com |
| **绘界 DiagramForge** | AI 架构设计与多人协作白板 | https://diagram.tokeny-ai.com |
| **简格 VitaGrid** | 精准排版的智能简历工作台 | https://cv.tokeny-ai.com |

---

## 开源许可说明（Apache-2.0 with Additional SaaS Restriction Conditions）

本项目采用 **Apache-2.0 附加商业托管限制条款（No-SaaS）** 开源发布，详见 [LICENSE](./LICENSE) 与第三方依赖声明 [THIRD-PARTY-LICENSES.md](./THIRD-PARTY-LICENSES.md)：

- **免费允许**：个人学习、研究、企业/组织内部自建部署（私有服务器或私有云仅供本企业员工及直接项目协作成员使用）。
- **需单独商业授权**：未经 Tokeny Cloud 书面授权，不得将本项目或其衍生版本作为面向第三方公众收费的多租户 SaaS / PaaS 云服务对外运营或转售。
