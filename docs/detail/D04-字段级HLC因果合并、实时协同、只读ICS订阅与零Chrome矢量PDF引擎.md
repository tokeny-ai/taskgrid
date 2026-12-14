# D04 · 字段级 HLC 因果合并、实时协同、只读 ICS 订阅与零 Chrome 矢量 PDF 引擎详细设计

| 文档属性 | 内容 |
| :--- | :--- |
| **文档编号** | `TKG-DETAIL-D04` |
| **版本号** | `v1.1.0` |
| **状态** | R-P2 红队收口冻结基线（可直接按图施工） |
| **归属模块短名** | `COLLAB` & `CODEC`（错误码命名空间：`TKG_COLLAB_*`、`TKG_CODEC_*`，配额/限流统一复用 `D08` `TKG_GOV_*`） |
| **代码包路径** | `internal/platform/hlc` · `internal/domain/sched`（`hlc_merge.go`） · `internal/service/collab` · `internal/service/codec` |
| **唯一归属物理表** | `tkg_ical_feeds` (`icf_`)（共 1 张；`WorkspaceRoom` 协同房间与 Per-User 撤销双栈为有界内存态，PDF/CSV/ICS 为流式直出） |
| **暴露内部契约** | `hlc.Clock` · `sched.MergeTaskHLC` · `ports.RoomBroadcaster` · `ports.Exporter` |
| **上游依据** | [02-系统设计.md](../02-系统设计.md) `§1 (R1/R4/R6/R7/R8)`、`§2 (NG-5/NG-6)`、`§3.1–§3.2`、`§4`、`§6 (D7/D9/D10)`<br/>[03-技术方案.md](../03-技术方案.md) `§2`、`§3`、`§4.1–§4.5`、`§5`、`§6 (POC-4)`<br/>[05-SaaS商业模式与多租户架构方案.md](../05-SaaS商业模式与多租户架构方案.md) `§2.1`、`§5.2` |
| **关联同级文档** | `D01`（会话/API Key 鉴权与吊销回调、`safenet` 防 SSRF） · `D02`（`tkg_tasks.hlc_map_json` 与检查项源数据） · `D03`（时间块源数据与 `ExpandRRule` 复用） · `D05`（序格双向桥，采用自身 `base_state_json` 三路合并并在落本地时推进 `hlc_map_json`） · `D06`（`L2` 批量导入预览确认） · `D07`（前端列式快照解包、WS 增量同步与 `Ctrl+Z` 绑定） · `D08`（`TKG_GOV_*` 滑动限流、配额与不可变审计链） |

### 版本修订台账

| 版本 | 日期 | 作者 | 修订内容摘要 |
| :--- | :--- | :--- | :--- |
| `v1.0.0` | 2026-12-11 | 架构组主笔工程师 2 | 初版基线：完成 64-bit HLC 混合逻辑时钟与字段级因果合并核、`WorkspaceRoom` 私密单播/团队广播与 `< 5 ms` 吊销踢出协议、Per-User 逆操作撤销栈、字符串驻留列式紧凑快照、单向只读脱敏 `.ics` 订阅流与安全 `.ics` 导入、纯 Go 零 Chrome PDF 1.4 + `sfnt` 矢量引擎及安全 CSV 编解码设计。 |
| `v1.1.0` | 2026-12-11 | 架构组主笔工程师 2 | **R-P2 五路红队外科手术收口**：① 对齐 `D02` 真实列名 `tkg_tasks.hlc_map_json` 并扩充为 11 键短字典（`ti,st,pr,ls,as,es,pd,du,pg,br,nt`），硬性封死 `/sync/mutations` 与 `MergeTaskHLC` 跨可见性篡改 `ls`（`403/409`），保留独立 `RawProgressPct` 恢复半格结合律并确定性派生 `completed_at_ms`；② 补全列式快照 `dailyCapacityMin/todayYmd/lists/members/sortKey/planDayYmd/focusMin/tagIdxs/pgBadgeIdx` 与 14 天完结窗口裁剪、升级 `u-<actorHash8>` ETag、补齐 WS Cookie `Origin` 防 CSWSH 与跨 Pod `250ms acl_rev` 踢线及 `checklist.toggle` 局部 HLC 撤销；③ `tkg_ical_feeds` 补齐双擎幂等 DDL 与外键索引、`ports.Exporter.RevokeMemberICalFeedsTx`、跨午夜 `VEVENT` 按日切分、全文统一 `.ics` `4 MiB` 上限、PDF/CSV 显式 4 参 `visibilityGuardSQL`、对接 `D08` `429 TKG_GOV_*` 错误码及全系空白 + `\|` 管道符 CSV 防注入加固。 |

### 本文归属的跨文档契约声明

1. **唯一表所有权**：本文是 `tkg_ical_feeds`（前缀 `icf_`）的唯一 DDL 定义源；明文订阅令牌 `tkg_ics_<32位Base62>` 仅在创建（`POST .../ical-feeds`）或轮换（`POST .../ical-feeds/{feedId}/rotate`）响应中一次性返回，数据库仅持久化前 12 位 `token_prefix` 与完整明文的小写十六进制 `SHA-256` `token_hash`，且**创建与轮换两个接口双双物理禁止写入 `D01` `tkg_idempotency_keys` 响应体缓存**。
2. **多端 HLC 半格合并与序格双向桥边界契约**：`internal/domain/sched/hlc_merge.go` 中的 `sched.MergeTaskHLC` 遵循零 I/O 纯计算红线，专用于多端弱网/离线协同的 11 字段 HLC 半格因果合并；`D05` `BRIDGE`（序格 `PhaseGrid` 双向执行桥）因远端采用整数修订号 `rev`，使用 `D05` 自身基于 `tkg_phasegrid_task_links.base_state_json` 的 `status / progress_pct` 专用三路合并，并在远端变更落入事格本地时通过 `hlc.Clock.Now()` 刷新 `tkg_tasks.hlc_map_json`。
3. **WebSocket 私密隔离与吊销实时联动契约**：`D02`（任务/清单/检查项变更）与 `D03`（时间块/专注变更）在写事务提交成功后统一通过 `ports.RoomBroadcaster` 投递增量帧，**严禁业务包自行持有 WebSocket 连接**；`D01/D08` 在成员移出、角色降级、会话登出或 `tkg_key_...` 吊销时同事务递增 `tkg_workspaces.acl_rev` 并同步调用 `ports.RoomBroadcaster.RevokePrincipal`，保证本机 `< 5 ms`、跨 Pod `< 250 ms` 内踢出失效长连接。

---

## 1. 范围与职责

### 1.1 子系统核心职责全景

`COLLAB` 与 `CODEC` 双模块构成了「事格 TaskGrid」对内多端毫秒级协同、对外零重型运行时交付与跨日历生态互联的传输与编解码闭环：

1. **64-bit HLC 与字段级三路因果合并（`internal/platform/hlc` + `internal/domain/sched`）**：
   - 以 `48-bit UTC 物理毫秒 + 16-bit 逻辑计数器` 编码全局单调混合逻辑时钟，内置 `maxDrift = 60s` 客户端时钟前向漂移硬拦截；
   - 按任务的独立业务字段（标题、状态、优先级、所属清单、负责人、预计耗时、截止时刻、进度百分比、备注）执行三路（`Base / Local / Incoming`）因果合并，彻底消除整行最后写入胜出（Row-level LWW）导致的“A 改标题覆盖 B 改状态”丢数据顽疾。
2. **轻量实时协同、逆操作撤销栈与列式快照（`internal/service/collab`）**：
   - 每个活跃工作空间按需拉起单协程无锁事件房间 `WorkspaceRoom`，严格执行 **「`team` 事项空间广播 + `private` 事项本人多端定向单播（且不递增团队公开 `rev` 防侧信道观测）」**；
   - 维护在线用户的有界内存逆操作双栈（`Undo / Redo`，深度 `50`），支持 `L1` 高频拖拽与勾选操作的毫秒级 `Ctrl+Z` 因果安全撤销；
   - 输出字符串池驻留（String-Interned）列式工作台快照，将 `2,000` 条活跃任务 + 本周时间块压缩至 Gzip **`<= 25 KB`**，支撑首屏瞬开与断线秒级追平。
3. **只读 `.ics` 订阅生态、零 Chrome 矢量中文 PDF 与安全 CSV（`internal/service/codec`）**：
   - 提供免登录高熵 Token 路由 `GET /api/v1/public/ical/{feedToken}.ics` 流式生成标准 RFC 5545 `VCALENDAR`，默认开启私密时间块脱敏模式（外部日历仅显示 `个人专注时段（已占用）`），并支持受控安全导入外部 `.ics` 日程；
   - 纯 Go 自研 PDF 1.4 矢量绘图排版器 + `golang.org/x/image/font/sfnt` 动态 TrueType 字形子集化与 `/ToUnicode` CMap 编码，零 Chromium 进程直出 `< 100 KB` 可复制检索的 A4「每日 15m 时间块行动手账」与「团队周执行报告」PDF（`P99 < 35 ms`）；
   - 提供带 UTF-8 BOM 与 OWASP 公式注入前缀单引号转义的安全 CSV 批量导出与分级导入（`> 5` 行强制进入 `L2` 人类会话确认门禁）。

### 1.2 分阶段能力交付矩阵

| 里程碑 | 交付模块 | 核心能力落点 | 机器可验证退出标准 |
| :---: | :--- | :--- | :--- |
| **M0** | `domain/sched` + `codec/pdf` (`POC-4`) | 字段级 64-bit HLC 三路合并原型；纯 Go PDF 1.4 矢量时间轴 + `sfnt` 动态中文字集化 + `/ToUnicode` 原型 | 手账 PDF 含 300 汉字与 `15m` 矢量色块体积 `< 100 KB`、热态 `P99 < 35 ms`、文本可完整提取复制 |
| **M1** | `platform/hlc` + `tkg_ical_feeds` | 64-bit HLC 时钟发生器（含 60s 漂移守卫）与 `tkg_ical_feeds` 双擎零方言漂移迁移 | SQLite WAL + MySQL 8.0 迁移校验 0 违规；HLC 并发压测严格单调递增 0 回退 |
| **M2** | `service/collab` + `service/codec` | `WorkspaceRoom` WS 协同与 `< 5 ms` 踢出、Per-User 撤销栈、列式快照、只读 `.ics` 流/导入、手账与周报 PDF、安全 CSV | `2,000` 任务快照 Gzip `<= 25,600 Bytes`；私密任务变更在其他成员 WS 连接接收帧数 `== 0`；CSV 公式注入 100% 转义 |
| **M3** | 前端协同与导出对接 | `D07` 操作台顶栏 `导出` 菜单（手账 PDF / 周报 PDF / CSV / `.ics` 订阅弹窗）、断线自动补帧与全局 `Ctrl+Z` | 真机浏览器断网重连零丢单，Apple/Outlook 日历订阅校验 100% 识别无折行乱码 |

### 1.3 明确的非目标（Non-Goals）

- **不引入 Yjs / Automerge 等重型字符级富文本 CRDT**（`D10`）：任务元数据为结构化字段，`notes_md` 为个人/团队行动摘要备注，采用零墓碑膨胀的定长字段级 HLC + 并发文本冲突快照旁路保留。
- **不实现双向可写 WebDAV / CalDAV / Exchange ActiveSync XML 服务器**（`NG-5 / D7`）：外部系统日历一律采用单向只读 `webcal://.../*.ics` 订阅与显式 `.ics` 导入导出。
- **严禁调用 Headless Chrome、Playwright、`wkhtmltopdf` 或 CGO PDF 库**（`R1 / R6 / D9`）：服务端容器无需安装任何浏览器或系统字体包。
- **不托管大型二进制附件**（`NG-6`）：导入 `.ics` 硬限 `4 MiB`、导入 `.csv` 硬限 `2 MiB`，均在内存流式解析完成后即刻释放。

---

## 2. 需求追踪（Traceability Matrix）

| 上游来源 | 刚性架构要求摘要 | 本文落点章节 |
| :--- | :--- | :--- |
| **`《02》R1` / `《03》§3`** | 纯 Go 单二进制 `≤ 19.0 MiB`；仅引入 `coder/websocket` (`ISC`), `golang.org/x/image/font/sfnt` (`BSD`) 与 `go:embed` SIL OFL-1.1 中文子集 `.ttf.gz` (`~1.65 MiB`) | `§4.4`、`§6.5.1`、`§9.2` |
| **`《02》R4` / `《03》§4.2`** | `tkg_ical_feeds` 双擎兼容 DDL：定长 `VARCHAR` 索引列、布尔 `TINYINT`、时间 `_ms BIGINT`、可选时间戳 `NULL DEFAULT NULL` | `§4.1` |
| **`《02》R6` / `D9` / `POC-4`** | 零 Chrome 直出 A4 手账与团队周报矢量 PDF（含 `/ToUnicode` CMap 可检索），体积 `< 100 KB`，耗时 `P99 < 35 ms`；`2,000` 任务 + 本周时间块列式快照 Gzip `≤ 25 KB` | `§4.4`、`§5.1.1`、`§6.3`、`§6.5`、`§9.1`、`§10.1 (T-04, T-07, T-08)` |
| **`《02》R7` / `《03》§4.1 & §4.4`** | WS `private` 变更仅单播本人；吊销/降权 `< 5 ms` 断开 WS (`4401/4403`)；`.ics` 仅存 `SHA-256` `token_hash`，带 `private, no-store` + `noindex`；外部 URL 拉取 `.ics` 走 `safenet`；CSV 导出防公式注入 | `§4.1`、`§5.1.4–§5.1.8`、`§6.2`、`§6.4`、`§6.5.4`、`§7`、`§10.2 (X-01..X-08)` |
| **`《02》R8` / `《03》§4.5`** | `L1` 单步操作压入 Per-User 逆操作撤销栈；`> 5` 行 CSV/ICS 批量导入属 `L2` 强制先预览并由 `user_session` 核销；含明文 `tkg_ics_...` 的响应严禁落盘幂等缓存 | `§3.2.3`、`§5.1.5`、`§5.1.8`、`§6.2.4`、`§7.1` |
| **`《02》D7` / `D10`** | 单向只读高熵 Token `.ics` 订阅流替代可写 CalDAV；字段级 64-bit HLC 寄存器 + 工作空间单协程增量广播 | `§4.2`、`§6.1`、`§6.2`、`§6.4` |
| **`《05》§5.2` / `D08`** | 免费云单租户最多 `5` 个活跃只读 `.ics` 订阅源（超限返 `429 TKG_GOV_QUOTA_ICAL_EXCEEDED`）；PDF 导出限频 `30 次/分钟`（超限返 `429 TKG_GOV_RATE_LIMITED`） | `§3.3`、`§5.1.1`、`§7`、`§8.1` |

---

## 3. 领域模型与状态机

### 3.1 持久化与内存态领域模型图（ER Diagram）

