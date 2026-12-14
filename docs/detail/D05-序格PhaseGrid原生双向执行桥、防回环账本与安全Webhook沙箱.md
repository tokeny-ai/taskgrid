# D05 · 序格 PhaseGrid 原生双向执行桥、防回环账本与安全 Webhook 沙箱详细设计

| 文档属性 | 内容 |
| :--- | :--- |
| **文档编号** | `TKG-DETAIL-D05` |
| **版本号** | `v1.1.0` |
| **状态** | R-P2 红队收口冻结基线（Gate R-P2 通过标准） |
| **所属模块与代码路径** | `BRIDGE` · `internal/service/bridge`（传输路由挂载于 `internal/transport/httpserver`） |
| **唯一归属物理表（5 张）** | `tkg_phasegrid_connections` (`pgc_`) · `tkg_phasegrid_task_links` (`pgl_`) · `tkg_sync_conflicts` (`scf_`) · `tkg_webhooks` (`wbh_`) · `tkg_webhook_deliveries` (`whd_`) |
| **错误码命名空间** | `TKG_BRIDGE_*` |
| **暴露内部接口** | `ports.PhaseGridBridge` · `ports.WebhookDispatcher` |
| **上游依据** | `《02-系统设计》` §1 (`R1, R4, R5, R7, R8`), §2 (`NG-1, NG-3, NG-5`), §3.2, §4, §6 (`D1, D4, D5, D10`) · `《03-技术方案》(v1.1.0)` §2, §4 (`§4.1–§4.5` 全局冻结契约), §5, §6 (`POC-3`) · `《05-SaaS商业模式与多租户架构方案》` §3.1, §4, §5 |
| **兄弟系统对齐基线** | `序格 PhaseGrid` 现网源码（`httpserver/server.go`, `timesheet.go`, `notify.go`, `domain/project/models.go`, `service_wbs.go`, `repo_internal.go`, `service/notify/webhooks.go`, `crypto.go`, `service/auth` API Key 权限模型） |
| **关联兄弟文档** | `D01`（HKDF/AES-256-GCM 凭据库、`ConfirmVerifier.VerifyAndConsumeL3`、`safenet`、`db.DB.RunInTx`） · `D02`（`ports.TaskStore` 6 态流转与 4 参 `visibilityGuardSQL` 私密隔离） · `D03`（`ports.FocusPlanner` 未同步专注流水汇总与 `is_critical` 排块加权） · `D04`（HLC 三路合并核与 `ports.RoomBroadcaster`） · `D06`（下班日报 + `D09` 工时草稿核销推送） · `D08`（`ports.QuotaGuard`、`ports.AuditLogger`、`ports.LeaseCoordinator`、离职交接联动） |
| **跨文档契约声明** | 本文是「事格 TaskGrid ↔ 序格 PhaseGrid」双向同步协议、防回环账本（`Origin Mutation Ledger`）、序格 7 态合法最短路径跳板及事格标准安全出站 Webhook 的**唯一权威契约源**。任何模块严禁绕过 `ports.PhaseGridBridge` 直接向序格实例发起 HTTP 请求，亦严禁修改序格一行源码或跨数据库直连序格物理表。 |

### 版本修订记录

| 版本 | 日期 | 作者 | 修订摘要 |
| :--- | :--- | :--- | :--- |
| `v1.0.0` | 2026-12-11 | 架构组主笔工程师 3 | 初版基线：建立双层拉取（`/my-tasks` 仅作发现、`Snapshot + If-None-Match` 增量同步）、叶升父/结项只读熔断、无 `keyId` 防 Ping-Pong 账本、3-Way Merge 冲突草稿、7 态最短路径拆包 PATCH 及本系统安全出站 Webhook 设计。 |
| `v1.1.0` | 2026-12-11 | 架构组主笔工程师 3 | **R-P2 五路红队外科手术收口**：① 对齐序格 API Key 禁带 `workspace:admin` 源码事实，废除空间级空 `ProjectID: ""` Webhook 注册与未实现的窄窗授权参数，改为建连调 `GET /api/v1/auth/me` 自动发现远端空间列表（初始 `polling_active`），在 `POST .../import` 绑定非空 `ProjectID` 时按项目注册 HMAC Webhook；② 修正序格右开区间 `[StartSlot, EndSlot)` 截止期为 `endSlot - 1`、列式解码兼容 `len(row) >= 24`（`24..28` 变长尾列）、改期预览统一走 JSON Body `"dryRun": true` 并由事格比对 `MutationDelta` 算差值、工时推送前置查 `GET .../tasks/{tid}/timesheet` 防 `upsert` 整格覆写且按嵌套 `data.entry.id` 反序列化、`CanonicalSyncDigest` 非 `blocked` 态清空 `blockedReason`；③ 入站防重放键升级为已验签 `connID + ":" + signatureHex`，连接/Webhook 变更 `host` 强制重传明文密钥，全量链接/冲突 SQL 强制 `INNER JOIN` 4 参私密守卫，双 `safenet.Client` 物理隔离 `AllowedHostPorts`，事件名对齐 `tkg.task.triaged` 并剥离 `tkg.timeblock.packed` 私密块，`L3` 解绑先本地事务 `VerifyAndConsumeL3` 再清理远端，统一 `taskgrid/internal/...`、`db.DB.RunInTx`、5 参 `errs.New`、5 表 `IF NOT EXISTS` + `fk_*_tenant` + SQLite 单列外键索引及 `TransferOrDisableMemberConnectionsTx`。 |

---

## 1. 范围与职责

### 1.1 分阶段能力演进矩阵

| 里程碑 | 核心交付能力 | 机器可验收退出标准（DoD） |
| :---: | :--- | :--- |
| **M0 (`POC-3`)** | 序格协议栈混沌联调验证（防回环账本、7 态两跳路径、Tx1/Tx2 拆包 PATCH、叶升父熔断） | 对接序格协议桩连续 50 轮交叉编辑 + Webhook 回声，**多余反向 PATCH 次数 `== 0`**；`blocked -> done` 两跳 100% 收敛；叶升父零死信。 |
| **M1（核心底座）** | 5 张双擎兼容物理表迁移、HKDF+AES-256-GCM 凭据加解密、双隔离 `safenet.Client` 出站绑定、7 态静态最短路径查表 | SQLite WAL 与 MySQL 8.0 双引擎建表与 CRUD 单测 100% 通过；静态 SQL 扫描 0 方言违禁词。 |
| **M2（双向桥与沙箱）** | 建连空间自动发现、导入时项目级 Webhook/ETag 自适应通道、`CompactSnapshot` 列式增量同步、`Origin Mutation Ledger`、3-Way Merge 冲突持久化、200ms 项目级合批 Outbox、`D09` 工时增量防覆写推送、出站 Webhook 6 次指数退避投递 | 2,000 任务项目 `304` 轮询零载荷，变更全真值解码 `< 8 ms`；出站 Webhook 100% 物理屏蔽与剥离一切 `visibility='private'` 元素。 |
| **M3（工作台联动）** | 零改序格源码的一键跳转序格 API 密钥页 + 粘贴 `phg_key_...` 自动拉出空间与项目下拉列表、首次发现向导（`/my-tasks`）、WBS 面包屑与关键路径徽章、改期 JSON `dryRun: true` 影响预览弹窗、冲突一键恢复面板 | 粘贴 `phg_key_...` 免手抄空间 ID 自动加载项目；普通一线 `member` 账号导入项目时 0 报错提示并自动激活 `30s~60s` ETag 条件同步。 |
| **M4（红队与发版）** | `T-01..T-10`、`X-01..X-08`、`C-01..C-06` 全量自动化回归套件 | SSRF 内网/云元数据/IPv4-mapped IPv6/302 重定向及改 `host` 套取密文拦截率 100%；多副本租约锁并发投递零重复。 |

### 1.2 明确的非目标（归属其他文档或兄弟系统）

1. **绝不侵入修改序格源码或跨库直连（`R5`）**：不要求序格新增任何未实现的 OAuth 窄窗路由或专属接口、不要求序格在 Webhook JSON 中补 `keyId` 字段、绝不共享或直连 `tokeny_phasegrid` MySQL 逻辑库。
2. **绝不在事格重建多级 WBS 树、FS/SS/FF/SF 拓扑依赖图与 CPM 正逆推算引擎（`NG-1`，归口 `序格 PhaseGrid`）**：仅导入序格 `isSummary == 0` 的可执行叶任务；序格父级 WBS 层级仅拼装为只读面包屑字符串 `remote_wbs_breadcrumb`（如 `"一期交付 / 后端研发 / 支付网关"`）供执行者知晓上下文。
3. **绝不将个人微观执行隐私反向污染序格项目树（`《02》§3.2`）**：用户在事格内为关联任务拆解的扁平微步检查项（`tkg_checklists`，归属 `D02`）、排入日历的 `15m` 时间块（`tkg_timeblocks`，归属 `D03`）及个人执行备注 100% 留存事格本地，绝不写回序格子任务或甘特排期槽。
4. **绝不自建企业工时审批账本（`NG-3`，归口 `序格 PhaseGrid D09`）**：事格只负责读取序格任务当日已有工时并将未同步番茄专注流水（`tkg_focus_logs`）经人类会话确认后安全推送为序格 `phg_timesheet_entries` 的 `draft` 草稿条目，后续周提交（`submit`）、经理审核（`review`）与锁定均在序格闭环。
5. **绝不做 15+ 第三方 IM 双向后台长连接同步器（`NG-5`）**：外部自动化系统统一通过本模块提供的标准 HMAC-SHA256 出站 Webhook（`tkg_webhooks`）集成。

### 1.3 「序格宏观事实源」vs「事格微观执行域」字段所有权硬边界

| 字段所有权分类 | 涵盖具体字段 | 数据流向 | 越界硬拦截规则 |
| :--- | :--- | :---: | :--- |
| **序格宏观只读投影域** | 项目编码/名称（`remote_project_code/name`）、WBS 父路径面包屑（`remote_wbs_breadcrumb`）、左闭右开计划半天槽（`[remote_start_slot, remote_end_slot)` 换算的计划排期与默认 `due_at_ms`）、关键路径标记（`remote_is_critical`）、里程碑名称 | **序格 → 事格（单向只读）** | 事格 API 物理拒绝直接修改关联任务的序格排期槽；若执行者需申请延期，必须显式调用改期影响预览接口（向序格 `POST .../reschedule` 发送 JSON Body `"dryRun": true`）查看滑移影响后再跳转或提交确认。 |
| **受控双向同步域** | 执行状态（事格 6 态 `status` ↔ 序格 7 态 `status`）、完成百分比（`progress_pct: 0..100`）、阻塞原因（仅处于 `blocked` 态时的 `blocked_reason`） | **序格 ⇄ 事格（双向受控 + 3-Way Merge）** | 仅 `mutation_origin IN ('local_user', 'local_ai_confirmed')` 且 `sync_state == 'active'` 时允许入队回写；遇汇总任务或只读项目立即熔断。 |
| **单向显式推送域** | 番茄专注计时汇总转换的工时填报草稿（先查当日已有分钟数防覆写，再推送 `workDate`, `minutes`, `category='project'`, `note`） | **事格 → 序格 `D09`（人类确认单向推送）** | 属于 `L2` 动作，必须经人类登录会话（`user_session`）确认后方可调用序格 `POST /api/v1/workspaces/{wsId}/timesheets/entries`，绝不后台静默乱填或盲目覆写当日既有工时。 |
| **事格本地微观执行域** | 微步检查项（`tkg_checklists`）、日内 `15m` 时间块（`tkg_timeblocks`）、番茄钟原始流水（`tkg_focus_logs`）、四象限个人调整、本地标签与私密笔记（`notes_md`） | **100% 留存事格本地（零出站）** | 勾选本地微步检查项仅按完成比例自动计算本地 `progress_pct`（未显式完成任务时出站进度封顶 `99%`），检查项文本本身永不出站。 |

---

## 2. 需求追踪

| 需求来源 | 核心约束摘要 | 本文落点章节 |
| :--- | :--- | :--- |
| **`《02》 R1`** | 纯 Go 单二进制 `≤ 19.0 MiB`，零重型第三方 SDK，仅用标准库 `net/http` + `crypto/*` | `§4.3`, `§5.2`, `§6.4` |
| **`《02》 R4` & `《03》 §4.2`** | SQLite WAL + MySQL 8.0 `utf8mb4_bin` 双擎零方言漂移：索引列定长 `VARCHAR(N)`、大文本 `LONGTEXT/TEXT` 无默认值、可选外键 `NULL DEFAULT NULL` + 表级 FK + SQLite 单列左前缀索引、唯一 `db.DB.RunInTx` 签名 | `§4.1`, `§4.2`, `§6.2` |
| **`《02》 R5` & `D4`** | 零侵入序格代码：建连 `GET /auth/me` 自动发现远端空间；`/my-tasks` 仅作首次发现向导；增量同步强制走 `GET /api/v1/projects/{id}/snapshot` + `If-None-Match`（`304` 零字节） | `§5.1`, `§6.1`, `§6.2` |
| **`《02》 R5`** | 物理拦截向序格 `isSummary == 1` 汇总任务或 `completed/archived` 项目回写；动态“叶升父”自动降级只读零死信 | `§3.3`, `§6.2`, `§6.4`, `§8.2` |
| **`《02》 R5` & `D5`** | `Origin Mutation Ledger`（`last_pushed_remote_rev` + 非阻塞清空原因的规范化字段 SHA-256 + `mutation_origin` Outbox 硬守卫）100% 斩断无 `keyId` Webhook Ping-Pong 死循环 | `§3.3`, `§4.1`, `§6.3` |
| **`《02》 R5`** | 序格 7 态合法路径跳板（如 `blocked -> in_progress -> done`）且物理拆分状态跃迁与属性更新 PATCH（规避序格 Tx1/Tx2 半成功撕裂） | `§3.5`, `§6.4` |
| **`《02》 R7` & `《03》 §4.3–4.5`** | 4 参 `visibilityGuardSQL` `INNER JOIN` 强隔离；出站 Webhook 剥离一切 `private` 元素；双 `safenet.Client` 隔离 `AllowedHostPorts`；改 `host` 强制重输密钥 | `§4.3`, `§5.3`, `§7.1–§7.9` |
| **`《02》 NG-3` & `《05》 §1.1`** | 专注流水前置对账已有工时后汇总推送至序格 `D09` 生成草稿，解析 `data.entry.id` 并打标已同步 | `§5.1.7`, `§6.5` |
| **`《02》 D10`** | 断连重连基于 `base_state_json` 的字段级 3-Way Merge，双端同字段冲突落 `tkg_sync_conflicts` 可一键恢复 | `§3.3`, `§4.1.3`, `§6.3.2` |
| **`《03》 §4.1 & §5`** | 唯一归属 5 张表及 ID 前缀 `pgc_ / pgl_ / scf_ / wbh_ / whd_`，`sync_state` 6 枚举、事件 `tkg.task.triaged`、租约名 `bridge.*` 逐字节对齐 | `§3.3`, `§4.1`, `§5.4` |
| **`《05》 §3.1 & §4`** | 一键跳转序格签发 `phg_key_...` 自动拉出空间列表；导入项目时按非空 `ProjectID` 探测 `project:write` 注册 Webhook，普通 `member` `403` 无缝保持 `30s~60s` ETag 轮询 | `§3.2`, `§5.1.1`, `§6.1` |

---

## 3. 领域模型与状态机

### 3.1 领域实体关系图（ER 图）与职责边界

```mermaid
erDiagram
    TKG_TENANTS ||--o{ TKG_PHASEGRID_CONNECTIONS : "isolates_tenant"
    TKG_WORKSPACES ||--o{ TKG_PHASEGRID_CONNECTIONS : "owns_connections"
    TKG_USERS ||--o{ TKG_PHASEGRID_CONNECTIONS : "authorizes_key"
    TKG_PHASEGRID_CONNECTIONS ||--o{ TKG_PHASEGRID_TASK_LINKS : "maintains_links"
    TKG_TASKS ||--o| TKG_PHASEGRID_TASK_LINKS : "maps_1_to_1_leaf"
    TKG_PHASEGRID_TASK_LINKS ||--o{ TKG_SYNC_CONFLICTS : "records_3way_conflicts"
    TKG_WORKSPACES ||--o{ TKG_WEBHOOKS : "configures_outbound"
    TKG_WEBHOOKS ||--o{ TKG_WEBHOOK_DELIVERIES : "tracks_attempts"

    TKG_PHASEGRID_CONNECTIONS {
        varchar32 id PK "pgc_..."
        varchar32 tenant_id FK
        varchar32 workspace_id FK
        varchar32 owner_user_id FK
        varchar16 scope_visibility "private | team"
        varchar512 base_url
        varchar32 remote_workspace_id
        varchar32 remote_actor_id
        varchar20 key_prefix
        varchar1024 api_key_enc
        varchar1024 webhook_secret_enc
        varchar32 sync_mode "polling_active | webhook_active | degraded_backoff | auth_revoked | disabled"
        longtext project_cursors_json
    }

    TKG_PHASEGRID_TASK_LINKS {
        varchar32 id PK "pgl_..."
        varchar32 tenant_id FK
        varchar32 workspace_id FK
        varchar32 connection_id FK
        varchar32 local_task_id UK "tki_..."
        varchar32 remote_project_id "prj_..."
        varchar32 remote_task_id "tsk_..."
        varchar32 sync_state "active | remote_summary_readonly | ..."
        bigint last_known_remote_rev
        bigint last_pushed_remote_rev
        varchar64 last_pushed_digest_sha256
        longtext base_state_json
    }

    TKG_SYNC_CONFLICTS {
        varchar32 id PK "scf_..."
        varchar32 tenant_id FK
        varchar32 link_id FK
        varchar32 local_task_id FK
        varchar32 resolution_status "pending | keep_local | keep_remote | manual_merged"
        longtext base_state_json
        longtext local_patch_json
        longtext remote_state_json
    }

    TKG_WEBHOOKS {
        varchar32 id PK "wbh_..."
        varchar32 tenant_id FK
        varchar32 workspace_id FK
        varchar512 target_url
        varchar1024 secret_enc
        longtext events_json
        tinyint enabled
    }

    TKG_WEBHOOK_DELIVERIES {
        varchar32 id PK "whd_..."
        varchar32 tenant_id FK
        varchar32 webhook_id FK
        varchar64 event_type
        varchar16 status "pending | delivered | failed"
        int attempt_count
        bigint next_retry_at_ms
    }
```