```mermaid
erDiagram
    TKG_TENANTS ||--o{ TKG_ICAL_FEEDS : isolates
    TKG_WORKSPACES ||--o{ TKG_ICAL_FEEDS : scopes
    TKG_USERS ||--o{ TKG_ICAL_FEEDS : publishes

    TKG_WORKSPACES ||--o| MEM_WORKSPACE_ROOM : hosts_in_memory
    MEM_WORKSPACE_ROOM ||--o{ MEM_WS_PEER_CONN : multiplexes
    TKG_USERS ||--o{ MEM_USER_UNDO_STACK : maintains_in_memory

    TKG_ICAL_FEEDS {
        varchar32 id PK
        varchar32 tenant_id
        varchar32 workspace_id FK
        varchar32 owner_user_id FK
        varchar128 name
        varchar16 token_prefix
        varchar64 token_hash UK
        varchar32 scope_filter
        varchar32 private_mask_mode
        tinyint include_unscheduled_due
        varchar32 feed_status
        bigint access_count
        bigint last_accessed_at_ms
        bigint revoked_at_ms
        bigint created_at_ms
        bigint updated_at_ms
    }

    MEM_WORKSPACE_ROOM {
        varchar32 workspace_id PK
        bigint latest_team_rev
        int ring_buffer_cap_256
        bigint last_active_ms
    }

    MEM_WS_PEER_CONN {
        varchar32 conn_id PK
        varchar32 user_id
        varchar32 key_id
        varchar32 role
        tinyint allow_private_vault
        int send_queue_cap_64
    }

    MEM_USER_UNDO_STACK {
        varchar64 workspace_user_key PK
        int undo_depth_max_50
        int redo_depth_max_50
        bigint expires_at_ms
    }
```

| 核心实体 / 运行时对象 | 存储介质 | 关键职责与核心不变量 |
| :--- | :---: | :--- |
| **只读日历订阅源 (`ICalFeed`)** | 双擎物理表 `tkg_ical_feeds` (`icf_`) | 绑定单一发布者 `owner_user_id` 与空间 `workspace_id`。明文 `tkg_ics_<32位Base62>` 具备 `190 bits` 密码学熵，库内仅存 `SHA-256(token)`；任何时刻仅能读取该 `owner_user_id` 有权查看的团队事项及本人私密事项（受 `private_mask_mode` 控制，默认脱敏为忙碌占位符）。 |
| **空间协同房间 (`WorkspaceRoom`)** | 服务端有界内存态 | 按 `workspace_id` 懒加载创建，由单一 Go 协程串行驱动连接注册、可见性过滤分发、256 帧团队增量环形缓冲与慢连接剔除；当房间连接数归 `0` 且静默满 `5 分钟` 时自动销毁释放内存。 |
| **用户逆操作双栈 (`UserUndoStack`)** | 服务端有界内存态 | 按 `(tenant_id, workspace_id, user_id)` 隔离存储最近 `50` 步 `L1` 可逆写命令（`TTL = 30 分钟`）；执行撤销时必须校验目标字段当前 HLC 水位等于该命令产生时的 `forward_hlc`，防止误回滚期间他人的并发更新。 |
| **字段级 HLC 向量 (`TaskFieldHLC`)** | 内嵌于任务/时间块记录与纯计算入参 | 将每个可独立编辑业务属性绑定 `64-bit HLC` 时间戳与 `actor_id`，保障离线重连与序格双向桥的无损字段级因果收敛。 |

### 3.2 核心状态机设计

#### 3.2.1 WebSocket 协同连接（`PeerConn`）生命周期状态机

```mermaid
stateDiagram-v2
    [*] --> handshaking : GET /ws/v1/workspaces/:wid 升级握手 (校验 Session 或 Bearer Key)
    handshaking --> catching_up : 鉴权通过且携带 sinceRev > 0
    handshaking --> active_synced : 鉴权通过且 sinceRev == 当前空间最新 teamRev
    catching_up --> active_synced : sinceRev 命中房间 256 帧内存环形缓冲并完成补发
    catching_up --> active_synced : sinceRev 已滑出环形缓冲 -> 下发 catchup_required 引导客户端拉取列式快照
    active_synced --> active_synced : 接收 team 广播帧 / 本人 private 单播帧 / 25s 心跳 ping-pong
    active_synced --> [*] : 客户端正常关闭 (1000 / 1001)
    active_synced --> [*] : 会话登出或 API Key 吊销 < 5ms 即时踢出 (Close 4401)
    active_synced --> [*] : 成员被移出空间或角色/私密权限收紧 < 5ms 即时踢出 (Close 4403)
    active_synced --> [*] : 发送缓冲队列满 64 帧非阻塞背压保护踢出 (Close 4408)
```

#### 3.2.2 只读 `.ics` 订阅源（`ICalFeed`）生命周期状态机

```mermaid
stateDiagram-v2
    [*] --> active : 创建订阅源 (配额校验 <= 5 个, 仅响应一次明文 tkg_ics_... 并落盘 SHA-256)
    active --> active : 外部日历客户端拉取 .ics (校验发布人仍在空间内, 原子递增 access_count)
    active --> active : 用户一键轮换链接 rotate (同记录原子覆写新 token_prefix 与新 token_hash, 旧链接即刻 404)
    active --> revoked : 用户手动吊销订阅源或发布人被移出工作空间
    revoked --> [*] : 终态只读封存 (后续拉取一律返回 404 且不可重新激活)
```

#### 3.2.3 Per-User 逆操作撤销/重做双栈（`UserUndoStack`）状态机

```mermaid
stateDiagram-v2
    [*] --> empty : 会话初始化或闲置满 30 分钟自动过期回收
    empty --> undo_only : 执行 L1 单点写操作 (压入 undoStack, 清空 redoStack)
    undo_only --> undo_only : 继续执行 L1 写操作 (满 50 步淘汰栈底最老记录)
    undo_only --> both_ready : 用户触发 Ctrl+Z 撤销 (HLC 水位校验无并发冲突 -> 执行逆补丁并移入 redoStack)
    both_ready --> empty_undo_redo_only : 撤销完栈内最后一步
    empty_undo_redo_only --> both_ready : 用户触发 Ctrl+Shift+Z 重做
    empty_undo_redo_only --> undo_only : 执行新的正向 L1 写操作 (清空 redoStack)
    both_ready --> undo_only : 重做完 redoStack 最后一步 或 执行新的正向 L1 写操作 (清空 redoStack)
```

### 3.3 状态转换约束矩阵

| 对象 | 当前状态 | 触发动作 | 前置守卫条件 | 目标状态 | 失败返回码 / WS 关闭码 | `details.reason` |
| :--- | :---: | :--- | :--- | :---: | :--- | :--- |
| `PeerConn` | `handshaking` | `collab.ws_connect` | 1. Cookie 握手请求头 `Origin` 与服务端配置精确同源（防 CSWSH）；<br/>2. 有效会话或含 `task:read` 的 `tkg_key_...`；<br/>3. 当前用户并发连接数 `<= 12` | `catching_up / active_synced` | `403 TKG_COLLAB_WS_ORIGIN_FORBIDDEN`<br/>`401 TKG_COLLAB_WS_UNAUTHORIZED`<br/>`429 / WS 4429` | `ORIGIN_MISMATCH_CSWSH_BLOCKED`<br/>`INVALID_CREDENTIAL`<br/>`MAX_CONCURRENT_WS_EXCEEDED` |
| `PeerConn` | `active_synced` | 本机吊销或跨 Pod `acl_rev` 推进 | 匹配失效 `peer.UserID`、`peer.KeyID` 或角色降级 | 断开连接 | `WS Close 4401 / 4403` | `PRINCIPAL_REVOKED_OR_REMOVED` |
| `PeerConn` | `active_synced` | 房间投递增量帧 | `len(peer.sendCh) < 64` | `active_synced`（若满则断开） | `WS Close 4408` | `SLOW_CONSUMER_BACKPRESSURE` |
| `UserUndoStack` | `undo_only / both_ready` | `collab.undo` | 目标实体对应字段 `hlc_ts == cmd.ForwardHLC`（`checklist.toggle` 仅校验该 `chk_` 子项 `hlc_ts` 并重算父任务进度） | `both_ready / empty_undo_redo_only` | `409 TKG_COLLAB_UNDO_STALE_CONFLICT` | `TARGET_MODIFIED_BY_NEWER_HLC` |
| `ICalFeed` | `(新建)` | `codec.create_ical_feed` | 当前租户活跃 `feed_status='active'` 订阅源数量 `< 套餐上限`（免费云 `5` 个） | `active` | `429 TKG_GOV_QUOTA_ICAL_EXCEEDED` | `MAX_ICAL_FEEDS_REACHED` |
| `ICalFeed` | `active` | `GET /public/ical/{token}.ics` | `SHA-256(token)` 命中 `active` 记录，且 `owner_user_id` 当前仍为该 `workspace_id` 有效成员 | `active`（流式输出） | `404 TKG_CODEC_FEED_NOT_FOUND` | `TOKEN_REVOKED_OR_MEMBER_REMOVED` |
| `ICalFeed` | `revoked` | `codec.rotate_ical_feed` | 已吊销终态禁止原地复活，必须显式新建订阅源 | 拒绝 | `409 TKG_CODEC_FEED_ALREADY_REVOKED` | `CANNOT_ROTATE_REVOKED_FEED` |

---

## 4. 数据与存储设计

### 4.1 唯一归属物理表 `tkg_ical_feeds`（前缀 `icf_`）双擎兼容 DDL

严格遵守《03-技术方案》§4.1 与 §4.2 双擎零方言漂移规范：

| 字段名 | MySQL 8.0 类型 | SQLite 类型 | 必填 / 默认值 | CHECK / 正则与业务约束 |
| :--- | :--- | :--- | :--- | :--- |
| `id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` (PK) | `^icf_[0-9a-hjkmnp-tv-z]{20}$` |
| `tenant_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 归属租户 `tnt_...` |
| `workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 归属工作空间 `wsp_...`（`ON DELETE CASCADE`） |
| `owner_user_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 订阅源签发人 `usr_...`（`ON DELETE CASCADE`；成员移出空间时同步级联置 `revoked`） |
| `name` | `VARCHAR(128)` | `VARCHAR(128)` | `NOT NULL` | 订阅源备注名称，如 `"Mac 系统日历订阅"` |
| `token_prefix` | `VARCHAR(16)` | `VARCHAR(16)` | `NOT NULL` | 明文 `tkg_ics_<32位Base62>` 前 12 字符（如 `tkg_ics_7Kp9`），供管理列表安全辨识 |
| `token_hash` | `VARCHAR(64)` | `VARCHAR(64)` | `NOT NULL` (UNIQUE) | 完整明文令牌的小写十六进制 `SHA-256` 摘要（64 字符，`^[0-9a-f]{64}$`），**库内零明文存储** |
| `scope_filter` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'my_all'` | `my_all`（我的团队+私密日程） \| `my_team_only`（仅我的团队日程） \| `workspace_team`（全空间公开团队日程） |
| `private_mask_mode` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'busy_placeholder'` | **私密时间块脱敏模式**：`busy_placeholder`（默认，外部日历仅显示 `个人专注时段（已占用）`） \| `exclude`（彻底隐藏私密块） \| `full_detail`（本人显式开启显示私密标题） |
| `include_unscheduled_due` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 1` | 是否将有截止期但未排入时间块的任务输出为全天 `VEVENT`，`CHECK (IN (0, 1))` |
| `feed_status` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'active'` | `active \| revoked` |
| `access_count` | `BIGINT` | `BIGINT` | `NOT NULL DEFAULT 0` | 外部日历累计拉取次数 |
| `last_accessed_at_ms` | `BIGINT` | `BIGINT` | `NULL DEFAULT NULL` | 最近一次拉取 UTC 毫秒时间戳 |
| `last_client_ua` | `VARCHAR(255)` | `VARCHAR(255)` | `NOT NULL DEFAULT ''` | 最近拉取客户端 `User-Agent` 截断摘要（供用户排查异常订阅设备） |
| `revoked_at_ms` | `BIGINT` | `BIGINT` | `NULL DEFAULT NULL` | 吊销 UTC 毫秒时间戳 |
| `created_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | 创建 UTC 毫秒时间戳 |
| `updated_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | 更新 UTC 毫秒时间戳 |

**MySQL 8.0 幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_ical_feeds (
    id                      VARCHAR(32)  NOT NULL,
    tenant_id               VARCHAR(32)  NOT NULL,
    workspace_id            VARCHAR(32)  NOT NULL,
    owner_user_id           VARCHAR(32)  NOT NULL,
    name                    VARCHAR(128) NOT NULL,
    token_prefix            VARCHAR(16)  NOT NULL,
    token_hash              VARCHAR(64)  NOT NULL,
    scope_filter            VARCHAR(32)  NOT NULL DEFAULT 'my_all',
    private_mask_mode       VARCHAR(32)  NOT NULL DEFAULT 'busy_placeholder',
    include_unscheduled_due TINYINT      NOT NULL DEFAULT 1,
    feed_status             VARCHAR(32)  NOT NULL DEFAULT 'active',
    access_count            BIGINT       NOT NULL DEFAULT 0,
    last_accessed_at_ms     BIGINT       NULL DEFAULT NULL,
    last_client_ua          VARCHAR(255) NOT NULL DEFAULT '',
    revoked_at_ms           BIGINT       NULL DEFAULT NULL,
    created_at_ms           BIGINT       NOT NULL,
    updated_at_ms           BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_icf_token_hash (token_hash),
    KEY idx_icf_tenant_user (tenant_id, workspace_id, owner_user_id, feed_status),
    KEY idx_icf_ws_fk (workspace_id),
    KEY idx_icf_owner_fk (owner_user_id),
    CONSTRAINT chk_icf_scope      CHECK (scope_filter IN ('my_all', 'my_team_only', 'workspace_team')),
    CONSTRAINT chk_icf_mask       CHECK (private_mask_mode IN ('busy_placeholder', 'exclude', 'full_detail')),
    CONSTRAINT chk_icf_inc_due    CHECK (include_unscheduled_due IN (0, 1)),
    CONSTRAINT chk_icf_status     CHECK (feed_status IN ('active', 'revoked')),
    CONSTRAINT chk_icf_acc_cnt    CHECK (access_count >= 0),
    CONSTRAINT fk_icf_tenant      FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_icf_workspace   FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_icf_owner       FOREIGN KEY (owner_user_id) REFERENCES tkg_users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

**SQLite WAL 等价幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_ical_feeds (
    id                      VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id               VARCHAR(32)  NOT NULL,
    workspace_id            VARCHAR(32)  NOT NULL,
    owner_user_id           VARCHAR(32)  NOT NULL,
    name                    VARCHAR(128) NOT NULL,
    token_prefix            VARCHAR(16)  NOT NULL,
    token_hash              VARCHAR(64)  NOT NULL,
    scope_filter            VARCHAR(32)  NOT NULL DEFAULT 'my_all',
    private_mask_mode       VARCHAR(32)  NOT NULL DEFAULT 'busy_placeholder',
    include_unscheduled_due TINYINT      NOT NULL DEFAULT 1,
    feed_status             VARCHAR(32)  NOT NULL DEFAULT 'active',
    access_count            BIGINT       NOT NULL DEFAULT 0,
    last_accessed_at_ms     BIGINT       NULL DEFAULT NULL,
    last_client_ua          VARCHAR(255) NOT NULL DEFAULT '',
    revoked_at_ms           BIGINT       NULL DEFAULT NULL,
    created_at_ms           BIGINT       NOT NULL,
    updated_at_ms           BIGINT       NOT NULL,
    CONSTRAINT uk_icf_token_hash  UNIQUE (token_hash),
    CONSTRAINT chk_icf_scope      CHECK (scope_filter IN ('my_all', 'my_team_only', 'workspace_team')),
    CONSTRAINT chk_icf_mask       CHECK (private_mask_mode IN ('busy_placeholder', 'exclude', 'full_detail')),
    CONSTRAINT chk_icf_inc_due    CHECK (include_unscheduled_due IN (0, 1)),
    CONSTRAINT chk_icf_status     CHECK (feed_status IN ('active', 'revoked')),
    CONSTRAINT chk_icf_acc_cnt    CHECK (access_count >= 0),
    CONSTRAINT fk_icf_tenant      FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_icf_workspace   FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_icf_owner       FOREIGN KEY (owner_user_id) REFERENCES tkg_users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_icf_tenant_user ON tkg_ical_feeds (tenant_id, workspace_id, owner_user_id, feed_status);
CREATE INDEX IF NOT EXISTS idx_icf_ws_fk       ON tkg_ical_feeds (workspace_id);
CREATE INDEX IF NOT EXISTS idx_icf_owner_fk    ON tkg_ical_feeds (owner_user_id);
```