| 实体名称 | 物理表名 | ID 前缀 | 核心领域职责与不变量 |
| :--- | :--- | :---: | :--- |
| **序格实例连接 (`PhaseGridConnection`)** | `tkg_phasegrid_connections` | `pgc_` | 维护目标序格实例 `base_url`、自动发现的远端 `wsp_...`、HKDF+AES-256-GCM 加密的 `phg_key_...` 与入站 Webhook HMAC 密钥，记录自适应通道模式及各导入项目的 `{projectId -> rev, etag, status, remoteIntegId, webhookActive}` 游标字典。支持个人级连接（`scope_visibility='private'`，仅本人可见与操作）与团队空间级连接（`scope_visibility='team'`，空间管理员配置）。 |
| **叶任务映射桥 (`PhaseGridTaskLink`)** | `tkg_phasegrid_task_links` | `pgl_` | 绑定本地唯一事格任务 `tki_...` 与远端唯一序格叶任务 `(prj_..., tsk_...)`；承载远端只读投影字段（项目编码/名称、WBS 父面包屑、左闭右开半天排期槽 `[start_slot, end_slot)`、关键路径标志）、防回环账本（`last_pushed_remote_rev` + `last_pushed_digest_sha256`）以及三路合并共同祖先快照 `base_state_json`。 |
| **双向同步冲突单 (`SyncConflict`)** | `tkg_sync_conflicts` | `scf_` | 当断连/并发窗口内本地与序格同时修改了同一受控字段（如本地标为 `blocked` 而远端 PM 标为 `cancelled`）且值不一致时，冻结该链接回写并落盘 `base / local / remote` 三份快照，供前端一键裁决恢复。 |
| **出站 Webhook (`Webhook`)** | `tkg_webhooks` | `wbh_` | 事格工作空间对外部生态发出的标准 HMAC-SHA256 签名事件订阅配置；严格限定仅分发 `visibility = 'team'` 的团队共享领域事件（对混合批量事件强制前置剥离私密子项）。 |
| **Webhook 投递日志 (`WebhookDelivery`)** | `tkg_webhook_deliveries` | `whd_` | 记录每一次出站投递尝试的状态、HTTP 响应码、脱敏响应片段及最多 6 次指数退避的下次重试租约时间戳 `next_retry_at_ms`。 |

---

### 3.2 `PhaseGridConnection` (`pgc_`) 两阶段项目级自适应通道状态机

**对齐序格现网源码事实（`phasegrid/internal/service/notify/webhooks.go` L1008 & `service/auth` API Key 权限模型）**：
序格签发的任何 `phg_key_...` 均禁止携带 `workspace:admin` scope，因此若以空 `ProjectID: ""` 调用序格 `POST /api/v1/workspaces/{wsId}/integrations` 注册空间级 Webhook 会 100% 触发 `403 WORKSPACE_ADMIN_REQUIRED`！而传入具体非空 **`ProjectID: "prj_..."`** 注册项目级 Webhook 时，序格仅校验该项目上的 `project:write` scope。基于此源码铁证，事格采用**两阶段自适应通道机制**：

1. **阶段一（建连连通探测 `ProbeAndActivateConnection`）**：用户粘贴 `phg_key_...` 后，事格仅调用序格 `GET /api/v1/auth/me`（直接从返回的 `Workspaces` 列表自动发现远端工作空间，免去用户手抄 `wsp_...`！）与 `GET /api/v1/workspaces/{remoteWsId}/projects` 校验 `project:read` 连通性，连接建立成功**初始统一置为 `polling_active`**；
2. **阶段二（导入绑定项目时按项目探测升级 `POST .../import`）**：当用户勾选导入具体 `remoteProjectId` 时：
   - 若事格具备可达回调地址，传入**非空 `ProjectID: remotePrjID`** 调用序格 `POST /api/v1/workspaces/{remoteWsId}/integrations`：
     - **PM / 项目负责人密钥**（推荐勾选 scopes：`["project:read", "project:write", "task:read", "task:write", "timesheet:write"]`）：返回 `201 Created`，事格将 `integ.ID` (`int_...`) 记入 `project_cursors_json[remotePrjID].remoteIntegId`，连接升级为 **`webhook_active`**（秒级脏通知触发 ETag Snapshot 增量拉取 + `300s` 兜底轮询）；
     - **普通一线成员密钥**（序格角色 `member` 或未勾选 `project:write`，最小 scopes：`["project:read", "task:read", "task:write", "timesheet:write"]`）：序格返回 `403 PHG_AUTH_FORBIDDEN`，**事格绝不报错阻断导入**，自动将该项目的 `webhookActive` 标为 `false` 并优雅保持 **`polling_active`**（空间有人在线时每 `30s~60s` ETag 条件轮询，未变更时序格返回 `304` 零字节）！

```mermaid
stateDiagram-v2
    [*] --> probing : "用户粘贴 phg_key_... 发起建连探测"
    probing --> polling_active : "GET /auth/me 自动发现空间 且 GET /projects 返回 200 (初始默认通道)"
    probing --> auth_revoked : "401 PHG_AUTH_UNAUTHORIZED / Key 无效"

    polling_active --> webhook_active : "导入项目时以非空 ProjectID 调 POST /integrations 返回 201"
    polling_active --> polling_active : "导入项目时无 project:write 返回 403 (零报错保持 30s~60s ETag 轮询)"

    webhook_active --> polling_active : "远端项目级 Webhook 被移除或权限降级为 member"
    webhook_active --> degraded_backoff : "连续 3 次网络超时 / 远端 5xx"
    polling_active --> degraded_backoff : "连续 3 次网络超时 / 远端 5xx"

    degraded_backoff --> webhook_active : "退避探测恢复 200/304 且项目级 Webhook 仍有效"
    degraded_backoff --> polling_active : "退避探测恢复 200/304 (ETag 轮询模式)"

    webhook_active --> auth_revoked : "远端吊销 phg_key 返回 401 或离职过户清空旧凭据"
    polling_active --> auth_revoked : "远端吊销 phg_key 返回 401 或离职过户清空旧凭据"
    degraded_backoff --> auth_revoked : "远端返回 401"

    auth_revoked --> probing : "用户或接替人重绑新 phg_key_..."
    webhook_active --> disabled : "用户手动暂停同步 或 离职禁用个人私密连接"
    polling_active --> disabled : "用户手动暂停同步 或 离职禁用个人私密连接"
    disabled --> probing : "用户重新启用同步"
```

---

### 3.3 `PhaseGridTaskLink` (`pgl_`) 同步生命周期状态机与转换约束矩阵

`link.sync_state` 严格遵循 `《03-技术方案》§4.1` 全局冻结的 6 个枚举值：`active | remote_summary_readonly | remote_project_readonly | remote_deleted | conflict_pending | auth_error`。

```mermaid
stateDiagram-v2
    [*] --> active : "导入序格 isSummary==0 叶任务并初始化 base_state_json"

    active --> active : "ETag 200 无冲突合并 / 本地修改成功拆包 PATCH 回写"
    active --> conflict_pending : "3-Way Merge 检测到本地与远端并发修改同一字段且值不同"
    active --> remote_summary_readonly : "Snapshot 发现 isSummary 变为 1 或 PATCH 返 422 PHG_PRJ_SUMMARY_IMMUTABLE_FIELD"
    active --> remote_project_readonly : "Snapshot 发现项目 completed/archived 或 PATCH 返 409 PHG_PRJ_*_READONLY"
    active --> remote_deleted : "Snapshot 全表中该 tsk_ 已不存在 或 PATCH 返 404 TASK_NOT_FOUND"
    active --> auth_error : "PATCH 或 Snapshot 返回 401/403 权限失效"

    conflict_pending --> active : "人类裁决 keep_local (强推最新 baseRev) / keep_remote / manual_merged"
    conflict_pending --> remote_summary_readonly : "裁决期间远端已升格为汇总父任务"
    conflict_pending --> remote_project_readonly : "裁决期间远端项目已结项/归档"
    conflict_pending --> remote_deleted : "裁决期间远端任务已被删除"

    remote_summary_readonly --> active : "远端子任务清空重新退回叶任务 isSummary==0"
    remote_project_readonly --> active : "远端项目从 completed/archived 重新打开为 active/planning"
    auth_error --> active : "连接重绑有效 phg_key_... 并通过重校验"
```

#### 状态转换与 Outbox 行为约束矩阵

| 当前 `sync_state` | 允许的本地任务编辑行为 | Outbox 出站回写行为 | 收到远端 Snapshot 新版本时的入站行为 | 违规强制推送返回错误码 & `details.reason` |
| :--- | :--- | :--- | :--- | :--- |
| **`active`** | 允许改本地 `status`、`progress_pct`、微步检查项、时间块、备注 | 仅当 `mutation_origin IN ('local_user', 'local_ai_confirmed')` 时入合批队列拆包 PATCH 序格 | 执行基于 `base_state_json` 的 3-Way Merge：无冲突静默更新本地（写 `mutation_origin='remote_phasegrid'`）；同字段冲突转 `conflict_pending` | —（正常流转） |
| **`remote_summary_readonly`** | 本地任务转为「远端已升格汇总节点」只读提示卡（保留历史本地检查项与专注记录可查，禁止改关联同步状态） | **物理硬熔断（0 重试、清空待发队列，杜绝死信风暴）** | 继续只读镜像远端汇总进度与排期；若远端删光子节点退回 `isSummary == 0`，自动恢复 `active` | `409 TKG_BRIDGE_REMOTE_SUMMARY_READONLY` (`REMOTE_PROMOTED_TO_SUMMARY`) |
| **`remote_project_readonly`** | 本地禁止修改该任务的同步状态与进度（提示“序格项目已结项/归档”） | **物理硬熔断（0 重试、清空待发队列）** | 若 Snapshot 探测到远端项目重新打开（`status IN ('planning','active','on_hold')`），自动恢复 `active` | `409 TKG_BRIDGE_REMOTE_PROJECT_READONLY` (`REMOTE_PROJECT_ARCHIVED_OR_COMPLETED`) |
| **`remote_deleted`** | 本地保留原任务与用户已记专注流水/笔记（绝不静默误删用户本地心血），支持一键转为普通本地任务 | **物理永久停止回写** | 忽略 | `410 TKG_BRIDGE_REMOTE_TASK_DELETED` (`REMOTE_TASK_NOT_FOUND`) |
| **`conflict_pending`** | 允许继续查看与编辑本地检查项，但受控同步字段锁定待裁决 | **暂停该链接 Outbox 回写**，直至冲突单 `scf_` 被裁决 | 更新冲突单 `scf_.remote_state_json` 为最新远端真值 | `409 TKG_BRIDGE_CONFLICT_PENDING` (`UNRESOLVED_SYNC_CONFLICT`) |
| **`auth_error`** | 本地可正常编辑（暂存本地变更高于 `base_state_json`） | **暂停回写**，标记连接需重授权 | 连接重绑有效 `phg_key_...` 后自动触发 3-Way Merge 补同步 | `403 TKG_BRIDGE_REMOTE_AUTH_FAILED` (`REMOTE_KEY_REVOKED_OR_FORBIDDEN`) |

---

### 3.4 本系统出站 `WebhookDelivery` (`whd_`) 投递状态机

```mermaid
stateDiagram-v2
    [*] --> pending : "领域事件匹配 enabled==1 且剥离私密项后非空 创建投递单 (初始租约 now+30s)"
    pending --> delivered : "Worker CAS 抢占并经独立 webhookHTTPClient POST 返回 2xx"
    pending --> pending : "非 2xx 或网络错误 且 attempt_count < 6 (按退避表更新 next_retry_at_ms)"
    pending --> failed : "attempt_count >= 6 耗尽退避预算 或 Webhook 被停用"
    failed --> delivered : "管理员手动触发 redeliver 返回 2xx"
    failed --> failed : "管理员手动触发 redeliver 仍非 2xx"
```

- **6 次投递指数退避时间表**（`MaxDeliveryAttempts = 6`：1 次即时异步首投 + 5 次数据库租约定时重试，每次叠加 `±10%` 随机抖动防惊群）：
  - `Attempt 1`：事件事务提交后 `< 50 ms` 异步投递；
  - `Attempt 2..6`（Retry 1..5）：失败后依次间隔 `+ 1 min`、`+ 5 min`、`+ 15 min`、`+ 60 min`、`+ 4 h`（耗尽后置 `status = 'failed', next_retry_at_ms = 0`）。

---

### 3.5 事格 6 态 ↔ 序格 7 态双向映射与「7 态合法最短路径跳板」

#### 3.5.1 双系统状态语义双向映射表

| 方向 | 源状态 | 映射目标状态 | 保真与边界修正策略（防语义降级丢失） |
| :---: | :--- | :--- | :--- |
| **入站**<br/>（序格 7 态 → 事格 6 态） | `backlog` | `todo`（首次导入团队公共分诊清单时可选 `triage`） | `pgl_.remote_status` 原样保存 `"backlog"`；若用户未在事格修改状态，绝不反向把 `"backlog"` 误刷为 `"todo"`。 |
| **入站** | `todo` | `todo` | `pgl_.remote_status = "todo"`。 |
| **入站** | `in_progress` | `doing` | `pgl_.remote_status = "in_progress"`。 |
| **入站** | `in_review` | `doing` | 事格不设研发专属评审列（`NG-2`），映射为 `doing` 并在任务卡渲染只读胶囊 **`序格评审中`**（`remote_status = "in_review"`）；若用户在事格仅勾选检查项未显式改状态，不回退序格 `in_review` 状态；若用户在事格勾选完成 `done`，则向序格推进 `in_review -> done`。 |
| **入站** | `blocked` | `blocked` | 同步写入远端 `blockedReasons[tskId]` 至本地阻塞说明。 |
| **入站** | `done` | `done` | 自动置本地 `progress_pct = 100` 及 `completed_at_ms`。 |
| **入站** | `cancelled` | `cancelled` | 本地任务归入已取消归档态。 |
| **出站**<br/>（事格 6 态 → 序格 7 态） | `triage` | *不触发状态回写* | 处于待分诊收件箱的任务尚未进入正式执行承诺，直至分诊流转为 `todo/doing/...` 后才回写序格。 |
| **出站** | `todo` | `todo` | 若 `remote_status == "backlog"` 且本次仅修改非状态属性，保持 `backlog`；若用户显式从 `doing/done/blocked` 退回 `todo`，则回写序格 `todo`。 |
| **出站** | `doing` | `in_progress` | 若 `remote_status == "in_review"` 且用户显式将 `done/blocked` 改回 `doing`，回写 `in_progress`。 |
| **出站** | `blocked` | `blocked` | 附带用户在事格填写的 `blockedReason`（缺省填充 `"执行者在事格标记阻塞"`）。 |
| **出站** | `done` | `done` | 序格侧自动将 `progressPct` 置 `100` 并记录 `actualEndSlot`。 |
| **出站** | `cancelled` | `cancelled` | 遇远端当前为 `done` 时，自动走两跳跳板（见下表）。 |

#### 3.5.2 序格 7 态状态机精确合法最短路径跳板矩阵（100% 匹配序格 `repo_internal.go` L1009–1028）

根据对 `序格 PhaseGrid` 真实源码 `applyLeafTaskStatusTransitionWithOverrides` 的逐行核查，序格禁止 `blocked -> done`、`blocked -> backlog`、`backlog -> blocked`、`backlog -> in_review`、`todo -> in_review`、`done -> cancelled`、`done -> blocked`、`cancelled -> done` 单步直跳。事格 `internal/service/bridge/pathfinder.go` 内置编译期静态验证的 **7×7 最短合法跃迁路径表**（最多 **2 跳** 连通任意状态对）：

| 序格当前状态 (`curr`) \ 目标状态 (`target`) | `backlog` | `todo` | `in_progress` | `blocked` | `in_review` | `done` | `cancelled` |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **`backlog`** | `[]` | `[todo]` | `[in_progress]` | **`[todo, blocked]`** (2跳) | **`[in_progress, in_review]`** (2跳) | `[done]` | `[cancelled]` |
| **`todo`** | `[backlog]` | `[]` | `[in_progress]` | `[blocked]` | **`[in_progress, in_review]`** (2跳) | `[done]` | `[cancelled]` |
| **`in_progress`** | `[backlog]` | `[todo]` | `[]` | `[blocked]` | `[in_review]` | `[done]` | `[cancelled]` |
| **`blocked`** | **`[todo, backlog]`** (2跳) | `[todo]` | `[in_progress]` | `[]` | `[in_review]` | **`[in_progress, done]`** (2跳) | `[cancelled]` |
| **`in_review`** | **`[todo, backlog]`** (2跳) | `[todo]` | `[in_progress]` | `[blocked]` | `[]` | `[done]` | `[cancelled]` |
| **`done`** | `[backlog]` | `[todo]` | `[in_progress]` | **`[in_progress, blocked]`** (2跳) | `[in_review]` | `[]` | **`[in_progress, cancelled]`** (2跳) |
| **`cancelled`** | `[backlog]` | `[todo]` | `[in_progress]` | `[blocked]` | `[in_review]` | **`[in_progress, done]`** (2跳) | `[]` |

---

## 4. 数据与存储设计

严格执行 `《03-技术方案》(v1.1.0) §4.2` 双擎零方言漂移规范：
- 所有参与主键、外键、唯一约束及普通索引的列全部采用定长 `VARCHAR(N)`；
- 大文本与 JSON 列在 MySQL 使用 `LONGTEXT NOT NULL`，在 SQLite 使用 `TEXT NOT NULL`，**零字面量 `DEFAULT`**；
- 所有可选本地外键一律 `NULL DEFAULT NULL` + 表级 `FOREIGN KEY`，**严禁在任何带 `ON DELETE/UPDATE CASCADE` 或 `SET NULL` 外键动作的列上定义 `CHECK` 约束**（规避 MySQL 8.0 `ERROR 3823`）；
- 为全部外键列补齐单列/最左前缀索引，彻底消除 SQLite 级联删除/置空时的全表扫描。

### 4.1 字段级 Schema 字典

#### 4.1.1 `tkg_phasegrid_connections`（序格实例连接表 · 前缀 `pgc_`）