### 4.2 64-bit HLC 寄存器位级编码布局与有符号 `BIGINT` 正序等价性

- **位宽划分**：`[ bit63 .. bit16 : 48-bit UTC 物理毫秒 ] | [ bit15 .. bit0 : 16-bit 单毫秒逻辑计数器 (0..65535) ]`。
- **双库有符号 `BIGINT` 数值序等价性证明**：
  - SQLite 与 MySQL 8.0 的标准 `BIGINT` 均为有符号 64 位整数（最高位 `bit63` 为符号位）。
  - 自 Unix 纪元 `1970-01-01T00:00:00Z` 起，要使 48 位毫秒字段的最高位（即整个 64 位整数的 `bit63`）翻转为 `1`，物理毫秒需达到 `2^47 = 140,737,488,355,328 ms ≈ 4,462.8 年`（即公元 **`6432 年`**）！
  - 因此在公元 `1970 .. 6432` 年间，任意合法 64-bit HLC 时间戳的 `bit63` 恒等于 `0`，在 Go `int64`、SQLite `INTEGER` 与 MySQL `BIGINT` 中的有符号整数大小比较 `< / > / ORDER BY hlc_ts` 与无符号字典序 **`100%` 严格同构**，零溢出转换开销。
- **任务字段级 HLC 向量序列化格式（存储于 `D02` 真实物理列 `tkg_tasks.hlc_map_json`）**：
  - 采用紧凑短键 JSON 对象映射 **11 大独立业务域**（单行仅 `~195 Bytes`）：
    `{"ti":1179823401,"st":1179823499,"pr":1179823401,"ls":1179823401,"as":1179823401,"es":1179823401,"pd":1179823420,"du":1179823450,"pg":1179823499,"br":1179823401,"nt":1179823401}`
  - **11 键短字典固定冻结**：`ti` (`title`), `st` (`status`), `pr` (`priority`), `ls` (`list_id`), `as` (`assignee_user_id`), `es` (`estimate_min`), `pd` (`plan_day_ymd`), `du` (`due_at_ms`), `pg` (`progress_pct`), `br` (`blocked_reason`), `nt` (`notes_md`)。

### 4.3 内存态 `WorkspaceRoom` 与 Per-User 逆操作双栈容量淘汰策略

1. **`WorkspaceRoom` 环形缓冲与空闲驱逐**：
   - 每个房间内嵌固定长度数组 `[256]TeamDeltaEnvelope`（仅缓存 `visibility == 'team'` 的公开增量帧；私密帧不入共享环形缓冲，物理根绝跨用户内存混用），单帧平均 `~320 Bytes`，单房间环形缓冲固定占用 **`~82 KiB`**；
   - 后台每 `60 秒` 扫描 `RoomRegistry`：对 `len(peers) == 0 && nowMs - lastActiveMs > 300_000`（空置满 5 分钟）的房间执行摘除回收。
2. **`UserUndoStack` 双栈环形限额**：
   - 键为 `tenantID + ":" + workspaceID + ":" + userID`；`undoStack` 与 `redoStack` 硬限 `50` 步，单步 `UndoCommand` 仅保存变更前后的标量字段差集（对 `notes_md` 超过 `4 KiB` 的大备注仅保存前 `4 KiB` 或跳过入栈），单用户双栈上限 **`< 32 KiB`**；全局采用分片 LRU（上限 `2,048` 活跃用户桶 + `30 分钟` 滑动过期），总内存封顶 **`< 32 MiB`**。

### 4.4 字符串驻留列式快照（String-Interned Columnar Snapshot）体积预算核算

针对红线 `R6`（**`2,000` 条活跃任务 + 本周时间块 Gzip 载荷 `≤ 25 KB`**），对比普通行式对象数组 JSON 与本文列式驻留格式：

| 编码形态 | `2,000` 任务 + `120` 时间块未压缩字节 | `gzip -6` 压缩后字节 | 是否满足 `R6 (<= 25,600 B)` |
| :--- | :---: | :---: | :---: |
| 传统行式对象 JSON（重复打印 `workspaceId`、`listId`、`status` 字段名与长 ULID） | `~645,000 Bytes` (`630 KB`) | `~84,000 Bytes` (`82 KB`) | ❌ 超标 `3.3 倍` |
| **本文字符串驻留 + 枚举整型化 + 活跃 14 天完结窗口裁剪列式快照** | `~84,000 Bytes` (`82 KB`) | **`~19,200 – 22,500 Bytes` (`~21 KB`)** | ✅ **留有 `> 12%` 安全裕度** |

压缩增益与活跃窗口裁剪来源：
1. **首屏活跃窗口裁剪**：快照仅装载全部未归档且未完结活跃任务 + **近 14 天内已完成 (`done`) 任务**（更早历史完结/已取消任务走 `GET /tasks` 分页懒加载），防止数年陈旧历史撑大首屏；
2. **零重复键名**：`2,000` 行任务共享单一列定义表头，省去 `2,000 × 19 = 38,000` 次 JSON 属性名字符串；
3. **字符串池驻留（`dict[]`）**：空间内重复高频出现的 `list_id`、`user_id`、标签词与序格项目徽章统一驻留一次，行元组内仅存小整数下标；
4. **ULID 公共前缀剥离与相对时间戳**：所有 `tki_` / `tbk_` 省去固定 4 字节前缀；截止时刻编码为相对 `baseEpochSec` 的秒级差值整数，`status` (`0..5`) 与 `priority` (`0..3`) 编码为 `1` 字节数字。

---

## 5. 接口与协议设计

### 5.1 REST / WebSocket / 公开 ICS 协议全表与报文规范

#### 5.1.1 端点汇总矩阵

| 协议与路径 | 风险等级 | 鉴权与权限要求 | 职责摘要 |
| :--- | :---: | :--- | :--- |
| `GET /api/v1/workspaces/{workspaceId}/snapshot` | `L0` | Session / Bearer (`task:read`) | 返回与 `D07` 100% 对齐的字符串驻留列式工作台快照（支持 `u-<actorHash8>` 复合 ETag `304` 与 Gzip） |
| `POST /api/v1/workspaces/{workspaceId}/sync/mutations` | `L1` | Session / Bearer (`task:write`) | 多端弱网/离线恢复后批量提交 11 字段 HLC 变更集（硬封禁跨可见性篡改 `list_id`） |
| `POST /api/v1/workspaces/{workspaceId}/history/undo` | `L1` | Session (`member+`) | 执行当前用户最近一步逆操作撤销（校验字段/检查项 HLC 水位防覆盖他人并发写入） |
| `POST /api/v1/workspaces/{workspaceId}/history/redo` | `L1` | Session (`member+`) | 重做刚撤销的操作 |
| `GET /ws/v1/workspaces/{workspaceId}` | `L0` | Session Cookie（**强制校验同源 `Origin` 防 CSWSH**） / Bearer (`task:read`) | 升级轻量实时协同长连接（`team` 广播，`private` 仅本人单播，本机 `< 5 ms` / 跨 Pod `< 250 ms` 踢出） |
| `GET /api/v1/workspaces/{workspaceId}/ical-feeds` | `L0` | Session (`viewer+`) | 列出本人在当前空间创建的只读 `.ics` 订阅源（仅展示 `tokenPrefix`） |
| `POST /api/v1/workspaces/{workspaceId}/ical-feeds` | `L1` | Session (`viewer+`, **物理禁写幂等响应缓存**) | 创建只读 `.ics` 订阅源（超配额返 `429 TKG_GOV_QUOTA_ICAL_EXCEEDED`），**一次性返回明文 `feedToken`** |
| `POST /api/v1/workspaces/{workspaceId}/ical-feeds/{feedId}/rotate` | `L1` | Session (`viewer+`, **物理禁写幂等响应缓存**) | 轮换订阅令牌，旧链接毫秒级失效，**一次性返回新明文链接（同样禁止幂等缓存落盘！）** |
| `DELETE /api/v1/workspaces/{workspaceId}/ical-feeds/{feedId}` | `L1` | Session (`viewer+`) | 永久吊销该只读 `.ics` 订阅源 |
| `GET /api/v1/public/ical/{feedToken}.ics` | `L0` | 高熵 URL Token `SHA-256` + 独立限流 | 向外部日历流式输出 RFC 5545 `VCALENDAR`（默认私密脱敏，超频返 `429 TKG_GOV_RATE_LIMITED`） |
| `POST /api/v1/workspaces/{workspaceId}/codec/ics/import` | `L1` / `L2` | Session (`sched:write`) | 上传 `.ics` 文件或经 `safenet` 单次拉取外部 HTTPS `.ics`（**统一硬限 `<= 4 MiB`**，跨午夜自动按日切分，`> 5` 条走 `L2` 确认） |
| `GET /api/v1/workspaces/{workspaceId}/codec/pdf/daily-planner` | `L0` | Session / Bearer (`codec:export`) | 零 Chrome 直出 A4「每日 15m 时间块行动手账」矢量中文 PDF（`< 100 KB`，显式 4 参私密守卫） |
| `GET /api/v1/workspaces/{workspaceId}/codec/pdf/weekly-report` | `L0` | Session / Bearer (`codec:export`) | 零 Chrome 直出 A4「团队周执行报告」矢量中文 PDF（物理硬锁 `visibility = 'team'`） |
| `GET /api/v1/workspaces/{workspaceId}/codec/csv/export` | `L0` | Session / Bearer (`codec:export`) | 流式导出带 UTF-8 BOM、显式 4 参私密守卫与 OWASP 全系空白/`\|` 公式转义的 CSV |
| `POST /api/v1/workspaces/{workspaceId}/codec/csv/import` | `L1` / `L2` | Session (`task:write`) | 安全导入 CSV（`<= 2 MiB`、单行 `<= 16 KiB`、列 `<= 32`、`<= 1,000` 行；`> 5` 行走 `L2` 确认） |

#### 5.1.2 字符串驻留列式快照响应结构（`GET /api/v1/workspaces/{workspaceId}/snapshot?weekYmd=20261207`）

- **防串号用户绑定复合 ETag 规则**：响应头 `ETag: "u-9a3f71c2-wrev-1048-phlc-11796950819204-pv-1"`（首段 `actorHash8 = hex(SHA-256(rc.TenantID + ":" + rc.ActorID))[:8]` 物理绑定请求人身份，拼接空间公开修订号 `latest_team_rev`、请求人本人私密域最高 HLC 水位 `user_max_private_hlc` 与 `rc.AllowPrivateInt()`），配合强制响应头 `Cache-Control: private, no-cache` 与 `Vary: Accept-Encoding, Authorization, Cookie`，100% 根绝任何中间层跨账号缓存串号！
- **与 `D07` `NormalizedWorkspaceStore` 100% 一次对齐的完整载荷结构**：

```json
{
  "ok": true,
  "requestId": "req_4f92a81c00d37b11",
  "data": {
    "schemaVer": 1,
    "workspaceId": "wsp_01je9t00000000000001",
    "rev": 1048,
    "teamRev": 1048,
    "serverHlc": "11796950819204",
    "dailyCapacityMin": 360,
    "todayYmd": 20261211,
    "baseEpochSec": 1796688000,
    "enums": {
      "status": ["triage", "todo", "doing", "blocked", "done", "cancelled"],
      "priority": ["p0", "p1", "p2", "p3"],
      "visibility": ["private", "team"],
      "blockKind": ["task_exec", "fixed_event", "focus_buffer"]
    },
    "lists": [
      {
        "id": "lst_01je9t11000000000001",
        "name": "个人私密收集箱",
        "kind": "inbox",
        "visibility": "private",
        "colorHex": "#64748B",
        "iconKey": "inbox",
        "sortKey": "0a",
        "defaultView": "timebox",
        "openCount": 3
      },
      {
        "id": "lst_01je9t11000000000002",
        "name": "Q4 产品上线冲刺",
        "kind": "team",
        "visibility": "team",
        "colorHex": "#4F46E5",
        "iconKey": "rocket",
        "sortKey": "0m",
        "defaultView": "list",
        "openCount": 12
      }
    ],
    "members": [
      {
        "userId": "usr_01je9v00000000000001",
        "displayName": "林晓峰",
        "displayEmail": "Tokeny 统一账号",
        "avatarInitial": "林",
        "role": "owner"
      }
    ],
    "dict": [
      "",
      "lst_01je9t11000000000001",
      "lst_01je9t11000000000002",
      "usr_01je9v00000000000001",
      "商务",
      "Q4冲刺"
    ],
    "pgBadges": [
      null,
      {
        "linkId": "pgl_01je9y2200aabbccdde1",
        "connectionId": "pgc_01je9y0000aabbccdde1",
        "remoteProjectId": "prj_01je900000aabbccdde1",
        "remoteProjectName": "核心网关二期",
        "remoteTaskId": "tsk_01je911111aabbccdde1",
        "remoteWbsBreadcrumb": "二期交付 / 压测验收",
        "remotePlanStartYmd": 20261210,
        "remotePlanEndYmd": 20261212,
        "remoteIsCritical": true,
        "syncState": "active",
        "remoteDeepLinkUrl": "https://phasegrid.tokeny-ai.com/editor/prj_01je900000aabbccdde1?task=tsk_01je911111aabbccdde1"
      }
    ],
    "tasks": {
      "columns": [
        "idSuffix", "title", "statusIdx", "prioIdx", "visIdx", "listStrIdx",
        "assigneeStrIdx", "sortKey", "planDayYmd", "estMin", "focusMin",
        "dueDeltaSec", "progPct", "chkTotal", "chkDone", "tagIdxs",
        "pgBadgeIdx", "flagsMask", "hlcStr"
      ],
      "rows": [
        ["01je9v9900aabbccdde1", "交付网关压测报告", 2, 0, 1, 2, 3, "a0", 20261211, 120, 50, 313200, 50, 4, 2, [4, 5], 1, 3, "11796950819100"],
        ["01je9v9900aabbccdde2", "个人年度体检复查", 1, 1, 0, 1, 3, "a1", 20261211, 60, 0, 302400, 0, 0, 0, [], 0, 0, "11796950819204"]
      ]
    },
    "timeblocks": {
      "columns": ["idSuffix", "taskIdSuffix", "ownerStrIdx", "visIdx", "kindIdx", "title", "dayYmd", "startTick", "endTick", "isLocked"],
      "rows": [
        ["01je9x1100aabbccdde1", "01je9v9900aabbccdde1", 3, 1, 0, "交付网关压测报告", 20261211, 38, 46, 0],
        ["01je9x1100aabbccdde2", "01je9v9900aabbccdde2", 3, 0, 0, "个人年度体检复查", 20261211, 56, 60, 1]
      ]
    }
  }
}
```
> 注：`flagsMask` 位定义：`bit0 = hasPhaseGridLink`，`bit1 = remoteIsCritical`，`bit2 = hasRecurrence`；`pgBadgeIdx == 0` 表示无序格关联；`hlcStr` 以十进制字符串传输防浏览器 JavaScript `Number.MAX_SAFE_INTEGER (2^53 - 1)` 精度截断！

#### 5.1.3 轻量实时协同 WebSocket 帧协议（`/ws/v1/workspaces/{workspaceId}?sinceRev=1046`）

1. **建连握手应答帧（Server -> Client）**：
   ```json
   {
     "type": "hello_ack",
     "workspaceId": "wsp_01je9t00000000000001",
     "latestTeamRev": 1048,
     "allowPrivateVault": true,
     "serverTimeMs": 1796950800125
   }
   ```
2. **增量变更推送帧（Server -> Client，`team` 帧含 `teamRev`，`private` 帧 `teamRev` 为 `0` 仅含 `hlcStr` 且严格仅发给 `ownerUserId` 本人连接）**：
   ```json
   {
     "type": "delta_batch",
     "visibility": "private",
     "teamRev": 0,
     "hlcStr": "11796950851002",
     "actorId": "usr_01je9v00000000000001",
     "events": [
       {
         "event": "tkg.timeblock.upserted",
         "entityId": "tbk_01je9x1100aabbccdde2",
         "payload": {
           "dayYmd": 20261211,
           "startTick": 58,
           "endTick": 62,
           "isLocked": 1
         }
       }
     ]
   }
   ```
3. **环形缓冲溢出追快照通知帧（Server -> Client，当客户端断线过久 `sinceRev` 已滑出最近 256 帧窗口时下发）**：
   ```json
   {
     "type": "catchup_required",
     "reason": "SINCE_REV_OUT_OF_RING_WINDOW",
     "latestTeamRev": 1350
   }
   ```

#### 5.1.4 公开只读 `.ics` 日历订阅流报文规范（`GET /api/v1/public/ical/{feedToken}.ics`）

- **强制安全响应头**：
  - `Content-Type: text/calendar; charset=utf-8`
  - `Cache-Control: private, no-store, max-age=0`
  - `X-Robots-Tag: noindex, nofollow, noarchive`
  - `X-Content-Type-Options: nosniff`
- **RFC 5545 标准输出示例（展示团队时间块原样输出 vs 私密时间块在默认 `busy_placeholder` 模式下自动脱敏为 `个人专注时段（已占用）`）**：

```ics
BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Tokeny//TaskGrid ReadOnly Calendar Feed v1.0//CN
CALSCALE:GREGORIAN
METHOD:PUBLISH
X-WR-CALNAME:事格 TaskGrid · 我的时间块日程
X-WR-TIMEZONE:Asia/Shanghai
REFRESH-INTERVAL;VALUE=DURATION:PT15M
X-PUBLISHED-TTL:PT15M
BEGIN:VTIMEZONE
TZID:Asia/Shanghai
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0800
TZOFFSETTO:+0800
TZNAME:CST
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
UID:tbk_01je9x1100aabbccdde1@taskgrid.tokeny-ai.com
DTSTAMP:20261211T085500Z
DTSTART;TZID=Asia/Shanghai:20261211T093000
DTEND;TZID=Asia/Shanghai:20261211T113000
SUMMARY:[P0] 交付网关压测报告
CLASS:PUBLIC
TRANSP:OPAQUE
STATUS:CONFIRMED
END:VEVENT
BEGIN:VEVENT
UID:priv_9f3c2a1b8e7d6c5a4b3f@taskgrid.tokeny-ai.com
DTSTAMP:20261211T085500Z
DTSTART;TZID=Asia/Shanghai:20261211T140000
DTEND;TZID=Asia/Shanghai:20261211T150000
SUMMARY:个人专注时段（已占用）
CLASS:PRIVATE
TRANSP:OPAQUE
STATUS:CONFIRMED
END:VEVENT
END:VCALENDAR
```
> **隐私加固细节**：注意在 `busy_placeholder` 脱敏模式下，连私密时间块的 `UID` 亦通过 `HMAC-SHA256(feed.token_hash, tbk.id)[:20]` 单向匿名化为 `priv_<hex>@...`，不暴露内部 `tbk_` ULID 时间序特征！

### 5.2 核心 Go 接口精确签名（`hlc`, `sched`, `ports`）

```go
package hlc

// MaxClientDriftMs 允许客户端离线 HLC 超前服务端物理时钟的最大容忍窗口 (60s)。
const MaxClientDriftMs = 60_000

type Timestamp int64

func Pack(physMs int64, logical uint16) Timestamp
func (ts Timestamp) PhysMs() int64
func (ts Timestamp) Logical() uint16

type Clock struct { /* mu sync.Mutex; last Timestamp; physNow func() int64 */ }

func NewClock(physNow func() int64) *Clock
func (c *Clock) Now() Timestamp
// Witness 观测并融合客户端或远端 HLC 水位；若 remote.PhysMs() > serverNow + 60s 返回 ErrClockDriftExceeded。
func (c *Clock) Witness(remote Timestamp) (Timestamp, error)
```

```go
package sched

type TaskFieldKey string

const (
	FieldTitle         TaskFieldKey = "ti"
	FieldStatus        TaskFieldKey = "st"
	FieldPriority      TaskFieldKey = "pr"
	FieldListID        TaskFieldKey = "ls"
	FieldAssigneeID    TaskFieldKey = "as"
	FieldEstimateMin   TaskFieldKey = "es"
	FieldPlanDayYMD    TaskFieldKey = "pd"
	FieldDueAtMs       TaskFieldKey = "du"
	FieldProgressPct   TaskFieldKey = "pg"
	FieldBlockedReason TaskFieldKey = "br"
	FieldNotesMD       TaskFieldKey = "nt"
)

type TaskMergeSnapshot struct {
	TaskID         string
	Visibility     string // "private" | "team"（由创建或 publish-to-team 锁定，禁止经字段级同步跨界篡改！）
	OwnerUserID    string
	Title          string
	Status         string
	Priority       string
	ListID         string
	AssigneeUserID string // 空串代表 NULL 未指派
	EstimateMin    int
	PlanDayYMD     int    // 0 代表 NULL 未指定计划日
	DueAtMs        int64  // 0 代表 NULL 无截止期
	RawProgressPct int    // 参与半格合并的独立原始进度值（避免被 done=100% 覆写破坏结合律）
	BlockedReason  string
	NotesMD        string
	FieldHLC       map[TaskFieldKey]int64
	ActorID        string
}

type FieldConflictNote struct {
	Field        TaskFieldKey `json:"field"`
	WinningActor string       `json:"winningActor"`
	LosingActor  string       `json:"losingActor"`
	LosingValue  string       `json:"losingValue"`
	WinningHLC   int64        `json:"winningHlc"`
	LosingHLC    int64        `json:"losingHlc"`
}

type TaskMergeResult struct {
	Merged            TaskMergeSnapshot
	ChangedFields     []TaskFieldKey
	OverriddenHistory []FieldConflictNote // 当 notes_md 等发生同字段并发覆写时保留败方文本供用户一键找回
}

// MergeTaskHLC 纯计算零 I/O 11 字段 HLC 三路因果半格合并核（专用于多端离线重连合并）。
// listVisLookup 查询目标清单可见性 ("private"|"team")，硬性拦截任何跨可见性修改 FieldListID ("ls") 的请求！
func MergeTaskHLC(
	base *TaskMergeSnapshot,
	local, incoming TaskMergeSnapshot,
	listVisLookup func(listID string) (visibility string, exists bool),
) (TaskMergeResult, error)

// DeriveEffectiveCompletion 纯投影派生函数：仅在落盘或输出 DTO 时根据合并后 Status 派生展示进度与完成时间戳，100% 保护底层半格结合律。
func DeriveEffectiveCompletion(snap TaskMergeSnapshot) (effectiveProgressPct int, completedAtMs *int64)
```

```go
package ports

import (
	"context"
	"io"
	"taskgrid/internal/platform/reqctx"
)

type RoomEvent struct {
	TenantID    string
	WorkspaceID string
	Visibility  string // "team" | "private"
	OwnerUserID string // Visibility == "private" 时必填，严格限制单播目标
	ActorID     string
	HLC         int64
	EventName   string
	EntityID    string
	Payload     any
	UndoCmd     *UndoCommand // 非 nil 时同步压入 ActorID 的 Per-User 逆操作栈
}

type RoomBroadcaster interface {
	// Publish 事务提交后非阻塞发布协同事件（内部对 team 事件分配空间单调 teamRev，对 private 事件仅单播本人）。
	Publish(ev RoomEvent)
	// RevokePrincipal 权限/成员变更或密钥吊销时本机 < 5ms 同步踢出匹配的在线 WebSocket 连接（跨 Pod 同步配合 acl_rev < 250ms 巡检踢出）。
	RevokePrincipal(tenantID, workspaceID, userID, keyID string, closeCode int, reason string)
}

type Exporter interface {
	StreamDailyPlannerPDF(ctx context.Context, rc reqctx.RequestContext, w io.Writer, req DailyPlannerPDFReq) error
	StreamWeeklyReportPDF(ctx context.Context, rc reqctx.RequestContext, w io.Writer, req WeeklyReportPDFReq) error
	StreamTasksCSV(ctx context.Context, rc reqctx.RequestContext, w io.Writer, req ExportCSVReq) error
	StreamReadOnlyICS(ctx context.Context, w io.Writer, feedToken string, clientIP, userAgent string) error
	// RevokeMemberICalFeedsTx 供 D01 移出成员与 D08 离职资产交接在同一写事务内原子吊销该成员在该空间下的全部只读 .ics 订阅源。
	RevokeMemberICalFeedsTx(txCtx context.Context, tenantID, workspaceID, departingUserID string, nowMs int64) (revokedCount int, err error)
}
```

---

## 6. 核心流程与算法

### 6.1 算法 1：64-bit HLC 时钟推进与字段级三路因果合并核（`hlc.Clock` & `sched.MergeTaskHLC`）

#### 6.1.1 含 `60s` 时钟漂移硬保护与逻辑计数防溢出的 HLC 发生器

```go
func Pack(physMs int64, logical uint16) Timestamp {
	return Timestamp((physMs << 16) | int64(logical))
}

func (ts Timestamp) PhysMs() int64   { return int64(ts) >> 16 }
func (ts Timestamp) Logical() uint16 { return uint16(ts & 0xFFFF) }

func (c *Clock) Now() Timestamp {
	c.mu.Lock()
	defer c.mu.Unlock()

	phys := c.physNow()
	lastPhys := c.last.PhysMs()
	if phys > lastPhys {
		c.last = Pack(phys, 0)
		return c.last
	}
	// 物理时钟未推进或发生 NTP 微小回拨：单调递增 16-bit 逻辑计数器
	nextLog := c.last.Logical() + 1
	if nextLog == 0 {
		// 极端单毫秒超过 65,535 次并发事件：物理位安全借位 +1ms（仍远在 60s 漂移阈值内）
		c.last = Pack(lastPhys+1, 0)
		return c.last
	}
	c.last = Pack(lastPhys, nextLog)
	return c.last
}

func (c *Clock) Witness(remote Timestamp) (Timestamp, error) {
	serverPhys := c.physNow()
	remPhys := remote.PhysMs()

	// 【安全防线】：拒绝被系统时间调至未来的恶意/故障客户端锁死服务端 HLC 水位！
	if remPhys-serverPhys > MaxClientDriftMs {
		return 0, ErrClockDriftExceeded // TKG_COLLAB_HLC_DRIFT_EXCEEDED (附 serverPhys 供前端校准偏移)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	lastPhys := c.last.PhysMs()
	maxPhys := maxInt64(serverPhys, maxInt64(lastPhys, remPhys))

	var nextLog uint16
	switch {
	case maxPhys == lastPhys && maxPhys == remPhys:
		nextLog = maxUint16(c.last.Logical(), remote.Logical()) + 1
	case maxPhys == lastPhys:
		nextLog = c.last.Logical() + 1
	case maxPhys == remPhys:
		nextLog = remote.Logical() + 1
	default:
		nextLog = 0
	}
	if nextLog == 0 && maxPhys <= maxInt64(lastPhys, remPhys) {
		maxPhys++
	}
	c.last = Pack(maxPhys, nextLog)
	return c.last, nil
}
```

#### 6.1.2 11 字段三路因果半格合并核、防跨可见性偷渡与结合律保护（`sched.MergeTaskHLC`）