| 列名 | MySQL 8.0 类型 | SQLite 类型 | 必填 / 默认 | 约束与索引 | 说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `PRIMARY KEY`, 正则 `^pgc_[0-9a-hjkmnp-tv-z]{20}$` | 连接唯一主键 |
| `tenant_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `FK -> tkg_tenants(id) ON DELETE CASCADE` | 所属租户 `tnt_...` |
| `workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `FK -> tkg_workspaces(id) ON DELETE CASCADE` | 所属事格空间 `wsp_...` |
| `owner_user_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `FK -> tkg_users(id) ON DELETE CASCADE` | 授权创建或过户接替该连接的用户 `usr_...` |
| `scope_visibility` | `VARCHAR(16)` | `VARCHAR(16)` | `NOT NULL DEFAULT 'team'` | `CHECK (scope_visibility IN ('private', 'team'))` | `private` 仅本人可见用；`team` 空间共享项目桥 |
| `name` | `VARCHAR(80)` | `VARCHAR(80)` | `NOT NULL` | 长度 `1..80` | 连接显示名称（如 `"Tokeny 官方序格云"`） |
| `base_url` | `VARCHAR(512)` | `VARCHAR(512)` | `NOT NULL` | 规范化去尾斜杠 `scheme://host[:port]` | 目标序格实例根地址（变更 `host:port` 强制重传 `apiKey`） |
| `remote_workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 序格空间 `wsp_...` | 由 `GET /api/v1/auth/me` 自动发现并绑定的远端空间 ID |
| `remote_workspace_name` | `VARCHAR(120)` | `VARCHAR(120)` | `NOT NULL DEFAULT ''` | — | 远端序格空间名称快照 |
| `remote_actor_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT ''` | 序格用户 `usr_...` | `GET /api/v1/auth/me` 探测到的远端密钥持有人 ID |
| `key_prefix` | `VARCHAR(20)` | `VARCHAR(20)` | `NOT NULL` | 如 `phg_key_a8F2` | 脱敏展示前缀（离职清空旧凭据时置 `""`） |
| `api_key_enc` | `VARCHAR(1024)` | `VARCHAR(1024)` | `NOT NULL` | `v1:<base64(nonce\|\|ct\|\|tag)>` | HKDF+AES-256-GCM 加密的 `phg_key_...` |
| `webhook_secret_enc` | `VARCHAR(1024)` | `VARCHAR(1024)` | `NOT NULL DEFAULT ''` | `v1:<base64>` | 入站 Webhook 32B 随机签名密钥密文 |
| `remote_integration_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT ''` | 序格 `int_...` | 最近注册的项目级集成 ID（全量项目映射存 `project_cursors_json`） |
| `sync_mode` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'polling_active'` | `CHECK (sync_mode IN ('probing','webhook_active','polling_active','degraded_backoff','auth_revoked','disabled'))` | 当前自适应通道状态 |
| `poll_interval_sec` | `INT` | `INTEGER` | `NOT NULL DEFAULT 45` | `CHECK (poll_interval_sec BETWEEN 15 AND 3600)` | 活跃窗口 ETag 条件轮询基准秒数 |
| `project_cursors_json` | `LONGTEXT` | `TEXT` | `NOT NULL` | 无默认值，Go 初始化 `"{}"` | 各导入项目游标字典 `{"prj_...": {"rev": 42, "etag": "...", "status": "active", "remoteIntegId": "int_...", "webhookActive": true, "lastSyncMs": ...}}` |
| `consecutive_failures` | `INT` | `INTEGER` | `NOT NULL DEFAULT 0` | `>= 0` | 连续通信失败计数（`>=3` 进入退避） |
| `last_error_code` | `VARCHAR(64)` | `VARCHAR(64)` | `NOT NULL DEFAULT ''` | — | 最近一次异常码 |
| `last_error_msg` | `VARCHAR(255)` | `VARCHAR(255)` | `NOT NULL DEFAULT ''` | 脱敏摘要 | 最近一次脱敏错误说明 |
| `next_poll_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL DEFAULT 0` | 轮询调度索引列 | 下次到期 ETag 轮询 UTC 毫秒 |
| `last_synced_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL DEFAULT 0` | — | 最近成功同步（含 `304`）时间戳 |
| `created_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | — | 创建时间 |
| `updated_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | — | 更新时间 |

#### 4.1.2 `tkg_phasegrid_task_links`（序格叶任务映射与防回环账本表 · 前缀 `pgl_`）