```go
// incomingWins 确定性全序比较器：先比 64-bit HLC 大小，完全相等时按 ActorID ASCII 字节序决胜（保证交换律、结合律与幂等律）。
func incomingWins(localHLC int64, localActor string, incHLC int64, incActor string) bool {
	if incHLC != localHLC {
		return incHLC > localHLC
	}
	return incActor > localActor
}

func MergeTaskHLC(
	base *TaskMergeSnapshot,
	local, incoming TaskMergeSnapshot,
	listVisLookup func(listID string) (string, bool),
) (TaskMergeResult, error) {
	// 【安全红线】：在 POST /sync/mutations 与合并入口硬性封死跨可见性修改 FieldListID ("ls")！
	// 1) 严禁离线将 team 任务移入个人 private 清单私吞资产（返 403 TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN）；
	// 2) 严禁绕过显式 publish-to-team 级联事务直接将 private 任务塞入 team 清单（返 409 TKG_TASK_VISIBILITY_MISMATCH）。
	if incoming.ListID != "" && incoming.ListID != local.ListID {
		targetVis, ok := listVisLookup(incoming.ListID)
		if !ok {
			return TaskMergeResult{}, ErrTargetListNotFound // 404 TKG_TASK_LIST_NOT_FOUND
		}
		if local.Visibility != targetVis {
			if local.Visibility == "team" && targetVis == "private" {
				return TaskMergeResult{}, ErrVisibilityDowngradeForbidden // 403 TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN
			}
			return TaskMergeResult{}, ErrVisibilityMismatch // 409 TKG_TASK_VISIBILITY_MISMATCH
		}
	}

	merged := local
	merged.FieldHLC = make(map[TaskFieldKey]int64, 11)
	for k, v := range local.FieldHLC {
		merged.FieldHLC[k] = v
	}
	var changed []TaskFieldKey
	var conflicts []FieldConflictNote

	allFields := []TaskFieldKey{
		FieldTitle, FieldStatus, FieldPriority, FieldListID,
		FieldAssigneeID, FieldEstimateMin, FieldPlanDayYMD, FieldDueAtMs,
		FieldProgressPct, FieldBlockedReason, FieldNotesMD,
	}

	for _, fk := range allFields {
		locVal := getFieldCanonical(local, fk)
		incVal := getFieldCanonical(incoming, fk)
		locHLC := local.FieldHLC[fk]
		incHLC := incoming.FieldHLC[fk]

		// 情况 1：双端当前值本就完全一致 -> 取较高 HLC 水位即可
		if locVal == incVal {
			if incHLC > locHLC {
				merged.FieldHLC[fk] = incHLC
			}
			continue
		}

		// 情况 2：存在三路公共祖先基线 base -> 精确识别哪一端未改动该字段
		if base != nil {
			baseVal := getFieldCanonical(*base, fk)
			baseHLC := base.FieldHLC[fk]
			incUnchanged := (incVal == baseVal && incHLC <= baseHLC)
			locUnchanged := (locVal == baseVal && locHLC <= baseHLC)

			if incUnchanged {
				continue
			}
			if locUnchanged {
				applyFieldCanonical(&merged, incoming, fk)
				merged.FieldHLC[fk] = incHLC
				changed = append(changed, fk)
				continue
			}
		}

		// 情况 3：双端在离线窗口内同时修改了同一字段 fk 且值不同 -> 按 (HLC, ActorID) 全序裁决
		if incomingWins(locHLC, local.ActorID, incHLC, incoming.ActorID) {
			if fk == FieldNotesMD && len(strings.TrimSpace(locVal)) > 0 {
				conflicts = append(conflicts, FieldConflictNote{
					Field: FieldNotesMD, WinningActor: incoming.ActorID,
					LosingActor: local.ActorID, LosingValue: locVal,
					WinningHLC: incHLC, LosingHLC: locHLC,
				})
			}
			applyFieldCanonical(&merged, incoming, fk)
			merged.FieldHLC[fk] = incHLC
			changed = append(changed, fk)
		} else if fk == FieldNotesMD && len(strings.TrimSpace(incVal)) > 0 {
			conflicts = append(conflicts, FieldConflictNote{
				Field: FieldNotesMD, WinningActor: local.ActorID,
				LosingActor: incoming.ActorID, LosingValue: incVal,
				WinningHLC: locHLC, LosingHLC: incHLC,
			})
		}
	}

	// 若任务本身为 private，守卫指派人仅限空或本人（绝不改动 merged.Visibility 与 merged.RawProgressPct！）
	if merged.Visibility == "private" && merged.AssigneeUserID != "" && merged.AssigneeUserID != merged.OwnerUserID {
		merged.AssigneeUserID = merged.OwnerUserID
	}

	return TaskMergeResult{
		Merged:            merged,
		ChangedFields:     changed,
		OverriddenHistory: conflicts,
	}, nil
}

// DeriveEffectiveCompletion 在落盘写 tkg_tasks 与构建响应 DTO 时纯投影派生：
// 底层保留独立 RawProgressPct 参与半格合并（确保 A[pg=60] -> B[st=done] -> C[st=doing] 乱序合并严格满足结合律！）；
// 当最终合并态 Status == "done" 时派生 progress_pct = 100 且 completed_at_ms = Timestamp(FieldHLC["st"]).PhysMs()；否则置 completed_at_ms = NULL。
func DeriveEffectiveCompletion(snap TaskMergeSnapshot) (int, *int64) {
	if snap.Status == "done" {
		doneMs := hlc.Timestamp(snap.FieldHLC[FieldStatus]).PhysMs()
		return 100, &doneMs
	}
	return clampInt(snap.RawProgressPct, 0, 99), nil
}
```

- **收敛代数性质证明**：11 个独立字段在半格合并算子 `⊔` 下完全正交（无跨字段原地覆写污染），全序对 `(HLC, ActorID)` 严格反对称且传递，故严格满足半格上确界（Join-Semilattice `LUB`）的 **交换律（`A ⊔ B = B ⊔ A`）、结合律（`(A ⊔ B) ⊔ C = A ⊔ (B ⊔ C)`）与幂等律（`A ⊔ A = A`）**；单任务 11 字段合并耗时 **`< 1.8 μs`**。

---

### 6.2 算法 2：`WorkspaceRoom` 防 CSWSH、私密单播路由、多副本 `acl_rev` 踢人与逆操作撤销引擎

#### 6.2.1 Cookie 握手同源防 CSWSH 守卫与跨 Pod `< 250 ms` `acl_rev` 联动

1. **防跨站 WebSocket 劫持（CSWSH）硬守卫**：浏览器对 `ws://` / `wss://` 握手会自动附带 `__Host-tkg_session` Cookie 且不受 CORS 预检限制。因此在调用 `websocket.Accept` 升级协议前，若鉴权凭证来源于 Cookie（或请求携带了 `Origin` 头），必须执行 **`normalizeOrigin(r.Header.Get("Origin")) == cfg.PublicOrigin`** 精确同源比对；缺失或不匹配立即返回 HTTP `403 TKG_COLLAB_WS_ORIGIN_FORBIDDEN`。
2. **本机 `< 5 ms` + 多副本 K8s `< 250 ms` 实时权限吊销闭环**：
   - 本机写请求（移出成员、降级角色、登出、吊销 `tkg_key_...`）在同一事务内递增 `tkg_workspaces.acl_rev = acl_rev + 1`，提交后立即向本 Pod `WorkspaceRoom.revokeCh` 投递高优控制信号，`< 5 ms` 切断连接；
   - 在 `cloud / enterprise` 多副本无 Redis 拓扑下，每个持有活跃 `WorkspaceRoom` 的 Pod 运行单协程 `250 ms` 合并巡检器，批量查询本 Pod 活跃空间的 `(id, rev, acl_rev)`：当发现 `db.acl_rev > room.lastKnownACLRev` 时，立即批量重验房间内在线 `PeerConn` 的现行成员角色与会话/密钥吊销状态，对失效或降权连接即刻发送 `4401 / 4403` 关闭帧，确保跨 Pod 最坏 `< 250 ms` 收敛！

```go
type WorkspaceRoom struct {
	tenantID        string
	workspaceID     string
	latestTeamRev   int64
	lastKnownACLRev int64
	ringBuf         [256]TeamDeltaEnvelope // 物理仅存 visibility == "team" 事件！
	ringCount       int64
	peers           map[string]*PeerConn
	eventCh         chan ports.RoomEvent
	revokeCh        chan revokeSignal // 高优权限吊销控制通道
	aclSyncCh       chan int64        // 跨 Pod 250ms 巡检检测到 acl_rev 推进时触发全房间凭证复核
	joinCh          chan *PeerConn
	leaveCh         chan string
}

func (r *WorkspaceRoom) loop() {
	idleTicker := time.NewTicker(60 * time.Second)
	defer idleTicker.Stop()

	for {
		// 优先响应权限吊销/移出控制帧，确保 < 5ms 极速切断越权连接
		select {
		case sig := <-r.revokeCh:
			r.handleImmediateRevoke(sig)
			continue
		default:
		}

		select {
		case sig := <-r.revokeCh:
			r.handleImmediateRevoke(sig)

		case peer := <-r.joinCh:
			r.peers[peer.connID] = peer
			r.catchUpPeerOnJoin(peer)

		case connID := <-r.leaveCh:
			if p, ok := r.peers[connID]; ok {
				delete(r.peers, connID)
				p.closeOnce()
			}

		case ev := <-r.eventCh:
			if ev.UndoCmd != nil {
				r.undoRegistry.Push(ev.TenantID, ev.WorkspaceID, ev.ActorID, *ev.UndoCmd)
			}
			if ev.Visibility == "private" {
				// 【私密安全红线】：
				// 1. 绝不递增 latestTeamRev（防止其他成员通过公开 rev 跳号侧信道推断某人正在操作私密事项）；
				// 2. 绝不写入共享 ringBuf；
				// 3. 严格仅向 peer.UserID == ev.OwnerUserID && peer.AllowPrivateVault 的连接单播！
				frameBytes := encodePrivateDeltaFrame(ev)
				for _, peer := range r.peers {
					if peer.userID == ev.OwnerUserID && peer.allowPrivateVault {
						r.tryEnqueueOrDropSlow(peer, frameBytes)
					}
				}
			} else {
				// 团队共享事件：推进 latestTeamRev，写入 256 槽环形缓冲并向房间全员广播
				r.latestTeamRev++
				frameBytes := encodeTeamDeltaFrame(r.latestTeamRev, ev)
				r.ringBuf[r.ringCount%256] = TeamDeltaEnvelope{Rev: r.latestTeamRev, RawJSON: frameBytes}
				r.ringCount++
				for _, peer := range r.peers {
					r.tryEnqueueOrDropSlow(peer, frameBytes)
				}
			}

		case <-idleTicker.C:
			if len(r.peers) == 0 && r.isIdleOver(5*time.Minute) {
				r.registry.UnregisterIfIdle(r.workspaceID, r)
				return
			}
		}
	}
}

func (r *WorkspaceRoom) handleImmediateRevoke(sig revokeSignal) {
	for id, peer := range r.peers {
		matchUser := sig.userID != "" && peer.userID == sig.userID
		matchKey := sig.keyID != "" && peer.keyID == sig.keyID
		if matchUser || matchKey {
			delete(r.peers, id)
			// 异步发送标准 WebSocket 4401 / 4403 关闭帧并在 2ms 超时内强制关闭底层 net.Conn
			go peer.CloseWithCode(sig.closeCode, sig.reason)
		}
	}
}

func (r *WorkspaceRoom) tryEnqueueOrDropSlow(peer *PeerConn, frame []byte) {
	select {
	case peer.sendCh <- frame:
	default:
		// 64 帧缓冲已满：绝不阻塞房间主循环拖垮其他正常成员，立即以 4408 剔除慢连接
		delete(r.peers, peer.connID)
		go peer.CloseWithCode(4408, "SLOW_CONSUMER_BACKPRESSURE")
	}
}
```

#### 6.2.2 Per-User 因果安全撤销（`ExecuteUndo`）与多副本命中保障

当用户按下 `Ctrl+Z` 调用 `POST /history/undo` 时：
1. 从该用户的 `UserUndoStack` 弹出栈顶 `cmd`（若栈空则返回 `409 TKG_COLLAB_UNDO_STACK_EMPTY`）；
2. 开启 `s.db.RunInTx` 单写事务校验并发因果水位：
   - **常规任务/时间块字段修改**：校验目标实体被修改字段当前的 `hlc_ts == cmd.ForwardHLC`；若不相等（说明期间同事、序格双向桥或另一设备已对该字段写入了更高 `HLC`），放弃回滚并返回 `409 TKG_COLLAB_UNDO_STALE_CONFLICT`，绝不踩踏他人最新修改；
   - **`checklist.toggle`（微步检查项勾选/取消）专属局部校验规则**：`UndoCommand` **严格仅校验该 `tkg_checklists` 子项自身的 `chk_item.hlc_ts == cmd.ForwardHLC`**（不校验父任务 `progress_pct` 的 HLC，防止同事并发勾选同一任务下另一条子检查项导致本人撤销被误判冲突！），原子翻转该 `chk_` 子项 `is_checked` 后，在同事务内基于当前全部子项最新真值动态重算父任务的 `(checklist_total, checklist_done, progress_pct)`；
3. **`cloud` 多副本模式下跨请求 `Ctrl+Z` 命中保障**：共享 ALB Ingress 对 `/api/v1/workspaces/*` 与 `/ws/v1/workspaces/*` 开启基于会话 Cookie 指纹的一致性哈希亲和路由（Session Affinity），使同一用户的写请求、WS 连接与 `undo/redo` 稳定路由至同一活跃 Pod 内存栈；同时 `D07` 前端 `ClientUndoCommand` 持有完整逆向条件补丁（带 `ifMatchHlc: cmd.ForwardHLC`），即便遭遇 K8s Pod 滚动发版重启导致服务端内存栈清空，前端亦可无缝回退发送带 `ifMatchHlc` 的幂等补偿 `PATCH`，实现 100% 无损撤销体验。

---

### 6.3 算法 3：字符串驻留列式紧凑工作台快照编码器（`BuildColumnarSnapshot`）

```go
type stringInterner struct {
	pool []string
	idx  map[string]int
}

func newStringInterner(capHint int) *stringInterner {
	si := &stringInterner{pool: make([]string, 0, capHint), idx: make(map[string]int, capHint)}
	si.Intern("") // 固定下标 0 为空字符串
	return si
}

func (si *stringInterner) Intern(s string) int {
	if i, ok := si.idx[s]; ok {
		return i
	}
	i := len(si.pool)
	si.pool = append(si.pool, s)
	si.idx[s] = i
	return i
}
```

- **执行管线**：
  1. 在只读并发连接池（SQLite `query_only=1` / MySQL 读连接）读取空间可见 `lists`、脱敏后 `members`、目标周时间块及**活跃窗口裁剪后的任务集合**（强制注入 4 参私密守卫与 14 天完结裁剪谓词：`WHERE tenant_id = ? AND workspace_id = ? AND archived_at_ms IS NULL AND (status NOT IN ('done', 'cancelled') OR completed_at_ms >= ?) AND (visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))`，其中完结窗口阈值为 `nowMs - 14*86400*1000`）；
  2. 单遍扫描记录，将 `list_id`、`assignee_user_id`、`owner_user_id` 及任务 `tags_json` 标签词统一压入 `dict` (`stringInterner`) 转换为整数下标数组 `tagIdxs`，关联的序格只读徽章压入 `pgBadges` 映射为 `pgBadgeIdx`，连同 `sortKey`、`planDayYmd`、`focusMin` 一次编码为 19 列位置元组；
  3. 若请求头 `Accept-Encoding` 包含 `gzip`，直接从 `sync.Pool` 取出预热的 `*gzip.Writer`（Level 6）流式编码写入 HTTP `ResponseWriter`，单次 `2,000` 任务快照序列化 + Gzip 总耗时 `P99 < 4.5 ms`，压缩产物 `~21 KB <= 25 KB`。