| 列名 | MySQL 8.0 类型 | SQLite 类型 | 必填 / 默认 | 约束与索引 | 说明 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `PRIMARY KEY`, `^pgl_...` | 映射记录主键 |
| `tenant_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `FK -> tkg_tenants(id) ON DELETE CASCADE` | 租户 ID |
| `workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `FK -> tkg_workspaces(id) ON DELETE CASCADE` | 事格空间 ID |
| `connection_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `FK -> tkg_phasegrid_connections(id) ON DELETE CASCADE` | 归属连接 `pgc_...` |
| `local_task_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `UNIQUE (tenant_id, local_task_id)`, `FK -> tkg_tasks(id) ON DELETE CASCADE` | 1:1 绑定的事格本地任务 `tki_...` |
| `remote_project_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 复合唯一键 | 序格项目 `prj_...` |
| `remote_project_code` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT ''` | — | 序格项目代号（如 `"PAY-V2"`） |
| `remote_project_name` | `VARCHAR(120)` | `VARCHAR(120)` | `NOT NULL DEFAULT ''` | — | 序格项目名称 |
| `remote_task_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | `UNIQUE (tenant_id, connection_id, remote_project_id, remote_task_id)` | 序格叶任务 `tsk_...` |
| `remote_wbs_code` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT ''` | 如 `"1.3.2"` | 只读 WBS 编码投影 |
| `remote_wbs_breadcrumb` | `LONGTEXT` | `TEXT` | `NOT NULL` | 无默认值，Go 初始化 `""` | 只读父级 WBS 面包屑路径 |
| `remote_status` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'todo'` | 序格 7 态枚举 | 远端最近一次已知的真实 7 态（保留 `backlog / in_review`） |
| `remote_progress_pct` | `INT` | `INTEGER` | `NOT NULL DEFAULT 0` | `CHECK (remote_progress_pct BETWEEN 0 AND 100)` | 远端最近已知进度百分比 |
| `remote_start_slot` | `INT` | `INTEGER` | `NOT NULL DEFAULT 0` | 半天槽序号（左闭） | 序格计划开始半天槽（只读投影） |
| `remote_end_slot` | `INT` | `INTEGER` | `NOT NULL DEFAULT 0` | 半天槽序号（右开） | 序格计划结束半天槽（右开上界，实际末槽为 `end_slot - 1`） |
| `remote_duration_half_days` | `INT` | `INTEGER` | `NOT NULL DEFAULT 2` | `>= 0` | 序格工期（半天数） |
| `remote_alloc_pct` | `INT` | `INTEGER` | `NOT NULL DEFAULT 100` | `0..100` | 序格分配投入百分比 |
| `remote_is_critical` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 0` | `CHECK (remote_is_critical IN (0, 1))` | 序格 CPM 关键路径标志 |
| `remote_is_summary` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 0` | `CHECK (remote_is_summary IN (0, 1))` | 远端当前是否汇总任务（`1` 则强制冻结只读） |
| `sync_state` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'active'` | 严格对齐《03》§4.1 6 枚举 | 同步状态机当前状态 |
| `last_known_remote_rev` | `BIGINT` | `BIGINT` | `NOT NULL DEFAULT 0` | `>= 0` | 最近一次入站或回写确认的序格项目 `rev` |
| `last_pushed_remote_rev` | `BIGINT` | `BIGINT` | `NOT NULL DEFAULT 0` | 防回环水位 | 本桥最近一次出站 PATCH 成功后序格返回的 `MutationDelta.NewRev` |
| `last_pushed_digest_sha256` | `VARCHAR(64)` | `VARCHAR(64)` | `NOT NULL DEFAULT ''` | 64 位小写 hex | 最近一次出站回写的规范化字段 SHA-256 摘要 |
| `last_pushed_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL DEFAULT 0` | — | 最近出站成功时间戳 |
| `pending_push_dirty` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 0` | `CHECK (pending_push_dirty IN (0, 1))` | 本地是否有待发往序格的受控变更（Outbox 持久化位） |
| `base_state_json` | `LONGTEXT` | `TEXT` | `NOT NULL` | 无默认值 | 双端最近一次一致对齐时的 3-Way Merge 共同基线 JSON |
| `created_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | — | 创建时间 |
| `updated_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | — | 更新时间 |

#### 4.1.3 `tkg_sync_conflicts`（前缀 `scf_`）、`tkg_webhooks`（前缀 `wbh_`）与 `tkg_webhook_deliveries`（前缀 `whd_`）

- **`tkg_sync_conflicts`**：`id` (`scf_...`), `tenant_id`, `workspace_id`, `link_id`, `local_task_id`, `remote_rev`, `conflict_fields_csv` (`VARCHAR(128)`), `base_state_json` (`LONGTEXT/TEXT`), `local_patch_json` (`LONGTEXT/TEXT`), `remote_state_json` (`LONGTEXT/TEXT`), `resolution_status` (`pending | keep_local | keep_remote | manual_merged`), `resolved_by_user_id` (`VARCHAR(32) NULL DEFAULT NULL`), `resolved_at_ms` (`BIGINT NULL DEFAULT NULL`), `created_at_ms`, `updated_at_ms`。
- **`tkg_webhooks`**：`id` (`wbh_...`), `tenant_id`, `workspace_id`, `created_by_user_id`, `name` (`VARCHAR(80)`), `target_url` (`VARCHAR(512)`), `secret_enc` (`VARCHAR(1024)`), `has_secret` (`TINYINT`), `events_json` (`LONGTEXT/TEXT`), `enabled` (`TINYINT`), `consecutive_failures` (`INT`), `created_at_ms`, `updated_at_ms`。
- **`tkg_webhook_deliveries`**：`id` (`whd_...`), `tenant_id`, `workspace_id`, `webhook_id`, `event_type` (`VARCHAR(64)`), `payload_json` (`LONGTEXT/TEXT`), `status` (`VARCHAR(16)` `pending | delivered | failed`), `attempt_count` (`INT`), `next_retry_at_ms` (`BIGINT`), `http_status` (`INT`), `duration_ms` (`INT`), `response_snippet` (`VARCHAR(500)`), `last_error` (`VARCHAR(500)`), `created_at_ms`, `updated_at_ms`。

---

### 4.2 双擎零方言漂移完整建表 DDL

#### 4.2.1 MySQL 8.0 生产标准 DDL（`ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`）

```sql
CREATE TABLE IF NOT EXISTS tkg_phasegrid_connections (
    id                      VARCHAR(32)   NOT NULL,
    tenant_id               VARCHAR(32)   NOT NULL,
    workspace_id            VARCHAR(32)   NOT NULL,
    owner_user_id           VARCHAR(32)   NOT NULL,
    scope_visibility        VARCHAR(16)   NOT NULL DEFAULT 'team',
    name                    VARCHAR(80)   NOT NULL,
    base_url                VARCHAR(512)  NOT NULL,
    remote_workspace_id     VARCHAR(32)   NOT NULL,
    remote_workspace_name   VARCHAR(120)  NOT NULL DEFAULT '',
    remote_actor_id         VARCHAR(32)   NOT NULL DEFAULT '',
    key_prefix              VARCHAR(20)   NOT NULL,
    api_key_enc             VARCHAR(1024) NOT NULL,
    webhook_secret_enc      VARCHAR(1024) NOT NULL DEFAULT '',
    remote_integration_id   VARCHAR(32)   NOT NULL DEFAULT '',
    sync_mode               VARCHAR(32)   NOT NULL DEFAULT 'polling_active',
    poll_interval_sec       INT           NOT NULL DEFAULT 45,
    project_cursors_json    LONGTEXT      NOT NULL,
    consecutive_failures    INT           NOT NULL DEFAULT 0,
    last_error_code         VARCHAR(64)   NOT NULL DEFAULT '',
    last_error_msg          VARCHAR(255)  NOT NULL DEFAULT '',
    next_poll_at_ms         BIGINT        NOT NULL DEFAULT 0,
    last_synced_at_ms       BIGINT        NOT NULL DEFAULT 0,
    created_at_ms           BIGINT        NOT NULL,
    updated_at_ms           BIGINT        NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tkg_pgc_tenant_ws (tenant_id, workspace_id, scope_visibility),
    KEY idx_tkg_pgc_poll_due (sync_mode, next_poll_at_ms),
    KEY idx_tkg_pgc_ws_fk (workspace_id),
    KEY idx_tkg_pgc_owner_fk (owner_user_id),
    CONSTRAINT chk_tkg_pgc_vis CHECK (scope_visibility IN ('private', 'team')),
    CONSTRAINT chk_tkg_pgc_mode CHECK (sync_mode IN ('probing', 'webhook_active', 'polling_active', 'degraded_backoff', 'auth_revoked', 'disabled')),
    CONSTRAINT chk_tkg_pgc_poll CHECK (poll_interval_sec BETWEEN 15 AND 3600),
    CONSTRAINT fk_tkg_pgc_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_pgc_workspace FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_pgc_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS tkg_phasegrid_task_links (
    id                          VARCHAR(32)  NOT NULL,
    tenant_id                   VARCHAR(32)  NOT NULL,
    workspace_id                VARCHAR(32)  NOT NULL,
    connection_id               VARCHAR(32)  NOT NULL,
    local_task_id               VARCHAR(32)  NOT NULL,
    remote_project_id           VARCHAR(32)  NOT NULL,
    remote_project_code         VARCHAR(32)  NOT NULL DEFAULT '',
    remote_project_name         VARCHAR(120) NOT NULL DEFAULT '',
    remote_task_id              VARCHAR(32)  NOT NULL,
    remote_wbs_code             VARCHAR(32)  NOT NULL DEFAULT '',
    remote_wbs_breadcrumb       LONGTEXT     NOT NULL,
    remote_status               VARCHAR(32)  NOT NULL DEFAULT 'todo',
    remote_progress_pct         INT          NOT NULL DEFAULT 0,
    remote_start_slot           INT          NOT NULL DEFAULT 0,
    remote_end_slot             INT          NOT NULL DEFAULT 0,
    remote_duration_half_days   INT          NOT NULL DEFAULT 2,
    remote_alloc_pct            INT          NOT NULL DEFAULT 100,
    remote_is_critical          TINYINT      NOT NULL DEFAULT 0,
    remote_is_summary           TINYINT      NOT NULL DEFAULT 0,
    sync_state                  VARCHAR(32)  NOT NULL DEFAULT 'active',
    last_known_remote_rev       BIGINT       NOT NULL DEFAULT 0,
    last_pushed_remote_rev      BIGINT       NOT NULL DEFAULT 0,
    last_pushed_digest_sha256   VARCHAR(64)  NOT NULL DEFAULT '',
    last_pushed_at_ms           BIGINT       NOT NULL DEFAULT 0,
    pending_push_dirty          TINYINT      NOT NULL DEFAULT 0,
    base_state_json             LONGTEXT     NOT NULL,
    created_at_ms               BIGINT       NOT NULL,
    updated_at_ms               BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_tkg_pgl_local_task (tenant_id, local_task_id),
    UNIQUE KEY uk_tkg_pgl_remote_leaf (tenant_id, connection_id, remote_project_id, remote_task_id),
    KEY idx_tkg_pgl_conn_prj (tenant_id, connection_id, remote_project_id),
    KEY idx_tkg_pgl_outbox_dirty (tenant_id, sync_state, pending_push_dirty, updated_at_ms),
    KEY idx_tkg_pgl_ws_fk (workspace_id),
    KEY idx_tkg_pgl_conn_fk (connection_id),
    KEY idx_tkg_pgl_task_fk (local_task_id),
    CONSTRAINT chk_tkg_pgl_pct CHECK (remote_progress_pct BETWEEN 0 AND 100),
    CONSTRAINT chk_tkg_pgl_crit CHECK (remote_is_critical IN (0, 1)),
    CONSTRAINT chk_tkg_pgl_sum CHECK (remote_is_summary IN (0, 1)),
    CONSTRAINT chk_tkg_pgl_dirty CHECK (pending_push_dirty IN (0, 1)),
    CONSTRAINT chk_tkg_pgl_state CHECK (sync_state IN ('active', 'remote_summary_readonly', 'remote_project_readonly', 'remote_deleted', 'conflict_pending', 'auth_error')),
    CONSTRAINT fk_tkg_pgl_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_pgl_workspace FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_pgl_conn FOREIGN KEY (connection_id) REFERENCES tkg_phasegrid_connections (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_pgl_task FOREIGN KEY (local_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS tkg_sync_conflicts (
    id                  VARCHAR(32)  NOT NULL,
    tenant_id           VARCHAR(32)  NOT NULL,
    workspace_id        VARCHAR(32)  NOT NULL,
    link_id             VARCHAR(32)  NOT NULL,
    local_task_id       VARCHAR(32)  NOT NULL,
    remote_rev          BIGINT       NOT NULL,
    conflict_fields_csv VARCHAR(128) NOT NULL,
    base_state_json     LONGTEXT     NOT NULL,
    local_patch_json    LONGTEXT     NOT NULL,
    remote_state_json   LONGTEXT     NOT NULL,
    resolution_status   VARCHAR(32)  NOT NULL DEFAULT 'pending',
    resolved_by_user_id VARCHAR(32)  NULL DEFAULT NULL,
    resolved_at_ms      BIGINT       NULL DEFAULT NULL,
    created_at_ms       BIGINT       NOT NULL,
    updated_at_ms       BIGINT       NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tkg_scf_ws_status (tenant_id, workspace_id, resolution_status, created_at_ms),
    KEY idx_tkg_scf_link (tenant_id, link_id, resolution_status),
    KEY idx_tkg_scf_ws_fk (workspace_id),
    KEY idx_tkg_scf_link_fk (link_id),
    KEY idx_tkg_scf_task_fk (local_task_id),
    KEY idx_tkg_scf_resolver_fk (resolved_by_user_id),
    CONSTRAINT chk_tkg_scf_status CHECK (resolution_status IN ('pending', 'keep_local', 'keep_remote', 'manual_merged')),
    CONSTRAINT fk_tkg_scf_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_scf_workspace FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_scf_link FOREIGN KEY (link_id) REFERENCES tkg_phasegrid_task_links (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_scf_task FOREIGN KEY (local_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_scf_resolver FOREIGN KEY (resolved_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS tkg_webhooks (
    id                   VARCHAR(32)   NOT NULL,
    tenant_id            VARCHAR(32)   NOT NULL,
    workspace_id         VARCHAR(32)   NOT NULL,
    created_by_user_id   VARCHAR(32)   NOT NULL,
    name                 VARCHAR(80)   NOT NULL,
    target_url           VARCHAR(512)  NOT NULL,
    secret_enc           VARCHAR(1024) NOT NULL DEFAULT '',
    has_secret           TINYINT       NOT NULL DEFAULT 0,
    events_json          LONGTEXT      NOT NULL,
    enabled              TINYINT       NOT NULL DEFAULT 1,
    consecutive_failures INT           NOT NULL DEFAULT 0,
    created_at_ms        BIGINT        NOT NULL,
    updated_at_ms        BIGINT        NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tkg_wbh_ws_enabled (tenant_id, workspace_id, enabled),
    KEY idx_tkg_wbh_ws_fk (workspace_id),
    KEY idx_tkg_wbh_creator_fk (created_by_user_id),
    CONSTRAINT chk_tkg_wbh_secret CHECK (has_secret IN (0, 1)),
    CONSTRAINT chk_tkg_wbh_enabled CHECK (enabled IN (0, 1)),
    CONSTRAINT fk_tkg_wbh_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_wbh_workspace FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_wbh_creator FOREIGN KEY (created_by_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

CREATE TABLE IF NOT EXISTS tkg_webhook_deliveries (
    id               VARCHAR(32)  NOT NULL,
    tenant_id        VARCHAR(32)  NOT NULL,
    workspace_id     VARCHAR(32)  NOT NULL,
    webhook_id       VARCHAR(32)  NOT NULL,
    event_type       VARCHAR(64)  NOT NULL,
    payload_json     LONGTEXT     NOT NULL,
    status           VARCHAR(16)  NOT NULL DEFAULT 'pending',
    attempt_count    INT          NOT NULL DEFAULT 0,
    next_retry_at_ms BIGINT       NOT NULL DEFAULT 0,
    http_status      INT          NOT NULL DEFAULT 0,
    duration_ms      INT          NOT NULL DEFAULT 0,
    response_snippet VARCHAR(500) NOT NULL DEFAULT '',
    last_error       VARCHAR(500) NOT NULL DEFAULT '',
    created_at_ms    BIGINT       NOT NULL,
    updated_at_ms    BIGINT       NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tkg_whd_webhook_time (tenant_id, webhook_id, created_at_ms),
    KEY idx_tkg_whd_retry_scan (status, next_retry_at_ms),
    KEY idx_tkg_whd_ws_fk (workspace_id),
    KEY idx_tkg_whd_webhook_fk (webhook_id),
    CONSTRAINT chk_tkg_whd_status CHECK (status IN ('pending', 'delivered', 'failed')),
    CONSTRAINT fk_tkg_whd_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_whd_workspace FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_whd_webhook FOREIGN KEY (webhook_id) REFERENCES tkg_webhooks (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

#### 4.2.2 SQLite WAL 等价 DDL 与单列外键左前缀索引规范

SQLite 迁移脚本与上述 MySQL DDL 保持 **100% 列名、定长约束、`CHECK` 约束与 `fk_*_tenant` 等外键级联同构**（仅将 `LONGTEXT NOT NULL` 替换为 `TEXT NOT NULL`，移除表尾 `ENGINE=...` 并将表内 `KEY` 转为独立 `CREATE INDEX IF NOT EXISTS`），且显式包含全部单列外键左前缀索引防止 `ON DELETE CASCADE / SET NULL` 引发全表锁表扫描：

```sql
CREATE INDEX IF NOT EXISTS idx_tkg_pgc_tenant_ws ON tkg_phasegrid_connections (tenant_id, workspace_id, scope_visibility);
CREATE INDEX IF NOT EXISTS idx_tkg_pgc_poll_due  ON tkg_phasegrid_connections (sync_mode, next_poll_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_pgc_ws_fk     ON tkg_phasegrid_connections (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_pgc_owner_fk  ON tkg_phasegrid_connections (owner_user_id);

CREATE INDEX IF NOT EXISTS idx_tkg_pgl_conn_prj     ON tkg_phasegrid_task_links (tenant_id, connection_id, remote_project_id);
CREATE INDEX IF NOT EXISTS idx_tkg_pgl_outbox_dirty ON tkg_phasegrid_task_links (tenant_id, sync_state, pending_push_dirty, updated_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_pgl_ws_fk        ON tkg_phasegrid_task_links (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_pgl_conn_fk      ON tkg_phasegrid_task_links (connection_id);
CREATE INDEX IF NOT EXISTS idx_tkg_pgl_task_fk      ON tkg_phasegrid_task_links (local_task_id);

CREATE INDEX IF NOT EXISTS idx_tkg_scf_ws_status   ON tkg_sync_conflicts (tenant_id, workspace_id, resolution_status, created_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_scf_link        ON tkg_sync_conflicts (tenant_id, link_id, resolution_status);
CREATE INDEX IF NOT EXISTS idx_tkg_scf_ws_fk       ON tkg_sync_conflicts (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_scf_link_fk     ON tkg_sync_conflicts (link_id);
CREATE INDEX IF NOT EXISTS idx_tkg_scf_task_fk     ON tkg_sync_conflicts (local_task_id);
CREATE INDEX IF NOT EXISTS idx_tkg_scf_resolver_fk ON tkg_sync_conflicts (resolved_by_user_id);

CREATE INDEX IF NOT EXISTS idx_tkg_wbh_ws_enabled ON tkg_webhooks (tenant_id, workspace_id, enabled);
CREATE INDEX IF NOT EXISTS idx_tkg_wbh_ws_fk      ON tkg_webhooks (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_wbh_creator_fk ON tkg_webhooks (created_by_user_id);

CREATE INDEX IF NOT EXISTS idx_tkg_whd_webhook_time ON tkg_webhook_deliveries (tenant_id, webhook_id, created_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_whd_retry_scan   ON tkg_webhook_deliveries (status, next_retry_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_whd_ws_fk        ON tkg_webhook_deliveries (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_whd_webhook_fk   ON tkg_webhook_deliveries (webhook_id);
```

### 4.3 密钥派生、4 参 `INNER JOIN` 私密隔离守卫、已验签防重放环与清理租约

1. **双域隔离 HKDF + AES-256-GCM 凭据加密**：
   - 序格 API Key 加密密钥：`K_phg = HKDF-SHA256(ikm=TKG_MASTER_KEY, salt=[]byte(tenantID), info=[]byte("tkg:bridge:phg-api-key:v1"), len=32)`；
   - Webhook Secret 加密密钥：`K_wbh = HKDF-SHA256(ikm=TKG_MASTER_KEY, salt=[]byte(tenantID), info=[]byte("tkg:bridge:webhook-secret:v1"), len=32)`；
   - 密文格式：`"v1:" + base64.RawStdEncoding.EncodeToString(nonce_12B || gcm.Seal(plaintext, aad=[]byte(tenantID+":"+recordID)))`（绑定 `tenantID:recordID` 作为 AEAD Additional Authenticated Data，物理阻断跨行密文剪切借壳解密）。
2. **链接与冲突表强制 `INNER JOIN` 双层 4 参 `visibilityGuardSQL`**：
   所有由前端会话或 API Key 触发的对 `tkg_phasegrid_task_links` (`pgl`) 与 `tkg_sync_conflicts` (`scf`) 的读取与变更 SQL，**严禁单表裸查**，强制 `INNER JOIN tkg_tasks t` 与 `tkg_phasegrid_connections pgc` 同时校验任务私密锁与个人连接私密锁：
   ```sql
   INNER JOIN tkg_tasks t
     ON t.tenant_id = pgl.tenant_id AND t.id = pgl.local_task_id
   INNER JOIN tkg_phasegrid_connections pgc
     ON pgc.tenant_id = pgl.tenant_id AND pgc.id = pgl.connection_id
   WHERE pgl.tenant_id = ?
     AND pgl.workspace_id = ?
     AND (t.visibility = 'team' OR (t.visibility = 'private' AND t.owner_user_id = ? AND ? = 1))
     AND (pgc.scope_visibility = 'team' OR (pgc.scope_visibility = 'private' AND pgc.owner_user_id = ? AND ? = 1))
   ```
   绑定参数：`rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(), rc.ActorID, rc.AllowPrivateInt()`。
3. **入站 Webhook 已验签 `connID:signatureHex` 内存 LRU 防重放环**：
   - **修复未签名 `deliveryID` 投毒缺陷**：防重放键绝不采用未纳入 HMAC 签名的请求头 `X-PhaseGrid-Delivery`（否则攻击者可伪造相同 `deliveryID` 垃圾包在验签前或绕过边界污染缓存），而是**仅在 `hmac.Equal` 验签通过后，以 `connID + ":" + signatureHex`（即 `X-PhaseGrid-Signature` 剥离 `sha256=` 后的 64 位小写 hex）作为唯一幂等键**写入容量 `4,096`、TTL `600s` 的环形 LRU（常驻内存 `< 360 KB`）。
4. **投递历史滚动清理租约**：
   - 后台任务经 `ports.LeaseCoordinator.AcquireOrRenew(ctx, "bridge.prune_deliveries", holderID, 300_000)` 每 6 小时抢占一次：先经 `s.db.ReadExec(ctx)` 探路确认存在过期行再获取写锁，清理 `created_at_ms < now - 14d` 或单 `webhook_id` 超出最近 `500` 条的 `tkg_webhook_deliveries` 记录。

---

## 5. 接口与协议设计

所有 REST 接口统一包裹 `《03-技术方案》§4.4` 冻结信封 `{"ok": true, "requestId": "req_...", "data": ...}`。

### 5.1 序格双向桥管理与协同 REST API

#### 5.1.0 全部 REST 端点风险分级、空间角色与 `AllowedScopes` 权限矩阵

| 方法与路径 | 风险分级 | 最低空间角色 | 所需 `AllowedScopes`（API Key 调用时取交集） | 主体限制与说明 |
| :--- | :---: | :---: | :---: | :--- |
| `GET .../bridge/phasegrid/connections` | `L0` | `viewer+` | `task:read` | 返回空间 `team` 连接 +（当 `AllowPrivateVault` 时）本人 `private` 连接 |
| `POST .../bridge/phasegrid/connections` (`scopeVisibility="team"`) | `L2` | `admin+` | `bridge:manage` | 创建空间级共享序格桥，调 `/auth/me` 自动发现空间 |
| `POST .../bridge/phasegrid/connections` (`scopeVisibility="private"`) | `L1` | `member+` | `task:write` | 成员为本人创建个人级私密序格连接 |
| `PATCH .../bridge/phasegrid/connections/{connId}` | `L2` / `L1` | `team`:`admin+` / `private`:本人 | `team`:`bridge:manage` / `private`:`task:write` | **变更 `baseUrl` 的 `host:port` 时强制要求重传明文 `apiKey`** |
| `DELETE .../bridge/phasegrid/connections/{connId}` | **`L3`** | `team`:`admin+` / `private`:本人 | `team`:`bridge:manage` / `private`:`task:write` | **仅限 `user_session` + `X-TaskGrid-Confirm-Token`** |
| `GET .../connections/{connId}/discover` | `L0` | `viewer+` | `task:read` | 首次发现向导：调序格 `/projects` + `/my-tasks` |
| `POST .../connections/{connId}/import` | `L2` | `member+` | `task:write` | 导入所选叶任务 + 以非空 `ProjectID` 尝试注册项目级 Webhook |
| `POST .../connections/{connId}/sync` | `L0` | `member+` | `task:read` | 手动触发一次 `If-None-Match` ETag 增量同步 |
| `POST .../tasks/{taskId}/phasegrid/reschedule-preview` (`commit=false`) | `L0` | `viewer+` | `task:read` | 向序格发 JSON `"dryRun": true` 计算项目与下游滑移预览 |
| `POST .../tasks/{taskId}/phasegrid/reschedule-preview` (`commit=true`) | `L2` | `member+` | `task:write` | **仅限 `user_session`**，正式向序格提交改期 |
| `GET .../bridge/phasegrid/conflicts` | `L0` | `viewer+` | `task:read` | 经 4 参 `INNER JOIN` 私密守卫列出待裁决三路冲突 |
| `POST .../bridge/phasegrid/conflicts/{conflictId}/resolve` | `L1` | `member+` | `task:write` | 一键裁决冲突（`keep_local / keep_remote / manual_merged`） |
| `POST .../bridge/phasegrid/timesheets/push` | `L2` | `member+` | `task:write` | **仅限 `user_session`**，前置查已有工时后推送序格 `D09` 草稿 |
| `GET/POST/PATCH/DELETE .../webhooks` 及 `/test`, `/deliveries`, `/redeliver` | `L2` | `admin+` | `bridge:manage` | 空间出站 Webhook 管理（变更 `targetUrl` 的 `host` 强制重传 `secret`） |

#### 5.1.1 建立/更新序格连接与零侵入空间自动发现
- **签名**：`POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections` & `PATCH .../connections/{connId}`
- **零改序格源码的一键跳转签发与自动空间发现交互流（严守 `R5`）**：
  1. 前端「联通序格 PhaseGrid」弹窗默认预填目标序格地址（`cloud` 模式默认 `https://phasegrid.tokeny-ai.com`），提供 **「前往序格签发 API 密钥 ↗」** 按钮在新标签页打开 `<baseUrl>/workspace` 密钥设置面板，并清晰展示最小权限勾选建议：
     - **项目经理 / 负责人（自动开启秒级 Webhook）**：`["project:read", "project:write", "task:read", "task:write", "timesheet:write"]`；
     - **一线项目成员（自动启用零开销 ETag 同步）**：`["project:read", "task:read", "task:write", "timesheet:write"]`；
  2. 用户粘贴 `phg_key_...` 后（`remoteWorkspaceId` 为可选字段），事格后端调用序格现网原生 `GET /api/v1/auth/me`——直接从返回的会话结构中自动提取该密钥可见的远端工作空间列表 `Workspaces`（若仅 1 个空间自动绑定，若有多个空间且未指定 `remoteWorkspaceId` 则返回 `availableWorkspaces` 下拉列表供一键点选，全程免手抄 `wsp_...` ID！）。
- **变更 `baseUrl` Host 强制重输密钥铁律**：在 `PATCH .../connections/{connId}` 中，若新 `baseUrl` 规范化后的 `scheme + host + port` 与库内原 `base_url` 不同，请求体**必须同时提供非空的新明文 `apiKey`**，否则立即拒绝返回 `422 TKG_BRIDGE_CREDENTIAL_REENTRY_REQUIRED`，严防篡改地址将存量解密密钥发往攻击者蜜罐。
- **请求与响应示例（HTTP `201 Created`，初始建立为 `polling_active`）**：
```json
// Request (remoteWorkspaceId 可省略自动发现)
{
  "name": "Tokeny 官方序格云 - 研发中心",
  "scopeVisibility": "team",
  "baseUrl": "https://phasegrid.tokeny-ai.com",
  "apiKey": "phg_key_9fK3mP8xQ2vL7nR4wY6zB1cD5gH0jS3u"
}

// Response (201 Created)
{
  "ok": true,
  "requestId": "req_8a91c2f4019b3e11",
  "data": {
    "connection": {
      "id": "pgc_01j9z0a1b2c3d4e5f6g7",
      "name": "Tokeny 官方序格云 - 研发中心",
      "scopeVisibility": "team",
      "baseUrl": "https://phasegrid.tokeny-ai.com",
      "remoteWorkspaceId": "wsp_01j8x9k2m4n6p8q0r2s4",
      "remoteWorkspaceName": "产品研发大空间",
      "remoteActorId": "usr_01j8x111222333444555",
      "keyPrefix": "phg_key_9fK3",
      "syncMode": "polling_active",
      "pollIntervalSec": 45
    },
    "availableProjects": [
      {"id": "prj_01j8xprj000000000001", "code": "PAY-V2", "name": "支付网关二期重构", "status": "active"}
    ]
  }
}
```

#### 5.1.2 首次任务发现向导（唯一允许调用序格 `/my-tasks` 的入口）
- **签名**：`GET /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}/discover?scope=mine`
- **说明**：并发请求序格 `GET /api/v1/workspaces/{remoteWsId}/projects` 与 `GET /api/v1/workspaces/{remoteWsId}/my-tasks?scope=mine|workspace`，标注已绑定叶任务（`alreadyLinked: true`）。**严禁后台增量同步器调用此接口！**

#### 5.1.3 绑定导入叶任务、初始化 `CompactSnapshot` 基线与项目级 Webhook 自适应激活
- **签名**：`POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}/import`
- **请求体**：
```json
{
  "targetListId": "lst_01j9z0list0000000001",
  "visibility": "team",
  "selections": [
    {
      "remoteProjectId": "prj_01j8xprj000000000001",
      "importMode": "assigned_to_me",
      "explicitRemoteTaskIds": ["tsk_01j8xtsk000000000011", "tsk_01j8xtsk000000000012"]
    }
  ]
}
```
- **服务端执行契约**：
  1. 对每个选中的非空 `remoteProjectId`，先调用 `GET /api/v1/projects/{prjId}/snapshot?includeBaseline=none` 拉取完整列式快照并校验过滤跳过 `isSummary == 1` 的汇总父节点；
  2. 若事格实例具备公网 HTTPS（或白名单允许）回调地址且该项目尚未注册 Webhook，传入**非空 `ProjectID: remoteProjectId`** 调用序格 `POST /api/v1/workspaces/{remoteWsId}/integrations`：
     - 返回 `201 Created`：保存 `cursors[prjId].remoteIntegId = integ.ID, webhookActive = true`，并将连接升级为 `sync_mode = "webhook_active"`；
     - 返回 `403 PHG_AUTH_FORBIDDEN`（普通 `member` 无 `project:write`）：**零报错阻断**，置 `cursors[prjId].webhookActive = false`，在响应 `downgradeNotice` 返回温和提示并保持该项目 `30s~60s` ETag 条件轮询；
  3. 在 `s.db.RunInTx` 单事务内调用 `ports.TaskStore.ApplyPhaseGridInboundTx` 创建/关联本地任务（强制 `mutation_origin = 'remote_phasegrid'`），写入 `tkg_phasegrid_task_links` 与 `project_cursors_json`。

#### 5.1.4 手动立即增量同步
- **签名**：`POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}/sync`
- **响应体**：`{"projectsChecked": 3, "notModified304": 2, "tasksUpdated": 4, "conflictsCreated": 0, "readonlyFrozen": 0}`。

#### 5.1.5 申请序格改期影响预览（对齐序格 JSON Body `"dryRun": true` + 事格差值精算）
- **签名**：`POST /api/v1/workspaces/{workspaceId}/tasks/{taskId}/phasegrid/reschedule-preview`
- **真实序格协议对齐（源自序格 `httpserver/server.go` L1567–1600）**：
  序格 `POST /api/v1/projects/{projectId}/tasks/{taskId}/reschedule` **不读取任何 URL Query 参数，仅从 JSON Body 读取 `{"baseRev", "constraintStartSlot", "durationHalfDays", "dryRun": true}`** 且返回标准 `project.MutationDelta`。
  因此事格执行流程为：
  1. 先读取或按 ETag 刷新一次该项目的 `CompactSnapshot`，记录改期前基准 `prevProjectEndSlot = snap.Project.CalcEndSlot` 及各叶任务原 `(startSlot, endSlot)`；
  2. 将 `proposedStartDate + proposedStartHalf` 换算为序格半天槽 `constraintStartSlot`，向序格 `POST /api/v1/projects/{remotePrjId}/tasks/{remoteTaskId}/reschedule` 发送 JSON Body `{"baseRev": snap.Project.Rev, "constraintStartSlot": slot, "durationHalfDays": dur, "dryRun": !commit}`（当 `commit == true` 时强制校验 `rc.PrincipalType == "user_session"`）；
  3. 根据序格返回的 `MutationDelta` 自行精确计算：
     - `projectEndSlipHalfDays = delta.ProjectEndSlot - prevProjectEndSlot`；
     - `affectedDownstreamTaskCount`：`delta.ChangedTasks` 中 `id != remoteTaskId` 且 `isSummary == 0` 且 `(StartSlot != prevStart || EndSlot != prevEnd)` 的下游叶任务数量；
     - `becomesCritical`：`slices.Contains(delta.CriticalTaskIDs, remoteTaskId)`。
- **请求与响应示例**：
```json
// Request
{
  "proposedStartDate": "2026-12-15",
  "proposedStartHalf": "AM",
  "proposedDurationHalfDays": 6,
  "commit": false
}

// Response (200 OK)
{
  "ok": true,
  "requestId": "req_4d82a10f99201c7b",
  "data": {
    "dryRun": true,
    "remoteProjectId": "prj_01j8xprj000000000001",
    "evaluatedRev": 48,
    "projectEndSlipHalfDays": 2,
    "affectedDownstreamTaskCount": 3,
    "becomesCritical": true,
    "deepLinkUrl": "https://phasegrid.tokeny-ai.com/editor?projectId=prj_01j8xprj000000000001&taskId=tsk_01j8xtsk000000000011"
  }
}
```

#### 5.1.6 3-Way Merge 冲突查询与一键裁决恢复
- **列表查询**：`GET /api/v1/workspaces/{workspaceId}/bridge/phasegrid/conflicts?status=pending`（强制 `INNER JOIN` 4 参私密守卫）。
- **一键裁决**：`POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/conflicts/{conflictId}/resolve`（`keep_local | keep_remote | manual_merged`）。

#### 5.1.7 番茄专注流水汇总推送序格 `D09` 工时草稿（前置查已有工时防覆写 + `data.entry.id` 解析）
- **签名**：`POST /api/v1/workspaces/{workspaceId}/bridge/phasegrid/timesheets/push`
- **强制守卫**：必须 `rc.PrincipalType == "user_session"`（拒绝 API Key / MCP 直接代填工时）。
- **对齐序格真实工时契约（源自序格 `httpserver/timesheet.go` L28 & L91–129）**：
  - 序格 `POST /api/v1/workspaces/{remoteWsId}/timesheets/entries` 若传 `upsert: true` 会**整格覆写当日该任务单元格**抹除用户在序格网页已填分钟数，且其响应 `data` 结构为嵌套对象 **`{"entry": {"id": "tse_...", "minutes": 155, "hours": 2.58, "status": "draft"}, "created": true}`**！
  - 因此事格推送协议强制分两步：
    1. **前置读取当日既有工时**：先调用序格 `GET /api/v1/projects/{remotePrjId}/tasks/{remoteTaskId}/timesheet` 提取当前用户 `workDate` 当日已记录的 `existingMinutes`；
    2. **防覆写安全提交**：默认以 **`upsert: false` 独立条目追加** 本次未同步的 `addedMinutes`（或当请求显式指定 `mergeMode: "accumulate_upsert"` 时传 `minutes: existingMinutes + addedMinutes, upsert: true`），解析响应 `data.entry.id`，成功后调用 `ports.FocusPlanner.MarkFocusSyncedToPhaseGrid` 对本次关联的 `focusLogIds` 打标 `synced_timesheet_at_ms` 防重复累加！
- **请求与响应示例**：
```json
// Request
{
  "connectionId": "pgc_01j9z0a1b2c3d4e5f6g7",
  "mergeMode": "append_entry",
  "items": [
    {
      "localTaskId": "tki_01j9z000000000000099",
      "workDate": "2026-12-11",
      "minutes": 95,
      "focusLogIds": ["fcs_01j9zfcs000000000001", "fcs_01j9zfcs000000000002"],
      "note": "[事格专注汇总] 完成支付回调验签与幂等单测"
    }
  ]
}

// Response (200 OK)
{
  "ok": true,
  "requestId": "req_7b11e409a82c5501",
  "data": {
    "results": [
      {
        "localTaskId": "tki_01j9z000000000000099",
        "remoteEntryId": "tse_01j9ztse889900112233",
        "existingMinutes": 60,
        "addedMinutes": 95,
        "totalDayTaskMinutes": 155,
        "hours": 1.58,
        "succeeded": true
      }
    ]
  }
}
```

#### 5.1.8 解绑删除序格连接（`L3` 先本地事务核销 `ConfirmToken`，后最佳努力清理远端）
- **签名**：`DELETE /api/v1/workspaces/{workspaceId}/bridge/phasegrid/connections/{connId}`
- **严格事务时序（根绝未验票先删远端集成与事务内外部网络 I/O）**：
  1. 前置断言 `rc.PrincipalType == "user_session"`，若缺失 `X-TaskGrid-Confirm-Token` 立即返回 `428 Precondition Required`；
  2. **第一步（本地原子写事务 `s.db.RunInTx`）**：
     - 调用 `s.confirm.VerifyAndConsumeL3(txCtx, rc, rawToken, "bridge.delete_connection", connID, crypto.ComputeConfirmParamsHash(map[string]string{"connectionId": connID}))` 单次原子核销确认票据；
     - 读取并解密该连接的 `(baseURL, apiKey, remoteWsID, projectCursors)` 暂存至栈变量；
     - `DELETE FROM tkg_phasegrid_connections WHERE tenant_id = ? AND workspace_id = ? AND id = ?`（级联清理 `pgl_` 与 `scf_`，**本地 `tkg_tasks / checklists / focus_logs` 100% 完整保留**，并同步将关联本地任务的 `has_phasegrid_link` 与 `remote_readonly_state` 复位为 `0 / 'none'`）；
     - 调用 `s.quota.ReleaseInTx(txCtx, rc.TenantID, ports.QuotaPhaseGridConns, 1)` 与 `s.audit.AppendInTx`（作为写事务最后一步）；
  3. **第二步（事务提交后 Best-Effort 远端清理）**：使用 `3s` 超时独立 Context 遍历已注册的 `remoteIntegId` 调用序格 `DELETE /api/v1/workspaces/{remoteWsId}/integrations/{integId}`（远端超时或已删均不回滚本地已完成事务）。

---

### 5.2 序格入站 Webhook 接收网关协议

- **签名**：`POST /api/v1/webhooks/phasegrid/{connId}`（免 Cookie，经 `ports.QuotaGuard.AllowRate("wh_in:"+connID, 120, 40)` 独立限流）
- **验签、已签名防重放与“脏信号触发 Snapshot”六步流**：
  1. `http.MaxBytesReader(w, r.Body, 1<<20)` 限制 Body `≤ 1 MiB` 读取 `rawBody`；
  2. 校验 `X-PhaseGrid-Timestamp` 秒级时间戳满足 `abs(nowSec - tsSec) <= 300`，越界返 `401 TKG_BRIDGE_WEBHOOK_TIMESTAMP_EXPIRED`；
  3. 解密 `pgc_.webhook_secret_enc`，计算 `expectedSig := "sha256=" + hex(HMAC-SHA256(secret, tsSec + "." + string(rawBody)))`，用常量时间 `hmac.Equal` 校验 `X-PhaseGrid-Signature`，不匹配返 `401 TKG_BRIDGE_WEBHOOK_INVALID_SIGNATURE`；
  4. **以已验签的 `connID + ":" + signatureHex` 查询内存 LRU 防重放环**：若 `600s` 窗口内已存在，直接幂等返回 `200 {"ok": true, "deduplicated": true}`；
  5. 若 `X-PhaseGrid-Event == "system.ping"`，立即返回 `200 {"ok": true, "pong": true}`；
  6. 解析 JSON Envelope 提取 `projectId`，非阻塞投递脏信号 `TriggerSnapshotPull(connID, projectID)` 并立即返回 `202 Accepted`（后台走 `Snapshot + If-None-Match` 拉取单调 `rev` 全真值，彻底免疫 Webhook 乱序、丢包或级联“叶升父”漏报）。

---

### 5.3 本系统标准安全出站 Webhook 接口、私密剥离与独立 `safenet` 沙箱

- **管理接口**（空间 `owner | admin` + `bridge:manage` scope）：
  - `GET / POST /api/v1/workspaces/{workspaceId}/webhooks`
  - `PATCH / DELETE /api/v1/workspaces/{workspaceId}/webhooks/{webhookId}`（**若 `PATCH` 修改了 `targetUrl` 的 `scheme + host + port`，且原记录 `has_secret == 1`，强制要求请求体同时重新传入明文 `secret`，否则返 `422 TKG_BRIDGE_CREDENTIAL_REENTRY_REQUIRED`**）
  - `POST .../webhooks/{webhookId}/test` · `GET .../deliveries` · `POST .../deliveries/{deliveryId}/redeliver`
- **双 `safenet.Client` 物理隔离铁律**：
  - 出站 Webhook 专用 `webhookHTTPClient` 在构造 `safenet.Config` 时**强制固定 `AllowedHostPorts: nil`**（即便管理员在 `standalone` 配置了 `TKG_PHASEGRID_ALLOW_HOSTS=127.0.0.1:8092`，出站 Webhook 亦绝不允许借道访问本机或内网序格端口！）。
- **批量事件私密子项硬剥离铁律**：
  - 单实体事件（`tkg.task.*`）：`ev.Visibility != "team"` 直接丢弃，0 字节入库；
  - 混合批量事件（如 **`tkg.timeblock.packed`**）：在入队序列化 `payload_json` 前，**强制遍历批次切片过滤删除一切 `block.Visibility == "private"` 的个人私密时间块**；若过滤后剩余 `team` 时间块数量为 `0`，整条事件直接静默跳过，绝不向外部 Webhook 暴露任何个人日程痕迹！

---

### 5.4 模块暴露内部接口（`internal/platform/ports/bridge.go`）、Action、事件与租约目录

```go
package ports

import (
	"context"
	"taskgrid/internal/platform/reqctx"
)

// ControlledTaskMutation carries in-transaction controlled sync fields from TaskService to BridgeService.
type ControlledTaskMutation struct {
	TenantID       string
	WorkspaceID    string
	LocalTaskID    string
	MutationOrigin string // MUST be 'local_user' or 'local_ai_confirmed' to enqueue outbound push
	NewStatus      string // triage | todo | doing | blocked | done | cancelled
	NewProgressPct int    // 0..100
	BlockedReason  string
}

type TaskLinkBadgeDTO struct {
	LinkID              string `json:"linkId"`
	ConnectionID        string `json:"connectionId"`
	RemoteProjectID     string `json:"remoteProjectId"`
	RemoteProjectCode   string `json:"remoteProjectCode"`
	RemoteProjectName   string `json:"remoteProjectName"`
	RemoteTaskID        string `json:"remoteTaskId"`
	RemoteWBSCode       string `json:"remoteWbsCode"`
	RemoteWBSBreadcrumb string `json:"remoteWbsBreadcrumb"`
	RemoteStatus        string `json:"remoteStatus"`
	RemoteIsCritical    bool   `json:"remoteIsCritical"`
	SyncState           string `json:"syncState"`
}

type TimesheetDraftItem struct {
	LocalTaskID string   `json:"localTaskId"`
	WorkDate    string   `json:"workDate"` // YYYY-MM-DD
	Minutes     int      `json:"minutes"`  // 1..1440
	FocusLogIDs []string `json:"focusLogIds,omitempty"`
	Note        string   `json:"note"`
}

type TimesheetPushResult struct {
	LocalTaskID         string  `json:"localTaskId"`
	RemoteEntryID       string  `json:"remoteEntryId,omitempty"`
	ExistingMinutes     int     `json:"existingMinutes"`
	AddedMinutes        int     `json:"addedMinutes"`
	TotalDayTaskMinutes int     `json:"totalDayTaskMinutes"`
	Hours               float64 `json:"hours"`
	Succeeded           bool    `json:"succeeded"`
	ErrorCode           string  `json:"errorCode,omitempty"`
	ErrorMessage        string  `json:"errorMessage,omitempty"`
}

// PhaseGridBridge decouples TaskService / FocusService / AICopilot / GovernanceService from bridge internals.
type PhaseGridBridge interface {
	// MarkOutboundDirtyInTx marks pending_push_dirty=1 reusing txCtx (db.WriteExec(txCtx)) if linked, active & local origin.
	MarkOutboundDirtyInTx(txCtx context.Context, mut ControlledTaskMutation) (enqueued bool, err error)
	// NotifyOutboundFlush wakes the per-project 200ms coalescing worker after transaction commit.
	NotifyOutboundFlush(tenantID, localTaskID string)
	// GetActiveTaskLinksByIDs enforces 4-param INNER JOIN visibilityGuardSQL via rc to filter private links/connections.
	GetActiveTaskLinksByIDs(ctx context.Context, rc reqctx.RequestContext, taskIDs []string) (map[string]TaskLinkBadgeDTO, error)
	// PushTimesheetDrafts checks existing PhaseGrid task timesheet minutes first and pushes D09 draft entries safely.
	PushTimesheetDrafts(ctx context.Context, rc reqctx.RequestContext, connID string, mergeMode string, items []TimesheetDraftItem) ([]TimesheetPushResult, error)
	// TransferOrDisableMemberConnectionsTx is invoked by D08 offboarding inside RunInTx:
	// transfers 'team' connections to targetUserID (setting sync_mode='auth_revoked' & clearing departing user's api_key_enc),
	// while disabling 'private' connections in place without exposing private assets.
	TransferOrDisableMemberConnectionsTx(txCtx context.Context, tenantID, workspaceID, departingUserID, targetUserID string, nowMs int64) (transferredLinks int, disabledConns int, err error)
}

// WebhookDispatcher decouples domain event producers from outbound webhook delivery.
type WebhookDispatcher interface {
	EnqueueTeamEvent(ctx context.Context, ev TeamDomainEvent)
}
```

- **本模块注册 Action 清单**：`bridge.create_connection` (`L2`/`L1`), `bridge.update_connection` (`L2`/`L1`), `bridge.import_tasks` (`L2`), `bridge.sync_now` (`L0`), `bridge.push_status` (`L1`), `bridge.preview_reschedule` (`L0`), `bridge.commit_reschedule` (`L2`), `bridge.push_timesheet_drafts` (`L2`), `bridge.resolve_conflict` (`L1`), `bridge.delete_connection` (`L3`), `bridge.manage_webhook` (`L2`)。
- **本模块发布/消费领域事件清单（100% 对齐 `《03》v1.1.0 §4.1` 与 `D02/D03`）**：
  - 发布（经 `ports.RoomBroadcaster.Publish` 按可见性路由）：`tkg.bridge.synced`、`tkg.bridge.link_readonly`、`tkg.bridge.conflict_detected`、`tkg.bridge.conflict_resolved`、`tkg.bridge.connection_degraded`；
  - 消费（分发至出站 `tkg_webhooks`，仅 `team` 且剥离私密子项）：`tkg.task.created`、`tkg.task.updated`、`tkg.task.completed`、**`tkg.task.triaged`**、`tkg.timeblock.packed`、`tkg.bridge.conflict_detected`。
- **本模块抢占的后台单副本租约名（对齐 `《03》v1.1.0 §4.1`）**：`bridge.etag_poller`、`bridge.webhook_retry`、`bridge.prune_deliveries`。

---

## 6. 核心流程与算法

### 6.1 两阶段连接建立（`/auth/me` 自动空间发现 + 导入时非空 `ProjectID` 项目级 Webhook 激活）

```go
// ProbeAndActivateConnection validates base_url via bridge-dedicated safenet config,
// auto-discovers remote workspaces via GET /api/v1/auth/me, and initializes 'polling_active'.
func (s *Service) ProbeAndActivateConnection(ctx context.Context, rc reqctx.RequestContext, cmd CreateConnCmd) (*ConnectionCreateResult, error) {
	// 1. Validate & normalize base_url via safenet (cloud: HTTPS 443/8443 public unicast only; standalone: allows AllowPhaseGridHosts).
	cleanBaseURL, err := safenet.ValidateAndNormalizeURL(cmd.BaseURL, s.phgSafeCfg)
	if err != nil {
		return nil, errs.New(http.StatusUnprocessableEntity, "TKG_BRIDGE_UNSAFE_TARGET_URL", "SSRF_POLICY_REJECTED",
			"目标序格实例地址不符合安全连接策略", false)
	}

	// 2. Call PhaseGrid GET /api/v1/auth/me via s.phgHTTPClient (auto-discovers Workspaces without manual ID copying!).
	me, err := s.phgClient.GetMe(ctx, cleanBaseURL, cmd.APIKey)
	if err != nil {
		return nil, mapPhaseGridAuthError(err) // 401/403 -> 403 TKG_BRIDGE_REMOTE_AUTH_FAILED
	}
	remoteWs, err := selectOrAutoPickRemoteWorkspace(me.Workspaces, cmd.RemoteWorkspaceID)
	if err != nil {
		return nil, err // Returns candidate workspace list if multiple exist and none specified
	}

	// 3. Probe GET /api/v1/workspaces/{remoteWsId}/projects (verifies project:read scope).
	projects, err := s.phgClient.ListWorkspaceProjects(ctx, cleanBaseURL, cmd.APIKey, remoteWs.ID)
	if err != nil {
		return nil, mapPhaseGridAuthError(err)
	}

	// 4. Encrypt phg_key_... & pre-generated 32B webhook secret with (tenantID:connID) AEAD AAD.
	//    NOTE: Never call POST /integrations with empty ProjectID:"" here because PhaseGrid API keys
	//    cannot hold workspace:admin! Project-scoped webhooks are registered on POST .../import below.
	connID := s.idGen.New("pgc")
	whSecretPlain := crypto.RandomHex(32)
	apiKeyEnc, _ := s.keyring.Encrypt("tkg:bridge:phg-api-key:v1", rc.TenantID, connID, cmd.APIKey)
	whSecretEnc, _ := s.keyring.Encrypt("tkg:bridge:webhook-secret:v1", rc.TenantID, connID, whSecretPlain)
	nowMs := s.clock.NowMs()

	var dto *ConnectionDTO
	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.quota.CheckAndReserveInTx(txCtx, rc, ports.QuotaPhaseGridConns, rc.WorkspaceID, 1); err != nil {
			return err
		}
		created, err := s.repo.InsertConnectionTx(txCtx, rc, connID, cleanBaseURL, remoteWs, me.UserID,
			extractKeyPrefix(cmd.APIKey), apiKeyEnc, whSecretEnc, "polling_active", nowMs)
		if err != nil {
			return err
		}
		dto = created
		_, _, err = s.audit.AppendInTx(txCtx, ports.AuditEntryInput{
			TenantID:       rc.TenantID,
			WorkspaceID:    &rc.WorkspaceID,
			ActorUserID:    &rc.ActorID,
			ActorPrincipal: rc.PrincipalType,
			Action:         "bridge.create_connection",
			TargetType:     "phasegrid_connection",
			TargetID:       connID,
			RiskLevel:      "L2",
			RequestID:      rc.RequestID,
			ClientIP:       rc.ClientIP,
			Detail:         map[string]any{"remoteWorkspaceId": remoteWs.ID, "scopeVisibility": cmd.ScopeVisibility},
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return &ConnectionCreateResult{Connection: dto, AvailableProjects: projects}, nil
}

// TryRegisterProjectWebhookOnImport registers a project-scoped HMAC webhook using non-empty ProjectID.
// Ordinary 'member' keys without project:write receive 403 and seamlessly stay in ETag 304 polling mode!
func (s *Service) TryRegisterProjectWebhookOnImport(
	ctx context.Context, conn *StoredConnection, apiKey, whSecret, remotePrjID string,
) (remoteIntegID string, webhookActive bool, downgradeNotice string) {
	if strings.TrimSpace(remotePrjID) == "" || !s.canReceiveInboundWebhook() {
		return "", false, ""
	}
	callbackURL := s.cfg.PublicBaseURL + "/api/v1/webhooks/phasegrid/" + conn.ID
	integ, regErr := s.phgClient.CreateIntegration(ctx, conn.BaseURL, apiKey, conn.RemoteWorkspaceID, PhgCreateIntegReq{
		ProjectID: remotePrjID, // MUST be non-empty prj_... so PhaseGrid checks project:write instead of workspace:admin!
		Kind:      "webhook",
		Name:      "事格 TaskGrid 双向执行桥 (" + conn.ID + ")",
		TargetURL: callbackURL,
		Secret:    whSecret,
		Events: []string{
			"task.created", "task.updated", "task.status_changed", "task.moved", "project.status_changed",
		},
	})
	if regErr == nil && integ != nil {
		return integ.ID, true, ""
	}
	if isPhaseGridForbidden(regErr) {
		return "", false, "当前密钥在目标序格项目上为一线成员权限（无 project:write），已自动启用零开销 ETag 条件同步（30s~60s）"
	}
	return "", false, "当前网络环境无法注册入站推送回调，已自动启用 ETag 条件轮询模式"
}
```

#### 动态自适应轮询与多副本租约调度
- 由单副本租约协调器 `s.lease.AcquireOrRenew(ctx, "bridge.etag_poller", s.holderID, 25_000)` 驱动到期连接扫描：
  - **在线活跃期（空间有在线 WebSocket 连接）**：`polling_active` 项目每 `45s ± 15s`（`30s ~ 60s`）发送 `If-None-Match` 条件 GET；`webhook_active` 项目每 `300s` 低频兜底对账；
  - **离线静默期（空间无人在线）**：自动退避至 `300s ~ 900s`，用户重新打开工作台瞬间在 `< 100 ms` 内唤醒即时 ETag 校验。

---

### 6.2 双层增量拉取、`24..28` 变长列式解码、右开区间 `EndSlot - 1` 换算与叶升父熔断算法

1. **兼容序格 v10 变长尾列的列式解码（`len(row) >= 24`）**：
   序格 `models.go` 中 `SnapshotTaskColumns` 前 `24` 列恒定存在，而第 `24..28` 列（`itemCode, aStartOff, aEndOff, phTenths, collab`）在取默认值时会被 `appendSnapshotV10Cols` 裁剪省略。因此 `decodeCompactSnapshotRows` **严禁硬断言 `len(row) == 24` 或 `len(row) == 29`，必须按 `if len(row) < 24 { return ErrMalformedSnapshotRow }` 读取前 24 列并在 `len(row) > 24` 时按需解析可选尾列**！
2. **左闭右开半天槽 `[StartSlot, EndSlot)` 截止时刻精确换算**：
   序格排期区间遵循左闭右开语义（例如某 1 天 = 2 半天任务在 `2026-12-11` 全天执行，其 `StartSlot = 5062 (AM)`，`EndSlot = 5064 (次日 AM)`，实际占用的最后一个半天槽是 `5064 - 1 = 5063 (当日 PM)`！）。若直接拿 `EndSlot` 换算会把截止期误推迟到次日中午 `12:00`！精确换算函数如下：

```go
// PhaseGridEndSlotToDueAtMs converts half-day [startSlot, endSlot) into Asia/Shanghai (UTC+8) due_at_ms.
func PhaseGridEndSlotToDueAtMs(startSlot, endSlot int) int64 {
	lastOccupiedSlot := endSlot - 1
	if endSlot <= startSlot {
		lastOccupiedSlot = startSlot
	}
	if lastOccupiedSlot < 0 {
		lastOccupiedSlot = 0
	}
	// PhaseGrid epoch slot 0 == 2020-01-01 00:00 CST (unix day 18262).
	cstDaySince1970 := 18262 + (lastOccupiedSlot / 2)
	isPM := (lastOccupiedSlot % 2) == 1
	hourCST := 12 // Even slot (AM) ends at 12:00:00+08:00
	if isPM {
		hourCST = 18 // Odd slot (PM) ends at 18:00:00+08:00
	}
	utcSec := int64(cstDaySince1970)*86400 + int64(hourCST-8)*3600
	return utcSec * 1000
}

// SyncProjectSnapshot performs ETag conditional pull outside DB tx, then commits inbound reconciliation in RunInTx.
func (s *Service) SyncProjectSnapshot(ctx context.Context, conn *StoredConnection, remotePrjID string) (SyncStats, error) {
	cursor := conn.Cursors[remotePrjID] // ETag: `"prj_01...:rev:42:bsl:none"`
	apiKey, err := s.keyring.Decrypt("tkg:bridge:phg-api-key:v1", conn.TenantID, conn.ID, conn.APIKeyEnc)
	if err != nil {
		return SyncStats{}, err
	}

	// 1. Network I/O strictly OUTSIDE RunInTx!
	resp, statusCode, newETag, err := s.phgClient.GetProjectSnapshot(ctx, conn.BaseURL, apiKey, remotePrjID, cursor.ETag)
	if err != nil {
		return s.handleRemoteTransportOrAuthErr(ctx, conn, remotePrjID, err)
	}
	if statusCode == http.StatusNotModified {
		s.touchPollCursor(ctx, conn.TenantID, conn.ID, remotePrjID, s.clock.NowMs())
		return SyncStats{NotModified304: 1}, nil
	}

	// 2. Decode columnar rows requiring len(row) >= 24 (compatible with 24..28 variable trailing v10 cols).
	decodedMap, breadcrumbs, err := decodeCompactSnapshotRows(resp)
	if err != nil {
		return SyncStats{}, err
	}
	prjReadonly := resp.Project.Status == "completed" || resp.Project.Status == "archived"
	remoteRev := resp.Project.Rev
	links, err := s.repo.ListProjectLinksInternal(ctx, conn.TenantID, conn.ID, remotePrjID)
	if err != nil {
		return SyncStats{}, err
	}

	var stats SyncStats
	nowMs := s.clock.NowMs()
	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		for _, link := range links {
			rTask, exists := decodedMap[link.RemoteTaskID]
			if !exists {
				if link.SyncState != "remote_deleted" {
					if err := s.freezeLinkAndTaskReadonlyTx(txCtx, link, "remote_deleted", remoteRev, nowMs); err != nil {
						return err
					}
					stats.ReadonlyFrozen++
				}
				continue
			}
			// Guard A: Dynamic Leaf-to-Summary promotion ("叶升父": isSummary 0 -> 1)
			if rTask.IsSummary == 1 {
				if err := s.freezeSummaryOrProjectReadonlyTx(txCtx, link, rTask, breadcrumbs[rTask.ID], "remote_summary_readonly", remoteRev, nowMs); err != nil {
					return err
				}
				stats.ReadonlyFrozen++
				continue
			}
			// Guard B: Project completed or archived
			if prjReadonly {
				if err := s.freezeSummaryOrProjectReadonlyTx(txCtx, link, rTask, breadcrumbs[rTask.ID], "remote_project_readonly", remoteRev, nowMs); err != nil {
					return err
				}
				stats.ReadonlyFrozen++
				continue
			}
			if link.SyncState == "remote_summary_readonly" || link.SyncState == "remote_project_readonly" {
				link.SyncState = "active"
			}
			outcome, err := s.reconcileInboundLeafTx(txCtx, link, rTask, breadcrumbs[rTask.ID], resp.Project, remoteRev, nowMs)
			if err != nil {
				return err
			}
			stats.Accumulate(outcome)
		}
		return s.repo.SaveProjectCursorTx(txCtx, conn.TenantID, conn.ID, remotePrjID, remoteRev, newETag, resp.Project.Status, nowMs)
	})
	return stats, err
}
```

---

### 6.3 `Origin Mutation Ledger` 防 Ping-Pong 死循环账本与字段级 3-Way Merge 算法

#### 6.3.1 非阻塞态清空原因的规范化摘要与四道防回环防线

在序格 `repo_internal.go` L1031 中，一旦任务离开 `blocked` 状态（例如两跳回写 `blocked -> in_progress -> done` 的第 1 跳 `in_progress`），序格服务端会自动强制清空 `t.BlockedReason = ""`！为防止本地传入原 `localTask.BlockedReason` 计算出的第 1 跳期望摘要与远端真实清空后的摘要失配，**`CanonicalSyncDigest` 首行强制执行非阻塞态原因归零**：

```go
func CanonicalSyncDigest(phgStatus string, pct int, blockedReason string) string {
	if phgStatus != "blocked" {
		blockedReason = "" // Strictly mirrors PhaseGrid repo_internal.go L1031 clearing blocked_reason on non-blocked states!
	}
	raw := "v1|status=" + phgStatus + "|pct=" + strconv.Itoa(pct) + "|blk=" + strings.TrimSpace(blockedReason)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
```

配合 `last_pushed_remote_rev` 水位吸收、入站 `ApplyPhaseGridInboundTx` 硬编码写入 `mutation_origin = 'remote_phasegrid'` 以及 Outbox `MarkOutboundDirtyInTx` 首行物理守卫 `if mut.MutationOrigin != "local_user" && mut.MutationOrigin != "local_ai_confirmed" { return false, nil }`，100% 斩断任何 Webhook 或轮询 Ping-Pong 死循环。

#### 6.3.2 断连重连字段级 3-Way Merge 伪代码（对齐 `ports.TaskStore`）

```go
func (s *Service) reconcileInboundLeafTx(
	txCtx context.Context,
	link StoredLink, rTask DecodedPhgLeaf, breadcrumb string, prj CompactProjectHeader, remoteRev, nowMs int64,
) (ReconcileOutcome, error) {
	base := parseBaseState(link.BaseStateJSON)
	localTask, err := s.taskStore.GetTaskForSyncTx(txCtx, link.TenantID, link.WorkspaceID, link.LocalTaskID)
	if err != nil {
		return ReconcileOutcome{}, err
	}

	remoteDigest := CanonicalSyncDigest(rTask.Status, rTask.ProgressPct, rTask.BlockedReason)
	if remoteRev <= link.LastPushedRemoteRev || (link.LastPushedDigestSHA256 != "" && remoteDigest == link.LastPushedDigestSHA256 && link.PendingPushDirty == 0) {
		return ReconcileOutcome{EchoAbsorbed: 1}, s.repo.UpdateReadonlyProjectionTx(txCtx, link.ID, rTask, breadcrumb, prj, remoteRev, nowMs)
	}

	mappedRemoteToLocalStatus := mapPhgToLocalStatus(rTask.Status, base.LocalStatus, base.RemoteStatus)
	localStatusChanged := link.PendingPushDirty == 1 && localTask.Status != base.LocalStatus
	remoteStatusChanged := rTask.Status != base.RemoteStatus
	localPctChanged := link.PendingPushDirty == 1 && localTask.ProgressPct != base.ProgressPct
	remotePctChanged := rTask.ProgressPct != base.ProgressPct

	if !remoteStatusChanged && !remotePctChanged {
		return ReconcileOutcome{}, s.repo.UpdateReadonlyProjectionTx(txCtx, link.ID, rTask, breadcrumb, prj, remoteRev, nowMs)
	}

	dueMs := PhaseGridEndSlotToDueAtMs(rTask.StartSlot, rTask.EndSlot)
	// Fast-forward when local has no unpushed controlled edits
	if link.PendingPushDirty == 0 {
		newBase := SyncBaseState{
			LocalStatus:   mappedRemoteToLocalStatus,
			RemoteStatus:  rTask.Status,
			ProgressPct:   rTask.ProgressPct,
			BlockedReason: normalizeBlockedReason(rTask.Status, rTask.BlockedReason),
		}
		if _, _, err := s.taskStore.ApplyPhaseGridInboundTx(txCtx, link.TenantID, link.WorkspaceID, ports.PhaseGridInboundPatch{
			TaskID:              link.LocalTaskID,
			Title:               rTask.Title,
			Status:              mappedRemoteToLocalStatus,
			ProgressPct:         rTask.ProgressPct,
			DueAtMs:             &dueMs,
			RemoteIsCritical:    rTask.IsCritical == 1,
			RemoteReadonlyState: "none",
		}, nowMs); err != nil {
			return ReconcileOutcome{}, err
		}
		return ReconcileOutcome{TasksUpdated: 1}, s.repo.FastForwardLinkBaseTx(txCtx, link.ID, rTask, breadcrumb, prj, remoteRev, newBase, nowMs)
	}

	// Field-level 3-Way Merge when both sides edited offline/concurrently
	var conflictFields []string
	mergedStatus := localTask.Status
	if remoteStatusChanged {
		if !localStatusChanged {
			mergedStatus = mappedRemoteToLocalStatus
		} else if mappedRemoteToLocalStatus != localTask.Status {
			conflictFields = append(conflictFields, "status")
		}
	}
	mergedPct := localTask.ProgressPct
	if remotePctChanged {
		if !localPctChanged {
			mergedPct = rTask.ProgressPct
		} else if rTask.ProgressPct != localTask.ProgressPct {
			conflictFields = append(conflictFields, "progress_pct")
		}
	}

	if len(conflictFields) == 0 {
		if _, _, err := s.taskStore.ApplyPhaseGridInboundTx(txCtx, link.TenantID, link.WorkspaceID, ports.PhaseGridInboundPatch{
			TaskID:              link.LocalTaskID,
			Title:               rTask.Title,
			Status:              mergedStatus,
			ProgressPct:         mergedPct,
			DueAtMs:             &dueMs,
			RemoteIsCritical:    rTask.IsCritical == 1,
			RemoteReadonlyState: "none",
		}, nowMs); err != nil {
			return ReconcileOutcome{}, err
		}
		remoteAsBase := SyncBaseState{
			LocalStatus:   mappedRemoteToLocalStatus,
			RemoteStatus:  rTask.Status,
			ProgressPct:   rTask.ProgressPct,
			BlockedReason: normalizeBlockedReason(rTask.Status, rTask.BlockedReason),
		}
		stillDirty := mergedStatus != mappedRemoteToLocalStatus || mergedPct != rTask.ProgressPct
		return ReconcileOutcome{TasksUpdated: 1}, s.repo.UpdateMergedLinkTx(txCtx, link.ID, rTask, breadcrumb, prj, remoteRev, remoteAsBase, stillDirty, nowMs)
	}

	if err := s.repo.UpsertSyncConflictTx(txCtx, link, localTask, rTask, remoteRev, base, conflictFields, nowMs); err != nil {
		return ReconcileOutcome{}, err
	}
	return ReconcileOutcome{ConflictsCreated: 1}, nil
}
```

---

### 6.4 序格 7 态合法路径跳板与 Tx1/Tx2 物理拆包 Outbox 回写器

按 `remote_project_id` 建立 `200 ms` 合批防抖队列，严格物理拆分状态跃迁请求（仅触发序格 Tx1 `TransitionTaskStatus`）与纯进度更新请求（仅触发序格 Tx2 `UpdateTask`）：

```go
func (s *Service) FlushDirtyLink(ctx context.Context, conn *StoredConnection, link StoredLink, localTask SyncTaskView) error {
	if link.SyncState != "active" || link.PendingPushDirty == 0 {
		return nil
	}
	if localTask.Status == "triage" {
		return s.repo.ClearDirtyFlag(ctx, link.TenantID, link.ID)
	}

	targetPhgStatus := mapLocalToPhgTargetStatus(localTask.Status, link.RemoteStatus)
	targetPct := clamp(localTask.ProgressPct, 0, 100)
	if targetPhgStatus == "done" {
		targetPct = 100
	}

	currPhgStatus := link.RemoteStatus
	currRev := link.LastKnownRemoteRev
	steps := ShortestLegalTransitionPath(currPhgStatus, targetPhgStatus) // 0, 1, or 2 hops (§3.5.2)

	// Step Group A: Pure status transition PATCHes (NEVER mix title, description, deliverableUrls, priority, or collaborators!)
	for idx, hopStatus := range steps {
		isFinalHop := idx == len(steps)-1
		payload := map[string]any{
			"baseRev": currRev,
			"status":  hopStatus,
		}
		if isFinalHop {
			if hopStatus != "done" {
				payload["progressPct"] = targetPct
			}
			if hopStatus == "blocked" {
				payload["blockedReason"] = defaultIfEmpty(localTask.BlockedReason, "执行者在事格标记阻塞")
			}
		}

		delta, phgErr := s.patchPhaseGridTaskWithRevRetry(ctx, conn, link, payload)
		if phgErr != nil {
			return s.classifyAndHandleWritebackError(ctx, conn, link, phgErr)
		}
		currRev = delta.NewRev
		currPhgStatus = hopStatus
		hopPct := extractTaskPctFromDelta(delta, link.RemoteTaskID, targetPct)
		// CanonicalSyncDigest automatically zeroes blockedReason when currPhgStatus != "blocked" (e.g. hop 1 'in_progress')!
		hopDigest := CanonicalSyncDigest(currPhgStatus, hopPct, localTask.BlockedReason)
		_ = s.repo.CheckpointPushedHop(ctx, link.TenantID, link.ID, currRev, currPhgStatus, hopPct, hopDigest)
	}

	// Step Group B: Pure progressPct PATCH when status did NOT change (caps checklist-derived progress at 99% unless explicitly done)
	if len(steps) == 0 && targetPct != link.RemoteProgressPct {
		safePct := targetPct
		if currPhgStatus != "done" && safePct == 100 {
			safePct = 99
		} else if currPhgStatus == "done" && safePct < 100 {
			safePct = 100
		}
		if safePct != link.RemoteProgressPct {
			delta, phgErr := s.patchPhaseGridTaskWithRevRetry(ctx, conn, link, map[string]any{
				"baseRev":     currRev,
				"progressPct": safePct,
			})
			if phgErr != nil {
				return s.classifyAndHandleWritebackError(ctx, conn, link, phgErr)
			}
			currRev = delta.NewRev
			targetPct = safePct
		}
	}

	finalDigest := CanonicalSyncDigest(currPhgStatus, targetPct, localTask.BlockedReason)
	newBase := SyncBaseState{
		LocalStatus:   localTask.Status,
		RemoteStatus:  currPhgStatus,
		ProgressPct:   targetPct,
		BlockedReason: normalizeBlockedReason(currPhgStatus, localTask.BlockedReason),
	}
	return s.repo.CompletePushAndAdvanceBase(ctx, link.TenantID, link.ID, localTask.UpdatedAtMs, currRev, currPhgStatus, targetPct, finalDigest, newBase)
}
```

---

### 6.5 防覆写 `D09` 工时推送与出站 Webhook 租约抢占投递算法

#### 6.5.1 前置读取当日工时 + `data.entry.id` 嵌套反序列化伪代码

```go
// phaseGridCreateEntryResp matches PhaseGrid timesheet.CreateOrUpsertEntry nested response DTO.
type phaseGridCreateEntryResp struct {
	Created bool `json:"created"`
	Entry   struct {
		ID      string  `json:"id"` // tse_...
		Minutes int     `json:"minutes"`
		Hours   float64 `json:"hours"`
		Status  string  `json:"status"`
	} `json:"entry"`
}

func (s *Service) PushTimesheetDrafts(
	ctx context.Context, rc reqctx.RequestContext, connID string, mergeMode string, items []ports.TimesheetDraftItem,
) ([]ports.TimesheetPushResult, error) {
	if rc.PrincipalType != "user_session" {
		return nil, errs.New(http.StatusForbidden, "TKG_BRIDGE_HUMAN_SESSION_REQUIRED", "L2_REQUIRES_USER_SESSION",
			"推送序格工时草稿必须由人类登录会话确认执行", false)
	}
	conn, apiKey, err := s.loadVisibleConnectionAndKey(ctx, rc, connID)
	if err != nil {
		return nil, err
	}

	results := make([]ports.TimesheetPushResult, 0, len(items))
	for _, it := range items {
		link, lErr := s.repo.GetVisibleLinkByLocalTask(ctx, rc, conn.ID, it.LocalTaskID)
		if lErr != nil {
			results = append(results, ports.TimesheetPushResult{LocalTaskID: it.LocalTaskID, ErrorCode: "TKG_BRIDGE_LINK_NOT_FOUND"})
			continue
		}
		// 1. Pre-query GET /api/v1/projects/{pid}/tasks/{tid}/timesheet to inspect existing minutes on workDate!
		existingMin, _ := s.phgClient.GetTaskDayExistingMinutes(ctx, conn.BaseURL, apiKey, link.RemoteProjectID, link.RemoteTaskID, conn.RemoteActorID, it.WorkDate)

		sendMinutes := it.Minutes
		useUpsert := false
		if mergeMode == "accumulate_upsert" {
			sendMinutes = existingMin + it.Minutes
			useUpsert = true
		}

		// 2. POST /api/v1/workspaces/{remoteWsId}/timesheets/entries and unmarshal nested data.entry.id!
		var phgResp phaseGridCreateEntryResp
		pErr := s.phgClient.CreateTimesheetEntry(ctx, conn.BaseURL, apiKey, conn.RemoteWorkspaceID, map[string]any{
			"projectId": link.RemoteProjectID,
			"taskId":    link.RemoteTaskID,
			"category":  "project",
			"workDate":  it.WorkDate,
			"minutes":   sendMinutes,
			"note":      it.Note,
			"upsert":    useUpsert,
		}, &phgResp)
		if pErr != nil {
			code, msg := mapPhaseGridTimesheetErr(pErr)
			results = append(results, ports.TimesheetPushResult{LocalTaskID: it.LocalTaskID, ExistingMinutes: existingMin, ErrorCode: code, ErrorMessage: msg})
			continue
		}

		if len(it.FocusLogIDs) > 0 {
			_ = s.focusPlanner.MarkFocusSyncedToPhaseGrid(ctx, rc.TenantID, it.FocusLogIDs, s.clock.NowMs())
		}
		results = append(results, ports.TimesheetPushResult{
			LocalTaskID:         it.LocalTaskID,
			RemoteEntryID:       phgResp.Entry.ID,
			ExistingMinutes:     existingMin,
			AddedMinutes:        it.Minutes,
			TotalDayTaskMinutes: existingMin + it.Minutes,
			Hours:               phgResp.Entry.Hours,
			Succeeded:           true,
		})
	}
	return results, nil
}
```

#### 6.5.2 出站 Webhook 私密块剥离与 `ports.LeaseCoordinator` 抢占重试
1. **入队私密剥离**：`EnqueueTeamEvent` 若收到单任务事件且 `ev.Visibility != "team"` 立即丢弃；若收到 `tkg.timeblock.packed` 批量事件，构造新切片仅保留 `blk.Visibility == "team"` 的元素——若过滤后为空切片则直接返回 `0` 投递；
2. **多副本租约 + 行级 CAS 抢占**：每分钟调用 `acquired, _, _ := s.lease.AcquireOrRenew(ctx, "bridge.webhook_retry", s.holderID, 55_000)` 选出唯一巡检 Pod 扫描到期 `pending` 行；Worker 发送前执行 `UPDATE tkg_webhook_deliveries SET next_retry_at_ms = ?, attempt_count = attempt_count + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ? AND status = 'pending' AND next_retry_at_ms = ?` 原子抢占，成功后通过固定 `AllowedHostPorts: nil` 的独立 `s.webhookHTTPClient` 发送请求。

---

## 7. 权限与安全设计

| 编号 | 攻击面与威胁场景 | 硬拦截规则与工程量化上限 |
| :---: | :--- | :--- |
| **SEC-01** | **出站 SSRF、DNS Rebinding 与出站 Webhook 借道探测本机序格白名单** | 服务启动初始化**两套物理隔离的 `safenet` 客户端**：① 序格桥接器专用 `phgHTTPClient`（`cloud` 锁死 HTTPS `[443, 8443]` 公网单播、`netip.Addr.Unmap()`、禁 `3xx`、禁代理；`standalone/enterprise` 硬封 `169.254.0.0/16` 与 `100.64.0.0/10`，仅按 `TKG_PHASEGRID_ALLOW_HOSTS` 精确放行序格 `host:port`）；② 出站 Webhook 专用 `webhookHTTPClient`（**强制 `AllowedHostPorts: nil`**，彻底禁止出站 Webhook 借用序格白名单访问本机回环或内网端口！）。 |
| **SEC-02** | **盲 SSRF 错误回显嗅探（Error Oracle）** | 远端非预期 HTTP 响应或错误严禁原样回显远端 HTTP Body，统一映射为脱敏状态码摘要；管理员排障日志 `whd_.response_snippet` 截断 `≤ 500` 字符并执行 URL Token 掩码。 |
| **SEC-03** | **入站 Webhook 伪造、未签名 `deliveryId` 缓存投毒与重放攻击** | `/api/v1/webhooks/phasegrid/{connId}` 强制：① `http.MaxBytesReader` 限 `1 MiB`；② `X-PhaseGrid-Timestamp` 窗口 `±300s`；③ `hmac.Equal` 常量时间验签；④ **仅在验签通过后以 `connID + ":" + signatureHex`（已签名摘要）写入 `600s` LRU 防重放环**，彻底免疫未签名 Header 投毒。 |
| **SEC-04** | **个人私密保险箱（`Private Vault`）经链接查询、离职交接或批量时间块 Webhook 泄露** | ① 所有查/改 `pgl_` 与 `scf_` 的 SQL 强制 `INNER JOIN tkg_tasks + tkg_phasegrid_connections` 执行双层 4 参 `visibilityGuardSQL`；② `tkg.timeblock.packed` 出站前物理剥离 `visibility == 'private'` 元素；③ `TransferOrDisableMemberConnectionsTx` 仅过户 `team` 连接（并清空离职人旧 `api_key_enc`），对 `private` 连接直接原地停用不移交。 |
| **SEC-05** | **静态密钥泄露与跨行密文剪切（Cut-and-Paste AEAD）** | `phg_key_...` 与 Webhook `secret` 采用 `HKDF-SHA256 + AES-256-GCM` 并绑定 `tenantID + ":" + recordID` 为 GCM `AAD`；列表 API 仅展示 `keyPrefix` / `hasSecret` 与掩码 `***` URL。 |
| **SEC-06** | **篡改连接 `baseUrl` 或 Webhook `targetUrl` 的 `host` 套取存量解密密钥** | `PATCH` 更新序格连接 `baseUrl` 或出站 Webhook `targetUrl` 时，只要新旧 URL 的规范化 `scheme + host + port` 发生变化，服务端**强制要求请求同时重新提交明文 `apiKey` / `secret`**（缺失硬返 `422 TKG_BRIDGE_CREDENTIAL_REENTRY_REQUIRED`），根绝“改地址把旧密文解密发往攻击者服务器”的凭据窃取链。 |
| **SEC-07** | **超大畸形 `CompactSnapshot` OOM 炸弹与环状 WBS 死循环** | Snapshot 响应流强制包裹 `io.LimitReader(resp.Body, 2<<20)`（硬限 `2 MiB`），校验 `len(snap.Tasks.Rows) <= 10000`、`len(row) >= 24` 且 `parentIdx` 祖先链深度 `<= 16`。 |
| **SEC-08** | **慢速 Tarpit 接收端耗尽出站连接池 DoS** | `webhookHTTPClient` 硬超时 `8s`、`DisableKeepAlives: true`、全局并发 Worker 上限 `16`；连续失败 `>= 30` 次自动置 `enabled = 0` 并记审计告警。 |
| **SEC-09** | **`L3` 解绑未验票先删远端集成与跨租户 IDOR** | `DELETE /connections/{connId}` 强制**先在本地 `RunInTx` 内完成 `VerifyAndConsumeL3`（校验 `ComputeConfirmParamsHash`）并提交本地删除**，随后才在事务外 Best-Effort 清理远端项目级 Webhook。 |

---

## 8. 错误码与故障处理

### 8.1 本模块错误码完整登记表（`TKG_BRIDGE_*`）

| 错误码 | HTTP 状态 | `details.reason` | 触发条件 | 客户端处理建议 | `retryable` |
| :--- | :---: | :--- | :--- | :--- | :---: |
| `TKG_BRIDGE_CONNECTION_NOT_FOUND` | `404` | `CONNECTION_NOT_FOUND` | 连接 ID 不存在、跨租户访问或访问他人 `private` 连接 | 刷新连接列表 | `false` |
| `TKG_BRIDGE_LINK_NOT_FOUND` | `404` | `TASK_LINK_NOT_FOUND` | 该事格任务未绑定序格叶任务或无私密可见权 | 隐藏序格专属操作入口 | `false` |
| `TKG_BRIDGE_CONFLICT_NOT_FOUND` | `404` | `CONFLICT_NOT_FOUND` | 同步冲突单不存在或无可见权 | 刷新冲突列表 | `false` |
| `TKG_BRIDGE_WEBHOOK_NOT_FOUND` | `404` | `WEBHOOK_NOT_FOUND` | 出站 Webhook 或投递记录不存在 | 刷新集成设置页 | `false` |
| `TKG_BRIDGE_UNSAFE_TARGET_URL` | `422` | `SSRF_POLICY_REJECTED` | 目标 URL 非法、非 HTTPS（`cloud`）、命中内网/云元数据 IP 或非白名单端口 | 提示填写合法的公网 HTTPS 地址 | `false` |
| `TKG_BRIDGE_CREDENTIAL_REENTRY_REQUIRED` | `422` | `HOST_CHANGED_REQUIRES_NEW_SECRET` | 修改连接 `baseUrl` 或 Webhook `targetUrl` 的主机端口时未重新传入明文密钥 | 提示目标主机已变更，请重新输入授权密钥 | `false` |
| `TKG_BRIDGE_INVALID_INPUT` | `422` | `INVALID_BRIDGE_PARAMETER` | 缺少必填字段、多远端空间未指定 `remoteWorkspaceId`、工时分钟数越出 `1..1440` 等 | 高亮修正或展示空间选择下拉框 | `false` |
| `TKG_BRIDGE_SUMMARY_TASK_REJECTED` | `422` | `CANNOT_IMPORT_SUMMARY_TASK` | 尝试单点强制绑定序格 `isSummary == 1` 的汇总父节点 | 提示仅可导入最底层可执行叶任务 | `false` |
| `TKG_BRIDGE_REMOTE_AUTH_FAILED` | `403` | `REMOTE_KEY_REVOKED_OR_FORBIDDEN` | 序格返回 `401/403`（`phg_key_...` 无效、被吊销或缺少 `project:read / task:write`） | 弹出「重新更新序格 API 密钥」引导条 | `false` |
| `TKG_BRIDGE_REMOTE_SUMMARY_READONLY` | `409` | `REMOTE_PROMOTED_TO_SUMMARY` | 远端叶任务已升格为汇总父任务，只读保护生效 | 展示只读汇总徽章，支持解除关联转为本地任务 | `false` |
| `TKG_BRIDGE_REMOTE_PROJECT_READONLY` | `409` | `REMOTE_PROJECT_ARCHIVED_OR_COMPLETED` | 远端序格项目处于 `completed` 或 `archived` 只读态 | 提示项目已结项/归档，禁止回写 | `false` |
| `TKG_BRIDGE_REMOTE_TASK_DELETED` | `410` | `REMOTE_TASK_NOT_FOUND` | 远端序格叶任务已被物理删除 | 提供「保留为独立本地任务」一键按钮 | `false` |
| `TKG_BRIDGE_CONFLICT_PENDING` | `409` | `UNRESOLVED_SYNC_CONFLICT` | 该任务存在待裁决的三路合并冲突单 `scf_` | 弹出双栏差异对比卡片让用户一键选择 | `false` |
| `TKG_BRIDGE_TIMESHEET_LOCKED` | `409` | `REMOTE_TIMESHEET_PERIOD_LOCKED` | 序格返回 `PHG_TS_PERIOD_LOCKED`（目标周工时表已提交审核或已批准锁定） | 提示联系序格项目经理退回/重开该周工时表后再推送 | `false` |
| `TKG_BRIDGE_TIMESHEET_DAILY_CAP` | `422` | `REMOTE_DAILY_MINUTES_EXCEEDED` | 序格返回 `PHG_TS_DAILY_LIMIT_EXCEEDED`（单日累计工时超 `1440` 分钟） | 调整当日填报分钟数后重试 | `false` |
| `TKG_BRIDGE_WEBHOOK_INVALID_SIGNATURE` | `401` | `HMAC_SIGNATURE_MISMATCH` | 入站序格 Webhook 缺少签名头或 HMAC-SHA256 校验失败 | 记录安全审计计数器，拒绝入队 | `false` |
| `TKG_BRIDGE_WEBHOOK_TIMESTAMP_EXPIRED` | `401` | `TIMESTAMP_OUT_OF_WINDOW` | 入站 `X-PhaseGrid-Timestamp` 偏离服务器时钟超过 `±300s` | 拒绝防重放 | `false` |
| `TKG_BRIDGE_HUMAN_SESSION_REQUIRED` | `403` | `L2_REQUIRES_USER_SESSION` | 使用 API Key / MCP 调用工时推送或改期正式提交 | 必须在浏览器人类登录会话中确认执行 | `false` |
| `TKG_BRIDGE_REMOTE_UNAVAILABLE` | `502` | `UPSTREAM_PHASEGRID_UNREACHABLE` | 目标序格实例超时、`502/503/504` 或返回损坏响应 | 本地修改已安全暂存 Outbox，后台退避自动补同步 | `true` |

### 8.2 序格上游错误码到事格状态机的精确映射表

| 序格返回 HTTP & `error.code` | 事格 Outbox / 拉取器自动处置动作 | 是否重试 |
| :--- | :--- | :---: |
| `304 Not Modified` | 零字节快速成功，更新 `last_synced_at_ms`，重置 `consecutive_failures = 0` | 否 |
| `409 PHG_PRJ_REV_CONFLICT` | 自动拉取最新 `CompactSnapshot` 刷新 `baseRev`：若无同字段并发冲突则立即自动重发 1 次；若有冲突落 `tkg_sync_conflicts` | 仅刷快照单次重试 |
| `422 PHG_PRJ_SUMMARY_IMMUTABLE_FIELD` | 立即置 `sync_state = 'remote_summary_readonly'`, `pending_push_dirty = 0`，发 `tkg.bridge.link_readonly` 通知 | **严禁重试** |
| `409 PHG_PRJ_COMPLETED_READONLY` / `PHG_PRJ_ARCHIVED_READONLY` | 立即置 `sync_state = 'remote_project_readonly'`, `pending_push_dirty = 0` | **严禁重试** |
| `409 PHG_PRJ_INVALID_TASK_TRANSITION` | 拉取最新 Snapshot 校准 `remote_status` 后重新按 `ShortestLegalTransitionPath` 计算两跳路径补偿 1 次 | 仅校准后重试 1 次 |
| `401 PHG_AUTH_UNAUTHORIZED` / `403 PHG_AUTH_FORBIDDEN`（读写项目/任务） | 置连接 `sync_mode = 'auth_revoked'`、链接 `sync_state = 'auth_error'`，暂停后台轮询防刷爆远端限流器 | **严禁重试** |
| `403 PHG_AUTH_FORBIDDEN`（仅发生在 `POST .../import` 按非空 `ProjectID` 注册项目级 Webhook 时） | **正常预期行为**：静默标记该项目 `webhookActive = false` 并保持 `polling_active`，导入正常返回 `200 OK` | 否（走 ETag 轮询） |
| `429 PHG_GOV_RATE_LIMITED` / 网络超时 / `502, 503, 504` | 保留 `pending_push_dirty = 1`，读取 `Retry-After` 或按 `15s -> 60s -> 300s` 指数退避，绝不阻塞本地 UI | **可自动退避重试** |

---

## 9. 性能目标、容量预算与可观测性

### 9.1 核心链路性能预算（`R5` & `POC-3` 门禁标准）

| 核心操作链路 | P50 目标 | P95 目标 | P99 硬门禁 | 复杂度与零阻塞保障 |
| :--- | :---: | :---: | :---: | :--- |
| 入站 `/api/v1/webhooks/phasegrid/{connId}` 验签 + `connID:sigHex` 去重 + 唤醒队列 | `< 0.2 ms` | `< 0.6 ms` | **`< 1.5 ms`** | `O(N)` 单遍 HMAC + `O(1)` 环形缓存，零同步远端 HTTP |
| ETag 未变更轮询（`304 Not Modified`）事格本地处理耗时（不含 RTT） | `< 0.15 ms` | `< 0.4 ms` | **`< 1.0 ms`** | 0 字节 JSON 解析，`ReadExec` 比对 |
| `2,000` 任务序格 `CompactSnapshot`（`24..28` 变长列）Gzip 解码 + 面包屑重建 + 差异比对 | `< 2.8 ms` | `< 5.5 ms` | **`< 8.0 ms`** | 预分配切片索引寻址 `O(V)`，单遍拓扑前缀拼装 |
| 序格 7 态合法最短路径查表 + `CanonicalSyncDigest` SHA-256 计算 | `< 0.3 μs` | `< 0.6 μs` | **`< 1.5 μs`** | `7×7` 静态常量数组查表 `O(1)`，`0~1 allocs/op` |
| 本地勾选序格关联任务时的 UI API 响应耗时（Outbox 异步化） | `< 1.8 ms` | `< 4.5 ms` | **`< 10.0 ms`** | 同事务仅置 `pending_push_dirty=1`，远端网络慢或宕机对本地延迟影响为 `0` |

### 9.2 内存与租户配额容量预算

- **单连接常驻内存开销**：仅在活跃项目合批期间驻留轻量 `projectFlushActor`（`< 4 KB`/活跃项目，空闲 `60s` 自动回收归零）；全局入站 `connID:signatureHex` 防重放环固定上限 `4,096` 槽位（`< 360 KB`）；出站 Webhook 投递池固定 `16` Worker（峰值缓冲 `< 4 MiB`）。
- **官方云多租户配额（对齐 `《05》§5`）**：免费云每租户最多 `10` 个序格连接、单次导入单个项目最多映射 `2,000` 条叶任务、每空间最多 `5` 个启用状态的出站 Webhook。

### 9.3 可观测性指标与不可变审计事件

- **标准库直出 Prometheus 兼容指标（`/metrics`）**：
  - `tkg_bridge_snapshot_pulls_total{result="200|304|auth_err|net_err"}`
  - `tkg_bridge_outbound_patches_total{hops="1|2", result="ok|rev_conflict|readonly_frozen|err"}`
  - `tkg_bridge_echo_absorbed_total`
  - `tkg_bridge_conflicts_active`
  - `tkg_webhook_deliveries_total{status="delivered|retry|failed"}`
- **写入 `tkg_audit_logs` SHA-256 哈希链的关键审计动作**：`bridge.create_connection` (`L2`)、`bridge.update_connection` (`L2`)、`bridge.delete_connection` (`L3`)、`bridge.resolve_conflict` (`L1`)、`bridge.push_timesheet_drafts` (`L2`)、`bridge.commit_reschedule` (`L2`)、`bridge.manage_webhook` (`L2`)。

---

## 10. 测试要点与验收用例矩阵

### 10.1 功能验收用例（`T-01 ~ T-10`）

| 用例编号 | 测试场景 | 输入与前置条件 | 期望结果与自动化断言 |
| :---: | :--- | :--- | :--- |
| **`T-01`** | **`/auth/me` 自动发现空间 + 导入时非空 `ProjectID` 项目级 Webhook / `member` 零报错轮询** | 夹具 A 持含 `project:write` 的 `phg_key`；夹具 B 持一线 `member` `phg_key`（无 `project:write`）；建连不传 `remoteWorkspaceId`，随后对 `prj_1` 调用 `POST .../import` | 建连时均调 `GET /api/v1/auth/me` 自动绑定 `wsp_...` 并初始置 `polling_active`（0 次空 `ProjectID` 请求）；导入 `prj_1` 时均以**非空 `ProjectID: "prj_1"`** 调 `POST /integrations`：A 返 `201` 升为 `webhook_active` 并记录 `cursors["prj_1"].remoteIntegId`；B 返 `403` 时 **0 报错成功导入**并优雅保持 `polling_active`（`45s` ETag 轮询）。 |
| **`T-02`** | **双层拉取破除 `/my-tasks` 完结蒸发盲区 + `24..28` 变长列与 `EndSlot - 1` 精确换算** | 导入含 24 列基础行与 28 列 v10 扩展行的 150 条叶任务（其中任务 1 为 `2026-12-11` 单日任务 `StartSlot=5062, EndSlot=5064`），随后在序格将第 1 与第 140 条标为 `done` | `24..28` 列全部零报错解码；任务 1 本地 `due_at_ms` 精确对应 `2026-12-11 18:00:00+08:00`（`lastOccupiedSlot = 5063`，绝不误推到次日 `12:00`）；增量同步仅调 `/snapshot` 准确流转 `done`，再次同步获 `304`。 |
| **`T-03`** | **`Origin Mutation Ledger` 斩断无 `keyId` Webhook Ping-Pong 死循环** | 本地勾选任务 `todo -> doing`，序格桩收到 PATCH 返回 `NewRev=11` 并立即向事格回调 `actorId=<同一人类用户>`、无 `keyId` 的 `task.status_changed` Webhook（连续 20 轮交叉修改与回声） | 事格在 `NewRev=11` 回声到达时 `EchoAbsorbed` 递增，**反向再次触发 PATCH 的次数精确 `== 0`**，双端状态 100% 收敛。 |
| **`T-04`** | **动态「叶升父 (`isSummary: 0 -> 1`)」与项目结项只读熔断** | 已绑定叶任务 `tsk_1` 在远端被添加子任务变为 `isSummary = 1`（或直接模拟 PATCH 返回 `422 PHG_PRJ_SUMMARY_IMMUTABLE_FIELD`） | `pgl_.sync_state` 立即转为 `remote_summary_readonly`，`pending_push_dirty` 清零，后续后台重试次数 **`== 0`**；远端删光子节点恢复 `isSummary = 0` 时自动恢复 `active`。 |
| **`T-05`** | **序格 7 态两跳回写（`blocked -> in_progress -> done`）与非阻塞清空原因摘要匹配** | 远端任务处于 `blocked`（含 `blockedReason="等接口"`），用户在事格直接勾选 `done` | Outbox 按 `[in_progress, done]` 发 2 次独立 PATCH；第 1 跳 `in_progress` 的 `CanonicalSyncDigest` 自动将 `blockedReason` 归零，与序格清空原因后的第 1 跳 Webhook 回声 100% 摘要命中零误判！ |
| **`T-06`** | **Tx1/Tx2 物理拆包 PATCH 防半成功状态撕裂** | 抓包检查 Outbox 发往序格 `PATCH /api/v1/projects/{pid}/tasks/{tid}` 的全部请求 JSON Body | 凡包含 `"status"` 键的请求，除 `"baseRev"`, `"progressPct"`, `"blockedReason"` 外**其他属性键数量精确 `== 0`**；纯勾选微步改百分比（未完成任务时封顶 `99%`）仅发 `{"baseRev": R, "progressPct": pct}`。 |
| **`T-07`** | **序格 `in_review` / `backlog` 状态无损往返保真** | 远端处于 `in_review (80%)` 的任务同步入事格映射为 `doing` + 徽章 `remote_status="in_review"`；用户在事格添加 2 条私密检查项但未改任务状态 | 私密检查项不出站，且不会误发 `in_progress` 把序格从评审列打回进行中；当用户在事格勾选任务 `done` 时，准确单跳 `in_review -> done`。 |
| **`T-08`** | **个人 `15m` 时间块零篡改排期 + JSON Body `"dryRun": true` 改期差值精算** | 用户在事格拖拽 `15m` 时间块；随后调用 `/phasegrid/reschedule-preview`（`commit=false`） | 拖拽时间块触发序格请求数 `== 0`；调用预览接口向序格 `POST .../reschedule` 的 **JSON Body** 发送 `"dryRun": true`（URL 零 query 参数），事格比对 `MutationDelta` 准确算出 `projectEndSlipHalfDays` 与 `affectedDownstreamTaskCount`。 |
| **`T-09`** | **番茄专注计时前置查已有工时防覆写推送序格 `D09` 草稿** | 序格当日已有 `60m` 草稿工时；事格新增 `95m` 番茄专注流水，人类会话调用 `/timesheets/push` | 事格先调 `GET /api/v1/projects/{pid}/tasks/{tid}/timesheet` 读出 `existingMinutes == 60`，再调 `POST .../timesheets/entries`（默认 `upsert: false` 追加，绝不抹除原 `60m`），准确解析嵌套 `data.entry.id` (`tse_...`) 并打标 `synced_timesheet_at_ms`。 |
| **`T-10`** | **本系统标准出站 Webhook HMAC 签名、6 次退避重试与手动重发** | 配置订阅 `tkg.task.triaged` 与 `tkg.task.completed` 的出站 Webhook；模拟目标端前 2 次返 `503`、第 3 次返 `200` | 每次请求均携带合法 `X-TaskGrid-Signature: sha256=...`（按新鲜时间戳重签）；经历 `1 -> 2 (+1m) -> 3 (+5m)` 后置为 `delivered`。 |

### 10.2 安全与越权验收用例（`X-01 ~ X-08`）

| 用例编号 | 攻击向量 | 对抗输入 | 期望拦截结果与断言 |
| :---: | :--- | :--- | :--- |
| **`X-01`** | **`cloud` 模式 SSRF 全谱系绕过测试** | `baseUrl` 或 Webhook `targetUrl` 依次传入：`http://phasegrid.tokeny-ai.com`、`https://127.0.0.1:443`、`https://[::ffff:127.0.0.1]:8443`、`https://169.254.169.254`、`https://100.64.0.10` 及返回 `302 -> 内网` 的公网桩 | **100% 被 `safenet` 阻断**，返回 `422 TKG_BRIDGE_UNSAFE_TARGET_URL`，内网蜜罐收到 TCP SYN 包数量 `== 0`。 |
| **`X-02`** | **`standalone` 模式云元数据硬封禁 + 出站 Webhook 禁借道序格白名单** | 配置 `TKG_PHASEGRID_ALLOW_HOSTS=127.0.0.1:8092`：① 序格连接尝试连 `169.254.169.254`；② 出站 Webhook 尝试配置 `http://127.0.0.1:8092/hook` | ① 云元数据 **100% 阻断**；② 因 `webhookHTTPClient` 固定 `AllowedHostPorts: nil`，出站 Webhook 访问 `127.0.0.1:8092` **同样 100% 被阻断**！ |
| **`X-03`** | **入站 Webhook 未签名 `deliveryId` 缓存投毒防御与已验签防重放** | ① 攻击者先发伪造签名但 `X-PhaseGrid-Delivery: dlv_real_1` 的攻击包，随后真实序格发相同 `dlv_real_1` 的合法签名包；② 60s 内原样重放该合法签名包 | ① 攻击包返 `401` 且未写入防重放环，紧随其后的真实合法包 **正常验签通过返回 `202` 并触发同步**（零投毒阻塞！）；② 第二次重放合法包命中 `connID:signatureHex` 返回 `200 {"deduplicated": true}`。 |
| **`X-04`** | **私密任务与 `tkg.timeblock.packed` 混合批次私密时间块零出站泄露** | 空间开启订阅 `*` 的出站 Webhook；用户执行自动排块同时排入 2 个 `team` 时间块与 3 个 `private` 私密时间块（含 `"下午去医院体检"`） | 出站 Webhook 收到的 `tkg.timeblock.packed` JSON 中**仅含 2 个 `team` 时间块**，`private` 时间块标题与 ID 出现次数精确 `== 0`；若全为 `private` 时间块则投递次数 `== 0`。 |
| **`X-05`** | **4 参 `INNER JOIN` 私密守卫防跨租户 IDOR 与防管理员/无权 Key 窥探** | ① 租户 B 访问租户 A 的连接/冲突；② 空间 `owner` 或未授 `private:access` 的本人 MCP Key 查询本人 `private` 连接关联的 `pgl_` 徽章与 `scf_` 冲突列表 | 全部在 SQL `INNER JOIN` 层被 4 参 `visibilityGuardSQL` 过滤（单点访问统一返 `404`），零私密映射元数据泄露。 |
| **`X-06`** | **篡改 `baseUrl` / `targetUrl` 主机套取存量密文拦截 & AEAD 防跨行剪切** | ① 管理员调 `PATCH /connections/{id}` 将 `baseUrl` 从 `https://phasegrid.tokeny-ai.com` 改为 `https://attacker.example.com` 且不传新 `apiKey`；② 库内跨行复制 `api_key_enc` | ① 硬返回 **`422 TKG_BRIDGE_CREDENTIAL_REENTRY_REQUIRED`**，存量密钥绝不向新主机发出；② 跨行复制因 GCM AAD 不匹配解密失败。 |
| **`X-07`** | **盲 SSRF 远端错误原文脱敏（防 Error Oracle）** | 令模拟远端服务器返回 `500` 且 Body 为 `<html>Internal DSN: mysql://root:pwd@10.0.0.5/db</html>` | REST 错误响应与连接 `last_error_msg` 中**不包含远端 HTML/DSN 原文**，仅显示标准脱敏提示。 |
| **`X-08`** | **`L3` 解绑伪造票据零远端误删 & API Key 禁推工时** | ① 人类会话携带错误的 `X-TaskGrid-Confirm-Token` 调用 `DELETE /connections/{id}`；② 持 `tkg_key_...` 调用 `/timesheets/push` | ① 在本地事务第一步 `VerifyAndConsumeL3` 即返 `403`，**序格桩收到的 `DELETE /integrations` 请求数精确 `== 0`**；② 返回 `403 TKG_BRIDGE_HUMAN_SESSION_REQUIRED`。 |

### 10.3 并发与极端边界验收用例（`C-01 ~ C-06`）

| 用例编号 | 并发 / 极端边界场景 | 测试施压方式 | 期望收敛结果与断言 |
| :---: | :--- | :--- | :--- |
| **`C-01`** | **断连并发同字段冲突 3-Way Merge 落库与一键恢复** | 断网期间本地改为 `blocked (50%)`，同时远端 PM 改为 `cancelled`；重连拉取后人类调用 `resolve (keep_local)` | 拉取后 `sync_state == "conflict_pending"` 落 `scf_`；调用 `keep_local` 后按最新 `remoteRev` 成功强推回序格并恢复 `active`。 |
| **`C-02`** | **同一项目 200ms 高频连击合批防抖** | 用户在 `120ms` 内对同一任务的 8 个检查项快速连续勾选 | `projectFlushActor` 在 200ms 窗口合并，最终向序格发出的 HTTP `PATCH` 请求数 **`<= 2` 次**，双擎 `SQLITE_BUSY == 0`。 |
| **`C-03`** | **序格并发 `409 PHG_PRJ_REV_CONFLICT` 自动刷快照重试收敛** | 事格以 `baseRev=20` 回写任务 A 时，序格同项目任务 B 先修改使项目 `rev` 升至 `21` | 第 1 次 PATCH 获 `409`，Outbox 自动拉取 `rev=21` Snapshot 确认任务 A 无冲突后以 `baseRev=21` 重试成功升至 `rev=22`。 |
| **`C-04`** | **多副本 Pod 经 `ports.LeaseCoordinator` 并发抢占出站 Webhook 重试** | 启动 4 个共享同一数据库的实例，构造 40 条到期 `pending` 投递单并发运行重试器 | 依靠 `AcquireOrRenew("bridge.webhook_retry")` + 行级 CAS，接收桩收到的总请求数**精确等于 `40`（0 重复、0 遗漏）**。 |
| **`C-05`** | **远端序格彻底宕机 / 8s 黑洞超时下的本地隔离性** | 令序格桩挂起 TCP 连接不返回，同时 30 并发用户在事格本地创建任务、勾选关联任务、排 `15m` 时间块 | 本地任务读写 API `P99 < 15 ms` 无阻塞；连接连续 3 次超时后自动切入 `degraded_backoff` 退避。 |
| **`C-06`** | **员工离职交接 `TransferOrDisableMemberConnectionsTx` 双可见性隔离** | 离职员工名下同时拥有 1 个 `team` 序格连接（绑 4 条团队任务）与 1 个 `private` 个人序格连接（绑 2 条私密任务），执行 `D08` 离职交接事务 | `team` 连接过户给接替人且 `sync_mode == "auth_revoked"`、旧 `api_key_enc` 清空、4 条团队映射不断裂；`private` 连接被置 `disabled` 且**未过户给接替人**。 |

---

## 11. 缺口收口、假设与待定事项（G / Q 追踪表）

### 11.1 已消解的跨文档与跨系统契约缺口（`G1 ~ G6`）

| 编号 | 上游描述或红队审查发现点 | 核查序格源码事实与最终冻结收口裁决 | 状态 |
| :---: | :--- | :--- | :---: |
| **`G1`** | 序格工时推送防覆写与嵌套响应结构对齐 | 经核查序格 `httpserver/timesheet.go` L28 & L91–129：推送前先调 `GET /api/v1/projects/{pid}/tasks/{tid}/timesheet` 读取当日已有分钟数，默认以 `upsert: false` 独立批次追加并结合本地 `synced_timesheet_at_ms` 防重防覆写，且严格按 `{"entry": {"id": "tse_...", ...}, "created": true}` 嵌套结构反序列化。 | ✅ 已收口 |
| **`G2`** | 序格 API Key 禁带 `workspace:admin` 与项目级 Webhook 注册时机 | 真实序格 `CreateAPIKey` 禁止签发 `workspace:admin`，空 `ProjectID: ""` 必返 `403`；已收口为建连调 `GET /api/v1/auth/me` 自动发现空间（初始 `polling_active`），在 `POST .../import` 绑定非空 `ProjectID: remotePrjID` 时按 `project:write` 注册项目级 Webhook，零改序格源码。 | ✅ 已收口 |
| **`G3`** | 序格左闭右开 `[StartSlot, EndSlot)` 与 JSON Body `"dryRun": true` | 截止期换算锁定 `lastOccupiedSlot = max(startSlot, endSlot - 1)`（AM `12:00+08:00` / PM `18:00+08:00`）；改期预览全文清零 URL Query，统一在 `POST .../reschedule` 的 JSON Body 传 `"dryRun": true` 并由事格对比 `MutationDelta` 计算滑移差值。 | ✅ 已收口 |
| **`G4`** | 序格离开 `blocked` 态自动清空 `blocked_reason` 对防回环摘要的影响 | `CanonicalSyncDigest` 首行强制执行 `if phgStatus != "blocked" { blockedReason = "" }`，确保 `blocked -> in_progress -> done` 两跳回写第 1 跳回声摘要 100% 匹配。 | ✅ 已收口 |
| **`G5`** | 序格勾选百分比与状态自动跃迁耦合细节 | 用户在事格仅勾选完本地微步检查项但未显式勾选父任务完成时，自动派生出站进度封顶 `99%`；仅当显式勾选父任务 `done` 时才走状态跳板推 `100% + done`。 | ✅ 已收口 |
| **`G6`** | 离职交接与连接解绑时本地历史资产及个人连接隐私保护 | 解绑连接先在本地 `RunInTx` 核销 `L3` 票据再清理远端，完整保留本地 `tkg_tasks / checklists / focus_logs`；离职交接 `TransferOrDisableMemberConnectionsTx` 过户 `team` 连接时强制清空离职人旧 `api_key_enc`，物理跳过 `private` 连接。 | ✅ 已收口 |

### 11.2 待 `M0 POC-3` 实测校准与后续演进项（`Q-1 ~ Q-3`）

| 编号 | 待验证/演进议题 | 当前基线设定 | 验证方法与后续计划 |
| :---: | :--- | :--- | :--- |
| **`Q-1`** | 同一项目并发勾选合批防抖窗口 `coalesceWindowMs` 的最优值 | 默认设为 **`200 ms`**（兼顾人类体感即时性与连续勾选检查项的合批率） | 在 M0 `POC-3` 中压测 `100 ms / 200 ms / 350 ms` 三档下的 `409 PHG_PRJ_REV_CONFLICT` 触发率与端到端同步延迟，按实测 P99 锁定常量。 |
| **`Q-2`** | 事格共享清单「一键升格推送至序格 PhaseGrid 立项」导流能力（`《02》NG-1`） | 联动 `D02` `POST .../lists/{listId}/phasegrid-export-pack` 导出标准立项包，若已绑定含 `project:write` 的序格连接支持一键推送建项 | M3 工作台联调阶段与前端 `D07` 协同验收一键立项体验。 |
| **`Q-3`** | 企业版双向跨内网网关代理（单向防火墙隔离区） | v1.1.0 已原生支持「无公网入站回调时 100% 自动降级单向出站 ETag 轮询」，单向出网即可完整双向同步 | 企业私有化场景无需开入站防火墙端口即可开箱工作，后续 `enterprise` 可选支持反向长连接隧道。 |