---

### 6.4 算法 4：RFC 5545 只读 `.ics` UTF-8 安全折叠流与外部 `.ics` 防炸弹解析器

#### 6.4.1 UTF-8 多字节字符边界安全 75-Octet 折行算法（`writeFoldedICSLine`）

RFC 5545 §3.1 强制要求每行物理字节长度（不含 `\r\n`）不超过 `75 octets`，续行以 `\r\n `（CRLF + 单空格）折叠。若按裸 `75` 字节硬切，极易将一个 3 字节中文字符（如 `专` `0xE4 0xB8 0x93`）拦腰截断，导致 Apple Calendar / Outlook 解析出现乱码替换符 `U+FFFD`！

```go
// writeFoldedICSLine 严格按 <= 75 UTF-8 字节且永不劈裂多字节 Rune 的边界输出 RFC 5545 折叠行。
func writeFoldedICSLine(w io.Writer, rawLine string) error {
	b := []byte(rawLine)
	limit := 75 // 首行上限 75 字节；续行因前置 1 个空格，有效载荷上限为 74 字节
	for len(b) > limit {
		cut := limit
		// 若切点恰好落在 UTF-8 续字节 (10xxxxxx, 即 b[cut]&0xC0 == 0x80)，向左回退至该 Rune 首字节！
		for cut > 0 && (b[cut]&0xC0) == 0x80 {
			cut--
		}
		if _, err := w.Write(b[:cut]); err != nil {
			return err
		}
		if _, err := w.Write([]byte("\r\n ")); err != nil {
			return err
		}
		b = b[cut:]
		limit = 74
	}
	if _, err := w.Write(b); err != nil {
		return err
	}
	_, err := w.Write([]byte("\r\n"))
	return err
}
```

#### 6.4.2 外部只读 `.ics` 导入四重熔断与跨午夜自动按日切分

1. **网络层防 SSRF 与 `4 MiB` 统一流限额**：URL 导入强制调用 `internal/platform/safenet` 客户端发起单次 `GET`（配置 `MaxResponseBodyByte: 4 << 20`，与本地文件上传统一锁死 **`<= 4 MiB`** 硬上限；`cloud` 模式强制 `https://` + `[443, 8443]` 公网单播 IP 直拨、禁 `3xx` 重定向、超时 `10s`）；
2. **折叠炸弹熔断**：流式展开续行时，单条逻辑行超过 `8,192 Bytes` 或总物理行数超过 `100,000` 行立即中止返回 `413 TKG_CODEC_ICS_TOO_LARGE`；
3. **实例条数与 `RRULE` 熔断**：单文件最多提取 `2,000` 个 `VEVENT`；若 `VEVENT` 含 `RRULE`，统一送入 `D03` `sched.ExpandRRule`（限制展开导入窗口 `[today-7d, today+90d]` 且受 `MaxRRuleExpandSteps=2000` 保护）；
4. **跨午夜 `VEVENT` 按空间时区 `00:00` 自动切分与外联净化**：
   - 彻底丢弃 `ATTACH`、`VALARM (AUDIO/URI)`、`IMAGE` 等外部 URI 属性；
   - 将 `[DTSTART, DTEND)` 转换至当前工作空间时区：若事件跨越自然日午夜 `00:00`（如 `2026-12-11 22:00 ~ 2026-12-12 01:30`，单事件最长跨度钳制 `<= 14` 天），自动按每日 `00:00` 切分为多条合法的日内 `fixed_event` 时间块记录：首日 `(day_ymd=20261211, start_tick=88, end_tick=96, external_uid=uid+"#20261211")`、次日 `(day_ymd=20261212, start_tick=0, end_tick=6, external_uid=uid+"#20261212")`，既保证 `end_tick > start_tick` 约束 100% 成立，又支持按 `(owner_user_id, day_ymd, external_uid)` 幂等重复导入零重单。

---

### 6.5 算法 5：纯 Go 零 Chrome PDF 1.4 矢量引擎、`sfnt` 动态子集化与防公式注入 CSV

#### 6.5.1 `sfnt` TrueType 动态字形子集化与 `/ToUnicode` CMap 构建管线

为满足 **单二进制 `≤ 19.0 MiB`（`R1`）** 与 **导出中文矢量手账 PDF `< 100 KB`、`P99 < 35 ms` 且文本可复制检索（`R6`）**：

```mermaid
flowchart LR
    EmbedTTF["go:embed 内置 SIL OFL-1.1 中文子集字体 (~1.65 MiB .ttf.gz 启动一次解压解析)"]
    CollectRunes["1. 扫描待渲染 PDF 全部文本提取唯一 Rune 集合 (通常 180-350 字)"]
    MapGID["2. 查 cmap 表映射 GlyphID 并递归展开复合字形组件 (含 GID 0)"]
    RebuildTables["3. 裁剪切片重建最小 glyf / loca / hmtx / head / hhea / maxp 表 + Flate 压缩 (~32 KB)"]
    BuildCMap["4. 生成 Type0 + CIDFontType2 字典与 /ToUnicode UTF-16BE CMap 流"]
    VectorDraw["5. 绘制 A4 15m 矢量色块网格与 Hex 编码字形指令流 -> 组装 xref 直出 PDF 1.4"]

    EmbedTTF --> CollectRunes --> MapGID --> RebuildTables --> BuildCMap --> VectorDraw
```

核心子集化与 `/ToUnicode` 生成伪代码：

```go
type subsetGlyph struct {
	oldGID uint16
	newGID uint16
	runes  []rune
	rawGlyf []byte
	advWidth uint16
	lsb      int16
}

func BuildSubsetTTFAndToUnicode(parsedFont *PreloadedTTF, usedRunes []rune) (compressedTTF []byte, toUnicodeCMap []byte, runeToNewGID map[rune]uint16, err error) {
	// 1. 始终保留 GID 0 (.notdef)，收集全部命中 Rune 的原始 GID
	oldToRunes := make(map[uint16][]rune, len(usedRunes)+1)
	keepOldGIDs := map[uint16]struct{}{0: {}}
	for _, r := range usedRunes {
		gid := parsedFont.LookupGID(r) // 未收录罕见 Emoji/生僻字平滑回退至 GID 0 绝不崩溃
		keepOldGIDs[gid] = struct{}{}
		if gid != 0 {
			oldToRunes[gid] = append(oldToRunes[gid], r)
		}
	}

	// 2. 递归闭包扫描复合字形 (Composite Glyph: numberOfContours < 0)，将引用的部件 GID 一并纳入集合
	queue := keysOf(keepOldGIDs)
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, compGID := range parsedFont.ComponentGIDs(curr) {
			if _, exists := keepOldGIDs[compGID]; !exists {
				keepOldGIDs[compGID] = struct{}{}
				queue = append(queue, compGID)
			}
		}
	}

	// 3. 按 oldGID 升序重排分配连续紧凑 newGID (0 .. K-1)，重写复合字形内部组件 GID 引用偏移
	sortedOld := sortedUint16s(keepOldGIDs)
	glyphs := make([]subsetGlyph, len(sortedOld))
	oldToNew := make(map[uint16]uint16, len(sortedOld))
	for i, oldID := range sortedOld {
		oldToNew[oldID] = uint16(i)
	}
	runeToNewGID = make(map[rune]uint16, len(usedRunes))
	for i, oldID := range sortedOld {
		raw := parsedFont.SliceAndRemapCompositeGlyf(oldID, oldToNew)
		adv, lsb := parsedFont.HorizontalMetrics(oldID)
		glyphs[i] = subsetGlyph{
			oldGID: oldID, newGID: uint16(i),
			runes: oldToRunes[oldID], rawGlyf: pad4Bytes(raw),
			advWidth: adv, lsb: lsb,
		}
		for _, r := range oldToRunes[oldID] {
			runeToNewGID[r] = uint16(i)
		}
	}

	// 4. 拼装最小 TrueType 6 张核心表 (head, hhea, maxp, hmtx, loca[long format], glyf) 并用 zlib/flate 压缩
	rawSubsetTTF := assembleMinimalTrueTypeTables(parsedFont.HeaderMeta, glyphs)
	compressedTTF = flateCompress(rawSubsetTTF)

	// 5. 生成标准 Adobe /ToUnicode CMap（每 100 条分块 beginbfchar ... endbfchar，支持 UTF-16BE 代理对）
	// 确保用户在 PDF 阅读器复制文字或 Ctrl+F 搜索中文时 100% 精确还原原始 Unicode 字符！
	toUnicodeCMap = flateCompress(buildUTF16BEToUnicodeCMap(glyphs))
	return compressedTTF, toUnicodeCMap, runeToNewGID, nil
}
```

#### 6.5.2 A4 矢量手账与团队周报几何绘图管线

- **物理画布坐标系**：标准 A4 纵向 `595.28 × 841.89 pt`（PDF 原点在左下角，封装顶层辅助坐标函数 `ptY(topOffset) = 841.89 - topOffset` 统一转换为熟悉的左上角向下排版坐标）。
- **「每日 `15m` 时间块行动手账」双栏布局**：
  - **页眉（`36 pt` 高）**：日期标题、专注饱和度矢量胶囊条、空间名（无任何水印！）；
  - **左栏时间轴（宽度 `310 pt`）**：绘制 `07:00 – 22:30` 共 `62` 个 `15m` 刻度网格线（整点实线 `0.5w #E2E8F0`，半点/刻点极细虚线 `[2 2] 0 d`）；对每个时间块计算纵向区间 `yTop, height`，遇重叠块按列均分水平宽度，使用矢量矩形与语义色条（`p0: #DC2626`, `p1: #2563EB`, `p2: #D97706`, `p3: #475569`, `fixed_event: #F1F5F9`）填充，并在块内裁剪输出子集化 `newGID` 十六进制字形串 `<001A002F...> Tj`；
  - **右栏行动区（宽度 `225 pt`）**：Top 3 核心必达事项、扁平微步检查项矢量方框（未完成空心框 `re S`、已完成实心勾线 `m l l S`）、番茄专注实际耗时汇总与底部点阵复盘手写区。
- **导出端显式 4 参私密保险箱 SQL 守卫（`StreamDailyPlannerPDF` & `StreamWeeklyReportPDF`）**：
  - `StreamDailyPlannerPDF`：当导出本人手账（`targetUserID == rc.ActorID`）时，底层查询 `tkg_timeblocks` 与 `tkg_tasks` 强制注入 4 参数 `visibilityGuardSQL`：`WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND day_ymd = ? AND (visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))`（末两参绑定 `rc.ActorID, rc.AllowPrivateInt()`，确保无 `private:access` 的 API Key 无法借导出 PDF 套取本人私密块）；当查看空间其他成员日程（`targetUserID != rc.ActorID`）时，物理硬锁 `AND visibility = 'team'`；
  - `StreamWeeklyReportPDF`（团队周执行报告）：SQL 层无条件硬锁 `AND visibility = 'team'`，确保周报统计卡片、四象限矢量柱状图与成员交付明细中 **100% 不混入任何成员的 `private` 私密事项**。

#### 6.5.3 OWASP 防公式注入安全 CSV 流式编解码（全系空白剥离 + `|` 管道符拦截 + 对称导入门禁）

当导出的 CSV 在 Microsoft Excel / WPS / LibreOffice Calc 中打开时，攻击者不仅会使用 `=`、`+`、`-`、`@`、`|`（DDE 管道执行），还会前置全角空格 `\u3000`、不换行空格 `\u00A0` 或换行/制表符绕过普通 ASCII 空格检查：

```go
// sanitizeCSVCell 严格剥离全系 Unicode 空白并拦截 = / + / - / @ / | / \t / \r / \n 全部公式与 DDE 触发符。
func sanitizeCSVCell(val string) string {
	if val == "" {
		return ""
	}
	// 1. 原始首字节命中控制排版符 (\t, \r, \n) 立即前置单引号转义
	switch val[0] {
	case '\t', '\r', '\n':
		return "'" + val
	}
	// 2. 使用 unicode.IsSpace 剥离一切前导 ASCII/Unicode 空白（含 \u00A0, \u3000, \v, \f 等）防空白绕过！
	trimmedLeft := strings.TrimLeftFunc(val, unicode.IsSpace)
	if len(trimmedLeft) > 0 {
		switch trimmedLeft[0] {
		case '=', '+', '-', '@', '|', '\t', '\r', '\n':
			return "'" + val
		}
	}
	return val
}
```
- **导出（`StreamTasksCSV`）**：首字节固定写入 UTF-8 BOM（`0xEF, 0xBB, 0xBF`），查询 SQL 同样强制绑定 4 参私密守卫 `WHERE tenant_id = ? AND workspace_id = ? AND archived_at_ms IS NULL AND (visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))`（绑定 `rc.ActorID, rc.AllowPrivateInt()`），严禁导出任何他人 `private` 任务；
- **导入（`ImportTasksCSV`）**：
  - 四重体积与维度熔断：单文件硬限 `<= 2 MiB`、**单逻辑行字节长度硬限 `<= 16 KiB`**、**单行列数硬限 `<= 32` 列**、数据总行数 `<= 1,000` 行（任一超限立即中止返回 `413/422`）；
  - 对称净化：自动剥离 BOM 与导出时添加的保护性前导单引号 `'`（若剥离 `'` 后仍命中危险公式字符，在写库或再次导出时保持纯文本语义并过滤除 `\n\t` 外的 C0 控制字符）；
  - 分级风险门禁：有效任务行数 `<= 5` 行按 `L1` 直接入库并压入撤销栈；`> 5` 行严格遵循 `《03》§4.5` 生成 `L2` 批量导入预览提案，强制由 `rc.PrincipalType == "user_session"` 人类会话确认后方可落库。

---

## 7. 权限与安全设计

| 编号 | 攻击面与安全风险 | 刚性拦截规则与工程边界 |
| :---: | :--- | :--- |
| **S-01** | **WebSocket CSWSH 跨站劫持、旁路嗅探他人 `private` 待办或经 `/sync/mutations` 跨可见性私吞任务** | 1. Cookie 握手强制校验精确同源 `Origin`（防 CSWSH）；<br/>2. `private` 事件严格仅向 `peer.UserID == ownerUserID && peer.AllowPrivateVault` 单播，且绝不递增 `latestTeamRev`；<br/>3. `/sync/mutations` 硬性拦截跨可见性改 `list_id`（`team -> private` 返 `403`，`private -> team` 返 `409`）；<br/>4. 快照 `ETag` 首段嵌入 `u-<actorHash8>` 且强制 `Cache-Control: private, no-cache`。 |
| **S-02** | **员工离职/被踢出空间或 API Key 吊销后，本机或其他 K8s Pod 上的 WebSocket 长连接滞留窃听** | 权限变更同事务递增 `tkg_workspaces.acl_rev`：本机经高优 `revokeCh` 在 **`< 5 ms`** 内踢断，跨 Pod 经 `250 ms` 增量巡检器检测 `acl_rev` 推进在 **`< 250 ms`** 内下发 `4401 / 4403` 关闭帧并销毁底层 TCP。 |
| **S-03** | **恶意客户端伪造 `2099 年` HLC 时间戳投毒，导致全空间任务字段永久无法被正常修改** | `hlc.Clock.Witness` 硬校验 `remote.PhysMs() - serverNowMs <= 60,000 ms (60s)`；超限立即拒绝整批同步并返回 `422 TKG_COLLAB_HLC_DRIFT_EXCEEDED` 及服务端校准基准时刻。 |
| **S-04** | **只读 `.ics` 订阅链接泄露、幂等缓存残留明文、搜索引擎收录或大屏暴露私密标题** | 1. Token 具备 `190-bit` 熵，库内仅存 `SHA-256`；**创建（`POST /ical-feeds`）与轮换（`POST /ical-feeds/{id}/rotate`）双双物理豁免幂等响应落盘**；<br/>2. 默认 `private_mask_mode = 'busy_placeholder'`；<br/>3. 强制响应头 `Cache-Control: private, no-store` + `X-Robots-Tag: noindex, nofollow`；<br/>4. 成员移出/离职同事务调用 `ports.Exporter.RevokeMemberICalFeedsTx` 原子吊销。 |
| **S-05** | **通过“从外部 URL 导入 `.ics`”探测云内网元数据 `169.254.169.254` 或内网序格实例（SSRF）** | 外部 `.ics` URL 拉取强制走 `internal/platform/safenet` 双模防 SSRF 客户端（响应上限 `4 MiB`；`cloud` 模式锁死 `https://` + `[443, 8443]`、DNS Pinning 封禁一切私网/CGNAT/链路本地 IP、禁 `3xx` 重定向）。 |
| **S-06** | **畸形 `.ics` / CSV 超宽列炸弹或借 PDF/CSV 导出越权套取私密数据** | 1. `.ics` 导入统一限 `4 MiB`、单行 `<= 8 KiB`、`VEVENT <= 2,000`；CSV 导入限 `2 MiB`、单行 `<= 16 KiB`、列 `<= 32`、行 `<= 1,000`；<br/>2. `StreamDailyPlannerPDF` 与 `StreamTasksCSV` 显式注入 4 参 `visibilityGuardSQL`，限频超限统一返 `429 TKG_GOV_RATE_LIMITED`。 |
| **S-07** | **恶意标题 `"\u3000=cmd..."` 或 `"\|calc"` 经 CSV 导出触发电子表格宏/DDE 执行** | `sanitizeCSVCell` 使用 `unicode.IsSpace` 剥离全系空白并拦截首字符 `\t / \r / \n` 及剥离空白后的 `= / + / - / @ / \|` 前置单引号 `'`。 |

---

## 8. 错误码与故障处理

### 8.1 `TKG_COLLAB_*`、`TKG_CODEC_*` 及关联治理错误码登记表

| 错误码 | HTTP / WS 状态 | `details.reason` | 触发条件 | `retryable` | 客户端处理规范 |
| :--- | :---: | :--- | :--- | :---: | :--- |
| `TKG_COLLAB_WS_ORIGIN_FORBIDDEN` | `403` | `ORIGIN_MISMATCH_CSWSH_BLOCKED` | Cookie 鉴权 WS 握手缺失 `Origin` 或与 `PublicOrigin` 不同源 | `false` | 阻断跨站脚本劫持连接 |
| `TKG_COLLAB_WS_UNAUTHORIZED` | `401` / WS `4401` | `SESSION_OR_KEY_INVALID_OR_REVOKED` | WS 握手无有效凭证，或连接期间会话登出 / API Key 吊销 | `false` | 停止盲目重连，跳转登录或提示凭证失效 |
| `TKG_COLLAB_WS_FORBIDDEN` | `403` / WS `4403` | `NOT_WORKSPACE_MEMBER_OR_DOWNGRADED` | 非空间成员连接，或在线期间被移出空间 / `acl_rev` 权限变更 | `false` | 退出当前空间视图并返回 `/workspace` 列表 |
| `TKG_COLLAB_WS_SLOW_CONSUMER` | WS `4408` | `SEND_QUEUE_FULL_64` | 客户端网络卡死致服务端 64 帧缓冲写满 | `true` | 指数退避重连并自动拉取 `GET /snapshot` 追平 |
| `TKG_COLLAB_WS_CONN_LIMIT` | `429` / WS `4429` | `MAX_12_CONNS_PER_USER_EXCEEDED` | 单用户同空间并发打开超过 `12` 个活跃 WS 标签页 | `true` | 后台非可见标签页主动休眠释放 WS 连接 |
| `TKG_COLLAB_HLC_DRIFT_EXCEEDED` | `422` | `CLIENT_CLOCK_AHEAD_GT_60S` | 客户端提交的离线 HLC 超前服务端物理时间 `> 60s` | `true` | 读取 `details.serverTimeMs` 自动校准本地时钟偏移后重放队列 |
| `TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN` | `403` | `TEAM_TO_PRIVATE_LIST_FORBIDDEN` | `/sync/mutations` 试图将 `team` 任务移入个人 `private` 清单 | `false` | 丢弃非法离线变更并刷新任务权威状态 |
| `TKG_TASK_VISIBILITY_MISMATCH` | `409` | `CROSS_VISIBILITY_LIST_MOVE_BLOCKED` | `/sync/mutations` 试图直接改 `list_id` 将 `private` 任务移入 `team` 清单 | `false` | 提示使用显式“公开至团队 (`publish-to-team`)”动作 |
| `TKG_COLLAB_UNDO_STACK_EMPTY` | `409` | `NO_OPERATION_TO_UNDO_OR_REDO` | 当前用户无更多可撤销/可重做步骤（或已过 30m TTL） | `false` | 置灰顶栏撤销/重做按钮 |
| `TKG_COLLAB_UNDO_STALE_CONFLICT` | `409` | `TARGET_MODIFIED_BY_NEWER_HLC` | 待撤销字段（或该条 `chk_` 子项）已被更高 HLC 并发修改 | `false` | 轻提示“该项已被协作成员更新，为防覆盖已跳过该步撤销” |
| `TKG_CODEC_FEED_NOT_FOUND` | `404` | `ICAL_FEED_MISSING_OR_REVOKED` | `.ics` Token 格式不符、哈希未命中、已吊销或发布人已离组 | `false` | 外部日历停止更新（零敏感信息回显） |
| `TKG_GOV_QUOTA_ICAL_EXCEEDED` | `429` | `MAX_ICAL_FEEDS_REACHED` | 当前租户活跃 `.ics` 订阅源已达上限（免费云 `5` 个，复用 `D08` 配额码） | `false` | 引导吊销不再使用的旧订阅源或轮换现有源 |
| `TKG_CODEC_FEED_ALREADY_REVOKED` | `409` | `CANNOT_ROTATE_REVOKED_FEED` | 对已 `revoked` 的订阅源调用 `rotate` | `false` | 引导新建订阅源 |
| `TKG_CODEC_ICS_TOO_LARGE` | `413` | `ICS_EXCEEDS_4MIB_OR_LINE_LIMIT` | 上传或 URL 拉取 `.ics` `> 4 MiB`、单逻辑行 `> 8 KiB` 或 `VEVENT > 2,000` | `false` | 提示裁剪导出日期范围后重新导入 |
| `TKG_CODEC_ICS_INVALID_FORMAT` | `422` | `MALFORMED_VCALENDAR_STREAM` | 缺失 `BEGIN:VCALENDAR` 或时间戳格式违反 RFC 5545 | `false` | 提示行号与格式错误原因 |
| `TKG_CODEC_ICS_URL_BLOCKED` | `422` | `SAFENET_SSRF_BLOCKED_OR_FETCH_FAILED` | 导入 URL 命中内网/非 HTTPS/非标端口或远端不可达 | `false` | 提示仅支持公网标准 HTTPS (443/8443) 日历地址或改用本地文件上传 |
| `TKG_CODEC_CSV_TOO_LARGE` | `413` | `CSV_EXCEEDS_2MIB_16K_LINE_32_COLS_1000_ROWS` | 上传 CSV `> 2 MiB`、单行 `> 16 KiB`、列数 `> 32` 或数据行 `> 1,000` | `false` | 提示收敛列数并分批导入（单次上限 1,000 行） |
| `TKG_CODEC_CSV_INVALID_HEADER` | `422` | `MISSING_REQUIRED_TITLE_COLUMN` | CSV 表头缺少必填的 `标题 / title` 列或编码损坏 | `false` | 提供一键下载标准 CSV 导入模板 |
| `TKG_CODEC_BATCH_CONFIRM_REQUIRED` | `202` / `403` | `L2_BATCH_IMPORT_REQUIRES_USER_CONFIRM` | `> 5` 行批量导入未带确认提案或由 `mcp_agent` 直接调用提交 | `false` | 前端展开导入差异预览抽屉供人类点击“确认导入” |
| `TKG_GOV_RATE_LIMITED` | `429` | `SLIDING_WINDOW_EXCEEDED` | PDF 导出超 `30 次/分钟` 或公开 `.ics` 拉取超限（复用 `D08` 限流码） | `true` | 按响应头 `Retry-After` 秒数退避重试 |

---

## 9. 性能目标、容量预算与可观测性

### 9.1 性能与体积量化 SLA 矩阵

| 指标项 | P50 目标 | P95 目标 | **P99 / 体积硬红线（Gate 门禁）** | 备注 |
| :--- | :---: | :---: | :---: | :--- |
| 字段级 HLC 三路合并 `sched.MergeTaskHLC`（单任务 11 字段） | `< 0.8 μs` | `< 1.8 μs` | **`< 5.0 μs`** | 纯内存无 I/O |
| 列式工作台快照 `GET /snapshot`（`2,000` 任务 + `120` 时间块） | `< 1.8 ms` | `< 3.8 ms` | **耗时 `< 8.0 ms`，Gzip 体积 `≤ 25.0 KB` (`25,600 B`)** (`R6`) | 含 `gzip.Writer` 流式压缩与 14d 完结裁剪 |
| `WorkspaceRoom` 房间内增量帧分发延迟（`20` 在线成员） | `< 0.1 ms` | `< 0.4 ms` | **`< 1.0 ms`** | 单协程内存通道扇出 |
| 权限吊销 / 成员移出 WebSocket 实时踢断延迟 | `< 0.2 ms` | `< 0.8 ms` | **本机 `< 5.0 ms` / 跨 Pod `< 250 ms`** (`《03》§4.4`) | 本机 `revokeCh` + 跨 Pod `acl_rev` 巡检 |
| 零 Chrome 矢量「每日 15m 时间块手账」PDF 生成（含 300 汉字子集） | `< 8.5 ms` | `< 21.0 ms` | **耗时 `< 35.0 ms`，文件体积 `< 100.0 KB` (`102,400 B`)** (`R6`) | 零外部进程、零临时磁盘文件 |
| 零 Chrome 矢量「团队周执行报告」PDF 生成 | `< 11.0 ms` | `< 24.0 ms` | **耗时 `< 35.0 ms`，文件体积 `< 100.0 KB`** (`R6`) | 同上 |
| 公开只读 `.ics` 日历流生成（`200` 时间块） | `< 1.2 ms` | `< 3.0 ms` | **`< 8.0 ms`** | 流式直写 `ResponseWriter` |

### 9.2 二进制与运行时内存精确预算

- **内嵌字体二进制开销**：`go:embed` 预裁剪常用汉字 + ASCII/符号 SIL OFL-1.1 `.ttf.gz` 占静态二进制 **`~1.65 MiB`**（严格控制在 `《03》§3` 预算内，总二进制 `~17.35 MiB <= 19.0 MiB`）；启动解压后只读字体轮廓表全局驻留 `~2.8 MiB`（全租户零拷贝并发共享）。
- **1,000 并发在线 WebSocket 内存开销**：每个 `PeerConn`（含 `coder/websocket` 读写复用缓冲 + 64 槽指针队列）约 `~12 KiB`，`1,000` 并发长连接 + `200` 活跃 `WorkspaceRoom` 环形缓冲总内存仅 **`~28 MiB`**，轻松运行于 `cloud` 模式 `256 MiB` Pod 限额内。

### 9.3 可观测性指标与安全审计埋点

- **监控指标（`/metrics`）**：
  - `tkg_collab_active_rooms` & `tkg_collab_active_ws_connections`
  - `tkg_collab_ws_kicked_total{code="4401|4403|4408|4429"}`
  - `tkg_collab_hlc_drift_rejected_total`
  - `tkg_collab_snapshot_gzip_bytes_bucket`
  - `tkg_codec_pdf_render_duration_ms{kind="daily_planner|weekly_report"}` & `tkg_codec_pdf_size_bytes`
  - `tkg_codec_ical_feed_requests_total{status="200|404|429"}`
- **不可变审计链事件（写入 `D08` `tkg_audit_logs`）**：创建只读 `.ics` 订阅源（`codec.create_ical_feed`，仅记 `icf_id` 与 `token_prefix`，严禁记明文）、轮换/吊销 `.ics` 订阅源（`codec.rotate_ical_feed` / `codec.revoke_ical_feed`）、执行 `> 5` 行批量 CSV/ICS 导入核销（`codec.batch_import_applied`）。

---

## 10. 测试要点与验收用例矩阵

### 10.1 功能验收用例（`T-01 ~ T-10`）

| 编号 | 测试场景与输入夹具 | 自动化断言标准 |
| :---: | :--- | :--- |
| **T-01** | **11 字段 HLC 三路无损合并与结合律验证**：基于同一 `Base`，A 改 `title/plan_day_ymd/raw_progress=60`，B 改 `status="done"/blocked_reason`，C 以更高 HLC 将 `status` 改回 `"doing"`，对比 `(A ⊔ B) ⊔ C` 与 `A ⊔ (B ⊔ C)` | 两种合并序输出 100% 字节等价（`RawProgressPct` 仍无损保持 `60%`，未被 `done` 投影覆写污染！）；当最终态为 `done` 时派生 `completed_at_ms == Timestamp(FieldHLC["st"]).PhysMs()`，改回 `doing` 时置 `NULL`。 |
| **T-02** | **同字段并发冲突确定性收敛与 `notes_md` 败方快照保留**：A 与 B 离线同时编辑同一任务的 `notes_md` 为不同长文本，分别交换合并顺序 `Merge(Base, A, B)` vs `Merge(Base, B, A)` | 两次调用输出的胜方 `Merged.NotesMD` 100% 字节一致（满足交换律），且 `OverriddenHistory` 完整保留败方文本零丢失。 |
| **T-03** | **Per-User `Ctrl+Z` 撤销与微步检查项局部 HLC 不误杀**：A 勾选子项 `chk_01je9v9900aabbccdd01` → 同事 B 勾选同任务下 `chk_01je9v9900aabbccdd02`（推进父任务进度） → A 按 `Ctrl+Z` 撤销首项 | `ExecuteUndo` 仅校验 `chk_01je9v9900aabbccdd01` 自身 `hlc_ts` 未变，成功撤销并动态重算父任务进度（含第二项已完成比例），零误报冲突！ |
| **T-04** | **`2,000` 任务列式快照全字段对齐、14 天裁剪与 `u-<actorHash8>` ETag 验证**：灌入 2,000 条活跃/近 14 天完结任务 + 500 条 30 天前完结老任务，请求 `/snapshot` | 老完结任务被裁剪排除；响应含 `dailyCapacityMin/todayYmd/lists/members/sortKey/planDayYmd/focusMin/tagIdxs/pgBadgeIdx`，Gzip **`<= 25,600 Bytes`**；不同用户 ETag 首段 `u-<actorHash8>` 物理不同。 |
| **T-05** | **只读 `.ics` 订阅默认脱敏、配额 `429` 与离职事务吊销**：创建满 5 个订阅源再建第 6 个；拉取 `.ics` 后调用 `/rotate` 及 `RevokeMemberICalFeedsTx` | 第 6 个返回 `429 TKG_GOV_QUOTA_ICAL_EXCEEDED`；`busy_placeholder` 下私密块仅显 `个人专注时段（已占用）`；`rotate` 或离职吊销后旧 URL 立即返 `404`。 |
| **T-06** | **RFC 5545 `.ics` 超长中文标题 75-Octet 折行零乱码校验**：任务标题含 60 个汉字（180 UTF-8 字节），流式输出 `.ics` 并用标准 unfolded 解析器还原 | 输出流每一物理行长度严格 `<= 75 Bytes`，全流展开后 `utf8.Valid` 100% 为 `true`，还原标题与原文逐字相等。 |
| **T-07** | **零 Chrome「每日 15m 时间块行动手账」矢量 PDF 导出与 4 参私密守卫验证**：分别用本人 `user_session`、无 `private:access` 的本人 `api_key` 及同事会话导出同一人的每日手账 | 本人会话 PDF `< 100 KB`、`P99 < 35 ms` 且 `/ToUnicode` 可完整提取中文；无 `private:access` 密钥与同事导出的 PDF 中本人 `private` 时间块命中次数严格 `== 0`。 |
| **T-08** | **零 Chrome「团队周执行报告」PDF 私密隔离验证**：空间内含 50 条 `team` 任务与 10 条各成员 `private` 任务（含特征词 `"绝密私事XYZ"`），导出团队周报 PDF | PDF 正常生成 `< 100 KB`，解析提取全文与未压缩对象流断言 `"绝密私事XYZ"` 命中次数 `== 0`。 |
| **T-09** | **CSV 导出 UTF-8 BOM、4 参私密守卫与维度限额验证**：导出含特殊分隔符的 50 条任务并重新导入；另构造 35 列超宽 CSV 测试拦截 | 导出首 3 字节为 `0xEF 0xBB 0xBF` 且零他人 `private` 行；正常文件往返还原 100% 一致；35 列文件立即返回 `413 TKG_CODEC_CSV_TOO_LARGE`。 |
| **T-10** | **外部 `.ics` 跨午夜 `VEVENT` 按日自动切分与 `RRULE` 幂等导入**：上传含 `22:00 ~ 次日 01:30` 跨夜值班及每周例会 `RRULE` 的 `3.5 MiB` `.ics` 连续导入 2 次 | 跨夜事件按空间时区 `00:00` 精确拆分为首日 `[88, 96)` 与次日 `[0, 6)` 两条 `fixed_event`；二次导入因 `uid#YYYYMMDD` 幂等去重产生 `0` 重复块。 |

### 10.2 安全与越权验收用例（`X-01 ~ X-08`）

| 编号 | 攻击向量与红队测试步骤 | 自动化安全断言 |
| :---: | :--- | :--- |
| **X-01** | **WebSocket CSWSH 跨站劫持与跨成员私密事件窃听测试**：① 携带有效 Cookie 但 `Origin: https://evil.example` 握手 WS；② 空间 `owner` U1 与成员 U2 同连 WS，U2 修改 10 条 `private` 任务 | ① 握手在 HTTP 层立即拒绝返 `403 TKG_COLLAB_WS_ORIGIN_FORBIDDEN`；② U1 收到私密帧数 **`== 0`** 且 `latestTeamRev` 不变。 |
| **X-02** | **`/sync/mutations` 离线跨可见性偷渡攻击**：① 成员离线提交将 `team` 任务 `list_id` 改为本人 `private` 清单；② 提交将 `private` 任务 `list_id` 改为 `team` 清单 | ① 硬拦截返回 `403 TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN`；② 硬拦截返回 `409 TKG_TASK_VISIBILITY_MISMATCH`，数据库 `visibility` 与 `list_id` 零篡改。 |
| **X-03** | **成员移出空间 / 吊销 API Key 本机 `< 5 ms` 与跨 Pod `< 250 ms` 踢出测试**：建立活跃 WS 连接后，在本实例及模拟另一实例推进 `acl_rev` 吊销凭证并计时 | 本机 **`< 5 ms`**、跨 Pod **`< 250 ms`** 内发出 WS Close `4401 / 4403` 并切断底层连接，吊销后新广播帧 0 泄露。 |
| **X-04** | **HLC `2099 年` 未来时钟投毒攻击**：构造 `clientHlc = Pack(4102444800000, 0)` 调用 `POST /sync/mutations` | 立即拦截返回 `422 TKG_COLLAB_HLC_DRIFT_EXCEEDED`，服务端全局 `Clock.Now()` 水位未被推高污染。 |
| **X-05** | **外部 `.ics` URL 导入 SSRF 全家桶探测**：在 `cloud` 模式下提交 `http://169.254.169.254/latest/meta-data`、`https://100.100.100.200/latest`、`https://[::ffff:127.0.0.1]:8092/a.ics` 及 `302 -> 内网` 跳板 URL | `safenet` 100% 拦截阻断并返回脱敏 `422 TKG_CODEC_ICS_URL_BLOCKED`，远端内网端口收到 TCP SYN 包数 `== 0`。 |
| **X-06** | **CSV 公式注入全变种测试（含全角空白 `\u3000`、换行与管道符 `\|`）**：创建标题为 `"=cmd..."`、`"\u3000 +SUM(A1)"`、`"\u00A0-2+cmd"`、`"@SUM(1)"`、`" \|calc"`、`"\n=1+1"` 的 6 条任务并导出 CSV | 导出的 6 个单元格首字节 100% 被前置单引号转义为 `"'..."` 安全纯文本。 |
| **X-07** | **创建与轮换 `.ics` 明文 Token 双接口防幂等落盘审计**：分别携带 `X-Idempotency-Key` 调用 `POST /ical-feeds` 与 `POST /ical-feeds/{id}/rotate`，直查 `tkg_ical_feeds` 与 `tkg_idempotency_keys` 全表 | 两张物理表的所有列中检索两次返回的明文 `tkg_ics_...` 字符串，命中次数严格 **`== 0`**。 |
| **X-08** | **`> 5` 行 CSV 批量导入防 `mcp_agent` 自批绕过**：使用 `mcp_agent` 凭证提交 20 行 CSV 并试图直接核销落盘 | 强制拦截在 `L2` 预览态，返回 `403 TKG_CODEC_BATCH_CONFIRM_REQUIRED`，未经人类 `user_session` 确认 `tkg_tasks` 0 新增。 |

### 10.3 并发与极端边界验收用例（`C-01 ~ C-06`）

| 编号 | 并发与极限边界场景 | 自动化稳定性与性能断言 |
| :---: | :--- | :--- |
| **C-01** | **撤销栈并发冲突保护（防误回滚他人成果）**：用户 A 将任务标题从 `V1` 改为 `V2`；100ms 后同事 B 将标题改为 `V3`；随后 A 按下 `Ctrl+Z` 触发 `POST /history/undo` | 服务端检测到当前标题 `hlc_ts > cmd.ForwardHLC`，返回 `409 TKG_COLLAB_UNDO_STALE_CONFLICT`，数据库标题安全保持为 B 的 `V3`。 |
| **C-02** | **慢消费者连接阻塞隔离测试**：同一房间 19 个正常 WS 客户端 + 1 个故意停止读取 Socket 的僵尸客户端，连续广播 200 条增量事件 | 僵尸客户端在积压满 `64` 帧瞬间被 `4408` 非阻塞踢出，其余 19 个正常客户端收帧 P99 延迟 `< 1 ms` 零卡顿。 |
| **C-03** | **50 并发同时请求导出中文矢量手账 PDF（`go test -race`）** | 只读预解析字体表零数据竞争，50 份 PDF 100% 校验合法，`P99 < 35 ms`，无内存泄漏。 |
| **C-04** | **包含罕见 Emoji / 未收录扩展区生僻字 `𰻞` 的 PDF 导出韧性测试** | `LookupGID` 平滑回退至 `.notdef` 占位框，绝不出现数组越界 panic 或损坏 PDF `xref` 偏移表。 |
| **C-05** | **单毫秒超过 `65,535` 次极端脉冲调用 `hlc.Clock.Now()` 溢出边界** | `uint16` 逻辑计数器归零瞬间自动向物理位安全进位 `+1 ms`，生成的 100,000 个时间戳 100% 严格单调递增无重复。 |
| **C-06** | **`.ics` 10 万行折叠炸弹与 `5 MiB` 超大流上传熔断** | 流式读取在阈值处即刻断开并返回 `413 TKG_CODEC_ICS_TOO_LARGE`，单请求堆内存增量 `< 512 KiB`。 |

---

## 11. 缺口收口、假设与待定事项（G / Q 追踪表）

### 11.1 已消解跨文档契约缺口（`G-01 ~ G-05`）

| 编号 | 识别出的潜在契约冲突或安全盲区 | 收口裁决与本文设计落点 | 状态 |
| :---: | :--- | :--- | :---: |
| **G-01** | 若个人 `private` 任务修改也递增工作空间共享 `rev`，同空间成员可通过观察 `rev` 跳号频率推断他人私密活动；若快照 `ETag` 未嵌入请求人指纹，可能存在代理缓存风险 | 1. `WorkspaceRoom` 仅对 `team` 事件递增 `latestTeamRev`；<br/>2. 快照 `ETag` 锁定为 `"u-<actorHash8>-wrev-<teamRev>-phlc-<userMaxPrivHlc>-pv-<vaultBit>"` + `Cache-Control: private, no-cache`。 | **已冻结** |
| **G-02** | JavaScript `Number` 最大安全整数为 `2^53 - 1`，而 64-bit HLC（`(physMs << 16) \| logical`）数值约为 `1.17 × 10^17`（约 `2^57`），若 JSON 直接用数字传输会导致前端低位截断失真！ | 在 `§5.1.2` 与 `§5.1.3` 锁定协议约定：所有 REST / WS JSON 载荷中的 64-bit HLC 水位一律以十进制字符串 `hlcStr` 序列化（前端用 `BigInt(hlcStr)` 比较），Go 与双擎数据库内部保持原生 `int64 / BIGINT`。 | **已冻结** |
| **G-03** | 创建与轮换 `.ics` 订阅源返回一次性明文 `tkg_ics_...`，若接入通用 `X-Idempotency-Key` 落盘缓存会导致数据库泄漏明文凭证 | 对齐 `《03》§4.5`，在 `§5.1.1` 与 `X-07` 明确将 `POST /ical-feeds` 与 `POST /ical-feeds/{id}/rotate` 双双列入幂等响应落盘物理豁免名单。 | **已冻结** |
| **G-04** | 用户被管理员移出团队工作空间或离职交接后，其此前创建的 `.ics` 订阅链接若仍能拉取空间团队任务将造成离职泄密 | 在 `§3.3`、`§4.1` 与 `§5.2` 锁定双重防线：`ports.Exporter.RevokeMemberICalFeedsTx` 在移出/离职同一事务内批量置 `revoked`，且每次拉取 `.ics` 实时关联校验现行成员资格。 | **已冻结** |
| **G-05** | 多端离线 HLC 合并与 `D05` 序格双向桥合并机制的职责边界，以及离线同步跨可见性改 `list_id` 偷渡防护 | `sched.MergeTaskHLC` 专职事格多端 11 字段 HLC 半格合并（硬封禁跨可见性改 `ls` 返 `403/409`，保留 `RawProgressPct` 满足结合律）；`D05` 序格双向桥基于远端 `rev` 使用其自身 `base_state_json` 三路合并，落本地时推进 `hlc_map_json`。 | **已冻结** |

### 11.2 待 M0 POC 验证与后续迭代事项（`Q-01 ~ Q-03`）

| 编号 | 待验证假设或演进议题 | 验证路径 / 默认工程对策 | 目标阶段 |
| :---: | :--- | :--- | :---: |
| **Q-01** | 内置 SIL OFL-1.1 开源中文字体预裁剪字表的最佳字符集范围（如何在 `~1.65 MiB` `.ttf.gz` 体积预算内最大化生僻人名汉字覆盖率） | 在 `M0 POC-4` 选取开源 SIL OFL-1.1 无保留字名（No-RFN）黑体，提取 `GB2312 全集 (6,763 汉字) + 通用规范汉字表常用扩展 + 全套 ASCII/办公几何符号`（约 `7,500` 字形），实测 `.ttf.gz` 压缩体积与剥离符号后总二进制 `<= 19.0 MiB` 裕度。 | `M0 (POC-4)` |
| **Q-02** | `cloud` 模式多副本 K8s 部署下，跨 Pod 的 WebSocket 增量广播、权限踢线与 `Ctrl+Z` 撤销命中一致性 | 无 Redis 架构下：活跃 `WorkspaceRoom` 激活 `250ms` 游标巡检器同步检测 `(rev, acl_rev)`（跨 Pod `< 250ms` 踢出失效连接）；ALB 开启会话哈希亲和路由配合前端 `ifMatchHlc` 逆操作补偿，保障跨请求 `Ctrl+Z` 100% 可用。 | `M2` |
| **Q-03** | Apple iOS / macOS 系统日历对 `webcal://` 刷新间隔的客户端行为差异 | 在 `.ics` 头部同时输出 RFC 7986 标准 `REFRESH-INTERVAL;VALUE=DURATION:PT15M` 与微软/苹果扩展 `X-PUBLISHED-TTL:PT15M`，并在订阅弹窗提示用户可在系统日历设置中选择“每 15 分钟自动刷新”。 | `M3` |
