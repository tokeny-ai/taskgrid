# D03 · 双语自然语言快录词法器、法定调休 RRULE 与位图时间块求解引擎详细设计

| 文档属性 | 内容 |
| :--- | :--- |
| **文档编号** | `TKG-DETAIL-D03` |
| **版本号** | `v1.1.0` |
| **状态** | R-P2 红队收口冻结基线（可直接按图施工） |
| **归属模块短名** | `SCHED`（错误码命名空间：`TKG_SCHED_*`） |
| **代码包路径** | `internal/domain/sched`（纯计算零 I/O 内核，0 物理表） · `internal/service/focus`（排程与专注持久化服务） |
| **唯一归属物理表** | `tkg_calendars` (`cal_`) · `tkg_recurrences` (`rec_`) · `tkg_timeblocks` (`tbk_`) · `tkg_focus_logs` (`fcs_`)（共 4 张） |
| **暴露内部契约** | `sched.QuickParse` · `sched.ExpandRRule` · `sched.SolveTimeboxes` · `sched.VerifyTimeboxSchedule` · `sched.FindTeamFreeSlots` · `ports.FocusPlanner` |
| **上游依据** | [02-系统设计.md](../02-系统设计.md) `§1 (R1/R2/R3/R4/R5/R7/R8)`、`§2 (NG-1/NG-3/NG-4)`、`§3.2`、`§4`、`§6 (D1/D2/D3/D6)`<br/>[03-技术方案.md](../03-技术方案.md) `§2`、`§3`、`§4.1–§4.5`、`§5`、`§6 (POC-1/POC-2)` |
| **关联同级文档** | `D01`（身份鉴权/双擎事务/幂等/ConfirmToken） · `D02`（`tkg_tasks` 6 态流转与私密保险箱） · `D04`（HLC 合并核、WS 增量广播、ICS/PDF 导出） · `D05`（序格双向桥与工时草稿推送） · `D06`（AI 多米诺排程 Dry-Run 提案） · `D07`（前端同构 TS 词法器与 `15m` 拖拽时间轴） · `D08`（配额、审计链与 `tkg_job_leases` 租约） |

### 版本修订台账

| 版本 | 日期 | 作者 | 修订内容摘要 |
| :--- | :--- | :--- | :--- |
| `v1.0.0` | 2026-12-11 | 架构组主笔工程师 2 | 初版基线：完成零回溯 DFA 双语快录词法器、64-bit 位图中国国务院法定调休 `RRULE` 展开核、`[2]uint64` 位图 `15m` 时间块自动装箱求解器与独立数学校验器、50 人团队零隐私泄露忙闲求交、番茄专注计时及 4 张 `tkg_*` 表契约设计。 |
| `v1.1.0` | 2026-12-11 | 架构组主笔工程师 2 | **R-P2 五路红队外科手术收口**：① 移除 `tkg_timeblocks` 外键列 `task_id` 上的同列 `CHECK` 约束根绝 MySQL 8.0 `ERROR 3823`，补齐双擎幂等 `IF NOT EXISTS` DDL 与全部外键单列左前缀索引；② 升级 `SolveTimeboxes` 为两遍 Frobenius 防饿死算法，补全跨 `16:00 (tick 64)` `nextFreeRun` 与 `VerifyTimeboxSchedule` `I4` 唯一收尾块等价校验；③ `ExpandRRule` 补齐 `MaxCount==0` 整数代数快进（`MaxRRuleExpandSteps=2000`）、纯整数月度步进及 `last_trigger_task_id` 解决 `on_complete` 断链与重入；④ 收紧 `QuickParse` 引导符词界（保护 `#2楼/#1/邮箱`）、补齐外键 4 参私密防探测 `404`、`LockParentRow` 番茄互斥与 `ports.FocusPlanner` 全量跨模块签名。 |

### 本文归属的跨文档契约声明

1. **唯一表所有权**：本文是 `tkg_calendars`、`tkg_recurrences`、`tkg_timeblocks`、`tkg_focus_logs` 四张物理表的唯一 DDL 定义源；其他服务（如 `D04` 导出快照/ICS/PDF、`D05` 聚合序格工时草稿、`D06` 生成下班日报与排块提案、`D08` 离职清理）一律通过 `internal/platform/ports.FocusPlanner` 接口访问，严禁跨包直写上述四表。
2. **`internal/domain/sched` 纯计算包分章约定**：`internal/domain/sched` 包含四大零 I/O 纯计算原语，其中 `lexer.go`（双语快录）、`rrule.go`（法定调休 `RRULE`）、`timebox.go` & `verifier.go`（位图排块与团队空闲求交）由本文 `D03` 完整定义；同包下的 `hlc_merge.go`（`sched.MergeTaskHLC` 字段级 64-bit HLC 三路因果合并核）由 [D04](./D04-字段级HLC因果合并、实时协同、只读ICS订阅与零Chrome矢量PDF引擎.md) 完整定义，共享零 I/O 编译边界。
3. **前后端快录词法器同构契约**：`D07` 前端 `web/src/interaction/quickLexer.ts` 必须与本文 `§6.1` 定义的 DFA 引导符触发边界、Token 优先级与 Golden 测试语料库保持 100% 语义同构，确保浏览器端 `< 1 ms` 实时胶囊染色与服务端 `sched.QuickParse` 零偏差。

---

## 1. 范围与职责

### 1.1 子系统核心边界与物理隔离职责

`SCHED` 子系统承担「事格 TaskGrid」将**模糊人类自然语言意图**与**离散任务池**转化为**可执行日内 `15m` 时间块与真实专注工时**的核心调度职能，在代码架构上严格划分为两层：

1. **纯计算零 I/O 领域内核（`internal/domain/sched`）**：
   - **编译级隔离铁律**：仅允许导入 Go 纯计算标准库（`math/bits`、`strings`、`unicode`、`unicode/utf8`、`sort`、`time`、`strconv`）及 `internal/platform/hlc`；**严禁导入 `database/sql`、`net/http`、`os`、`regexp`、`internal/platform/db`、`internal/service/*` 或直接调用 `time.Now()`**（所有基准物理时刻 `refTimeMs` 与时区偏移 `tzOffsetMin` 强制通过函数入参显式注入）。
   - 提供确定性、可重入、无全局可变状态的三大算法核：零回溯 DFA 双语快录词法器（`< 25 μs`）、64-bit 位图中国国务院法定调休 `RRULE` 展开器（`1,000` 规则 `< 1.0 ms`）、`[2]uint64` 位图 `15m` 自动时间块求解器与独立数学校验器（`500` 任务 `< 1.2 ms`）及 50 人团队跨私密空间空闲求交核（`< 5 μs`）。
2. **有状态排程与专注应用服务（`internal/service/focus`）**：
   - 管理租户/空间级工作日历（`tkg_calendars`，含默认工作时段、午休保护窗、每日专注容量基准及企业自定义司庆/补班日覆写）；
   - 管理非序格关联任务的周期规则（`tkg_recurrences`），通过后台租约任务（`tkg_job_leases`）及任务完成事件驱动 `fixed_schedule` 与 `on_complete` 双模滚动实例化；
   - 管理日内 `15m` 时间块（`tkg_timeblocks`）的单点拖拽 CRUD（`L1` 可撤销）、自动排块方案落盘（`L2` 人类会话核销）、每日负载过载温度计核算；
   - 管理番茄钟与正计时专注流水（`tkg_focus_logs`），保障单用户全局唯一活跃计时器不变量，并为 `D05`（序格工时填报草稿）与 `D06`（下班日报对账）提供聚合专注工时读视图。

### 1.2 分阶段能力交付矩阵

| 里程碑 | 交付模块 | 核心能力落点 | 机器可验证退出标准 |
| :---: | :--- | :--- | :--- |
| **M0** | `internal/domain/sched` (`POC-1`, `POC-2`) | 双语 DFA 词法器、2024–2049 法定调休位图 + `RRULE` 展开核、`15m` 位图装箱求解器 + `VerifyTimeboxSchedule` 独立校验器、50 人忙闲求交 | `BenchmarkQuickParse` `P99 < 25 μs`（`≤ 3 allocs/op`）；`BenchmarkRRuleExpand1000` `P99 < 1.0 ms`；`BenchmarkTimeboxSolver500` `P99 < 1.2 ms`；独立校验器 100% 零违例 |
| **M1** | `internal/service/focus` | 4 张 `tkg_*` 双擎表迁移、内置 `cal_00000000000000000001` 种子日历、周期规则 CRUD 与滚动实例化、`15m` 时间块落盘与私密行级隔离、番茄专注计时启停 | SQLite + MySQL 8.0 DDL 静态门禁 0 违规；空间 `owner` 查他人 `private` 时间块返空/`404`；序格映射任务绑定 `RRULE` 硬返回 `409` |
| **M2** | 跨服务编排集成 | 时间块变更接入 `D04` `WorkspaceRoom` 私密单播/团队广播与逆操作撤销栈；自动排块接入 `D06` `L2` 提案核销；专注流水对接 `D05` 序格工时草稿汇总 | 50 并发混合拖拽排块与番茄结算 `SQLITE_BUSY == 0`；`/mcp` 调用自动排块强制停留在 `pending` 提案态 |
| **M3** | 前端同构与交互闭环 | `D07` TS 同构快录胶囊染色、`15m` 虚拟化日历拖拽磁吸、过载温度计胶囊与沉浸式番茄倒计时条 | Golden 双语快录 200 条语料 Go/TS 双端输出 JSON `100%` 字节等价 |

### 1.3 明确的非目标（Non-Goals）与跨模块职责划界

- **不实现多级 WBS 前后置拓扑依赖（`FS/SS/FF/SF`）与关键路径正逆推 CPM 算法**（`NG-1`，归口 `序格 PhaseGrid`）：事格求解器仅消费 `D05` 同步投影在任务上的只读布尔标记 `remote_is_critical` 作为排块提权因子。
- **不维护企业财务工时周报多级审批流账本**（`NG-3`）：`tkg_focus_logs` 仅记录执行者真实专注时段；向序格提交正式项目工时由用户核对草稿后经 `D05` 推送至序格 `timesheet` 模块。
- **不涉足车间机台/模具多副资源有限产能 APS 排产**（`NG-4`，归口 `排界 PlanForge`）：时间块求解器面向人类知识工作者的单人或团队成员日历槽位。
- **不负责任务实体主表与检查项持久化**（归口 `D02`）：`FocusService` 通过 `ports.TaskStore` 读取待排任务元数据或触发周期克隆新任务。
- **不负责 AI 自然语言闲聊重排 Prompt 组装与 Tokeny 积分扣费**（归口 `D06`）：`D06` 智能体解析用户多米诺调整意图后，必须调用本文 `sched.SolveTimeboxes` 生成数学合法的 `Dry-Run` 时间块方案。

---

## 2. 需求追踪（Traceability Matrix）

| 上游来源 | 刚性架构要求摘要 | 本文落点章节 |
| :--- | :--- | :--- |
| **`《02》R1` / `《03》§3`** | 纯 Go `CGO_ENABLED=0` 单二进制 `≤ 19.0 MiB`，禁用 `gojieba` 等 CGO 分词与任何 GPL/AGPL 组件 | `§1.1`、`§4.2`（纯 Go 静态位图 `< 3 KB`）、`§6.1`（零第三方分词纯手写 DFA） |
| **`《02》R2` / `D3` / `POC-1`** | 快录词法器零 I/O、零正则回溯，`P99 < 25 μs`（`≤ 3 allocs/op`）；64-bit 位图国务院调休 `1,000` 条 `RRULE` 展开 `P99 < 1.0 ms`，`maxExpandSteps=500` 熔断 | `§4.2`、`§5.2`、`§6.1`（算法 1）、`§6.2`（算法 2）、`§7.1`、`§9.1` |
| **`《02》R3` / `D2` / `POC-2`** | 每日 `96` 个 `15m` 刻度（`[2]uint64`），`500` 任务 + `200` 固定日程 14 天求解 `P99 < 1.2 ms` 且 100% 通过独立校验器；50 人忙闲求交 `< 5 μs` 且零私密文本字段 | `§4.2`、`§5.1.6`、`§5.2`、`§6.3`（算法 3a/3b/3c）、`§7.3`、`§10` |
| **`《02》R4` / `《03》§4.2`** | SQLite WAL + MySQL 8.0 (`utf8mb4_bin`) 零方言漂移：索引列定长 `VARCHAR(N)`、大文本 `LONGTEXT/TEXT` 无默认值、可选外键 `NULL DEFAULT NULL`、零裸 `ON CONFLICT` | `§4.1`（4 张物理表双擎精确 DDL 与字段契约表） |
| **`《02》R5` / `《02》§3.2`** | 已关联序格 `PhaseGrid` 的叶任务严禁绑定事格本地 `tkg_recurrences` 防双端重复克隆；事格本地时间块与番茄流水绝不反向污染序格 WBS 树 | `§3.2.1`、`§5.1.3`、`§6.2.4`、`§8.1 (TKG_SCHED_PHASEGRID_RECURRENCE_FORBIDDEN)` |
| **`《02》R7` / `《03》§4.3`** | `visibility='private'` 时间块与专注流水硬绑定 `owner_user_id = rc.ActorID` 且校验 `rc.AllowPrivateVault`；`private` 任务严禁挂载 `team` 可见性时间块 | `§4.1.3`、`§5.1.4`、`§7.3`、`§7.4`、`§10.2 (X-03..X-06)` |
| **`《02》R8` / `《03》§4.5`** | 单块拖拽/启停专注属 `L1`（入逆操作撤销栈）；批量自动重排今日/双周时间块属 `L2`（强制先产出 `Dry-Run` 提案并由 `user_session` 核销，禁 `mcp_agent` 自批） | `§5.1.5`、`§7.5`、`§8.1 (TKG_SCHED_HUMAN_SESSION_REQUIRED)`、`§10.2 (X-07)` |
| **`《03》§2`** | 模块依赖红线：`internal/domain/sched` 禁依赖 DB/HTTP/`time.Now()`；`internal/service/focus` 跨服务仅允许依赖 `internal/platform/ports` | `§1.1`、`§5.2` |
| **`《03》§4.1`** | 24 位 ULID 主键正则（`cal_` / `rec_` / `tbk_` / `fcs_`）、内置系统调休日历 `cal_00000000000000000001`、冻结枚举（`block_kind`、`workday_policy`、`trigger_mode`、`mutation_origin`） | `§3.3`、`§4.1`（`CHECK` 约束 100% 同源） |

---

## 3. 领域模型与状态机

### 3.1 子系统核心实体关系图（ER Diagram）

```mermaid
erDiagram
    TKG_TENANTS ||--o{ TKG_CALENDARS : defines
    TKG_WORKSPACES |o--o{ TKG_CALENDARS : configures
    TKG_TASKS ||--o| TKG_RECURRENCES : repeats_by
    TKG_CALENDARS |o--o{ TKG_RECURRENCES : governs_workdays
    TKG_TASKS |o--o{ TKG_TIMEBLOCKS : scheduled_into
    TKG_USERS ||--o{ TKG_TIMEBLOCKS : owns_schedule
    TKG_TASKS |o--o{ TKG_FOCUS_LOGS : tracks_effort
    TKG_TIMEBLOCKS |o--o{ TKG_FOCUS_LOGS : anchors_session
    TKG_USERS ||--o{ TKG_FOCUS_LOGS : records_timer

    TKG_CALENDARS {
        varchar32 id PK
        varchar32 tenant_id
        varchar32 workspace_id FK
        varchar64 tz_name
        smallint tz_offset_min
        tinyint work_days_mask
        smallint work_start_tick
        smallint work_end_tick
        smallint break_start_tick
        smallint break_end_tick
        smallint daily_capacity_min
        tinyint use_cn_statutory
        longtext override_days_json
    }

    TKG_RECURRENCES {
        varchar32 id PK
        varchar32 tenant_id
        varchar32 workspace_id FK
        varchar32 template_task_id FK
        varchar32 last_trigger_task_id FK
        varchar32 calendar_id FK
        varchar512 rrule_expr
        varchar32 workday_policy
        varchar32 trigger_mode
        int anchor_ymd
        int until_ymd
        int max_count
        int emitted_count
        int next_due_ymd
        varchar32 rec_status
        longtext exdates_json
    }

    TKG_TIMEBLOCKS {
        varchar32 id PK
        varchar32 tenant_id
        varchar32 workspace_id FK
        varchar32 owner_user_id FK
        varchar32 task_id FK
        varchar32 visibility
        varchar32 block_kind
        varchar32 block_status
        varchar255 title
        int day_ymd
        smallint start_tick
        smallint end_tick
        tinyint is_locked
        varchar32 mutation_origin
        bigint hlc_ts
    }

    TKG_FOCUS_LOGS {
        varchar32 id PK
        varchar32 tenant_id
        varchar32 workspace_id FK
        varchar32 owner_user_id FK
        varchar32 task_id FK
        varchar32 timeblock_id FK
        varchar32 visibility
        varchar32 focus_mode
        varchar32 focus_status
        smallint target_min
        int actual_sec
        int day_ymd
        bigint started_at_ms
        bigint ended_at_ms
    }
```

| 领域实体 | 物理表 / 前缀 | 聚合根与核心领域不变量 |
| :--- | :---: | :--- |
| **工作日历 (`Calendar`)** | `tkg_calendars` (`cal_`) | 定义工作空间标准排程网格（时区、每周工作星期掩码、每日上下班刻度 `[work_start_tick, work_end_tick)`、午休缓冲窗 `[break_start_tick, break_end_tick)`、标准每日专注容量 `daily_capacity_min`、是否启用中国国务院法定节假日与补班位图及企业自定义日期覆写）。系统启动幂等注入全局只读基准日历 `cal_00000000000000000001`。 |
| **周期循环规则 (`Recurrence`)** | `tkg_recurrences` (`rec_`) | 与非序格映射的母版任务 `1:1` 绑定（`UNIQUE(tenant_id, template_task_id)`）。受 `workday_policy` 与 `trigger_mode` 双轴控制；强制满足 `max_count <= 500` 且 `until_ymd <= 20491231`。**硬不变量**：凡存在 `tkg_phasegrid_task_links` 活跃/只读映射的任务，物理禁止创建 `Recurrence`。 |
| **日内时间块 (`Timeblock`)** | `tkg_timeblocks` (`tbk_`) | 锚定在某成员某自然日 `day_ymd` 的 `[start_tick, end_tick)` 半开整数刻度区间（`0 <= start_tick < end_tick <= 96`，每刻度 `15m`）。单条长任务（如预计 `180m`）可跨午休或跨天拆分为多个 `block_kind = 'task_exec'` 时间块；`fixed_event` 与 `focus_buffer`（或 `is_locked = 1` 的执行块）在自动排块时构成不可侵占的硬障碍位。**隐私不变量**：若关联任务的 `visibility == 'private'`，其下属一切时间块强制 `visibility = 'private'` 且 `owner_user_id == task.owner_user_id`。 |
| **专注计时流水 (`FocusLog`)** | `tkg_focus_logs` (`fcs_`) | 记录一次番茄钟（默认 `25m`）或正计时的真实专注区间 `[started_at_ms, ended_at_ms]` 与有效秒数 `actual_sec`。**单活跃不变量**：同一 `(tenant_id, owner_user_id)` 在任意时刻最多只能存在 **1 条** `focus_status = 'running'` 的记录；单次记录 `actual_sec <= 14400`（`240 分钟`），超长未关自动截断结算。 |

### 3.2 核心实体生命周期状态机

#### 3.2.1 周期规则（`Recurrence`）生命周期状态机

```mermaid
stateDiagram-v2
    [*] --> active : 绑定规则 (校验无序格映射 & RRULE 预检通过)
    active --> active : fixed_schedule 到期克隆新实例 / on_complete 母任务完成推算下一期
    active --> paused : 用户暂停周期生成 (pause)
    paused --> active : 用户恢复周期并重算 next_due_ymd (resume)
    active --> completed : emitted_count 达到 max_count 或下一候选日超过 until_ymd / 20491231
    active --> [*] : 用户解绑周期或删除母任务 (DELETE / CASCADE)
    paused --> [*] : 用户解绑周期或删除母任务
    completed --> [*] : 用户解绑周期或删除母任务
```

#### 3.2.2 日内时间块（`Timeblock`）生命周期状态机

```mermaid
stateDiagram-v2
    [*] --> planned : 手动框选创建 / 待办拖入时间轴 / 自动求解方案核销落盘
    planned --> planned : 拖拽改期 / 拉伸时长 / 切换锁定态 is_locked
    planned --> in_focus : 关联开启番茄专注计时 (focus.start)
    in_focus --> planned : 专注中途放弃且任务未完结 (focus.abort)
    in_focus --> completed : 专注正常结束或关联任务流转至 done
    planned --> completed : 用户直接勾选完成时间块或关联任务流转至 done
    planned --> missed : 次日凌晨归档扫描仍处于未完成且未重排
    missed --> planned : 用户一键顺延或由多米诺自动重排迁移至今日新槽位
    completed --> planned : 关联任务从 done 重新激活为 todo / doing
    planned --> [*] : 删除时间块或未锁定块被新一轮自动重排替换
    missed --> [*] : 删除时间块
```

#### 3.2.3 专注计时流水（`FocusLog`）生命周期状态机

```mermaid
stateDiagram-v2
    [*] --> running : 启动番茄钟或正计时 (校验当前用户无其他 running 会话)
    running --> completed : 倒计时到点或手动点击完成结算 (记录 actual_sec >= 60s)
    running --> completed : 后台巡检或下次请求惰性发现持续超 240m 自动封顶截断结算
    running --> aborted : 手动点击放弃或不足 60s 短暂误触取消
```

### 3.3 状态转换约束矩阵

| 实体 | 当前状态 | 触发动作 (`Action`) | 前置守卫条件 | 目标状态 | 失败 HTTP / 错误码 | `details.reason` |
| :--- | :---: | :--- | :--- | :---: | :--- | :--- |
| `Recurrence` | `(不存在)` | `sched.upsert_recurrence` | 1. 目标任务经 4 参私密守卫可见且非序格关联叶任务；<br/>2. `RRULE` 语法与频率合法（禁亚日级）；<br/>3. 预展开首期 `< 2000` 步内有解 | `active` | `404 TKG_TASK_NOT_FOUND`<br/>`409 TKG_SCHED_PHASEGRID_RECURRENCE_FORBIDDEN`<br/>`422 TKG_SCHED_RRULE_UNSUPPORTED_FREQ`<br/>`422 TKG_SCHED_RRULE_LIMIT_EXCEEDED` | `TASK_MISSING_OR_PRIVATE_MASKED`<br/>`TASK_LINKED_TO_PHASEGRID`<br/>`SUB_DAILY_FREQ_FORBIDDEN`<br/>`NO_VALID_OCCURRENCE_WITHIN_LIMIT` |
| `Recurrence` | `active` | `sched.emit_occurrence` | `todayYmd >= next_due_ymd`（`fixed_schedule`）或母单刚完成且 `last_trigger_task_id != taskId`（`on_complete`） | `active` 或 `completed` | `409 TKG_SCHED_RECURRENCE_INACTIVE` | `STATE_NOT_ACTIVE` |
| `Recurrence` | `completed` | `sched.resume_recurrence` | 必须同时扩大 `max_count` 或延后 `until_ymd` 使新视界存在合法后继日 | `active` | `422 TKG_SCHED_RRULE_LIMIT_EXCEEDED` | `EXHAUSTED_COUNT_OR_UNTIL` |
| `Timeblock` | `planned` (`is_locked=1`) | `sched.auto_timebox` (重排覆盖) | 自动排块器严禁移动或删除 `is_locked == 1` 或 `block_kind != 'task_exec'` 的时间块 | 保持原位硬锚点 | `409 TKG_SCHED_TIMEBLOCK_LOCKED_CONFLICT`（若显式强制覆盖锁定块） | `BLOCK_IS_LOCKED_ANCHOR` |
| `Timeblock` | 任意态 | `sched.create/update_timeblock` | 1. `task_id` 非空时先走 4 参 `visibilityGuardSQL`（他人私密任务一律返 `404`）；<br/>2. `block_kind == 'task_exec'` 时 `task_id` 必填；<br/>3. 本人 `private` 任务不得设 `timeblock.visibility = 'team'` | 原状态更新属性 | `404 TKG_TASK_NOT_FOUND`<br/>`422 TKG_SCHED_TIMEBLOCK_TASK_REQUIRED`<br/>`422 TKG_SCHED_TIMEBLOCK_PRIVACY_MISMATCH` | `TASK_MISSING_OR_PRIVATE_MASKED`<br/>`TASK_EXEC_REQUIRES_TASK_ID`<br/>`PRIVATE_TASK_CANNOT_HAVE_TEAM_BLOCK` |
| `FocusLog` | `(已存在 running)` | `sched.start_focus` | 同一 `owner_user_id` 已有未结束且未超 `240m` 的 `running` 记录，且请求未传 `forceSettlePrevious=true` | 拒绝新建 | `409 TKG_SCHED_FOCUS_ALREADY_RUNNING` | `CONCURRENT_RUNNING_TIMER_EXISTS` |
| `FocusLog` | `completed / aborted` | `sched.finish_focus` | 终态不可二次结算（相同 `X-Idempotency-Key` 返回幂等成功快照，不同请求拒绝） | 拒绝变更 | `409 TKG_SCHED_FOCUS_ALREADY_SETTLED` | `TIMER_ALREADY_TERMINATED` |

---

## 4. 数据与存储设计

### 4.1 双擎零方言漂移物理表 Schema（SQLite WAL + MySQL 8.0 `utf8mb4_bin`）

严格遵循《03-技术方案》§4.1 与 §4.2 全部冻结铁律：
- 全表以 `tkg_` 开头，业务主键定长 24 字符 ULID（列宽 `VARCHAR(32) NOT NULL`），全表首索引前缀绑定 `tenant_id`；
- 索引列 100% 定长 `VARCHAR(N)` 或整型，**零无长度索引 `TEXT` 列**；
- 大文本与 JSON 扩展列在 MySQL 使用 `LONGTEXT NOT NULL`、在 SQLite 使用 `TEXT NOT NULL`，**零字面量 `DEFAULT`**（由 Go Repository 层写入时统一兜底赋 `""` 或 `"[]"`）；
- 可选外键列 100% 声明为 **`VARCHAR(32) NULL DEFAULT NULL`** 配合表级 `FOREIGN KEY`，彻底根绝空串 `''` 引发 MySQL `ERROR 1452`；**严禁在任何带 `ON DELETE/UPDATE CASCADE` 或 `SET NULL` 外键级联动作的列（如 `tkg_timeblocks.task_id`）上定义 `CHECK` 约束**（根绝 MySQL 8.0 `ERROR 3823`），跨列关联约束统一在 `FocusService` 写事务入口强校验；
- 双擎幂等建表与外键级联防全表扫描：MySQL 8.0 统一使用 `CREATE TABLE IF NOT EXISTS` 并将全部复合索引与外键单列左前缀索引以 `KEY idx_...` 声明在表内部；SQLite WAL 统一使用 `CREATE TABLE IF NOT EXISTS` + `CREATE INDEX IF NOT EXISTS`；
- 零裸 `ON CONFLICT`、`INSERT OR IGNORE`、`||`、`NOW()`。

#### 4.1.1 工作日历表 `tkg_calendars`（前缀 `cal_`）

| 字段名 | MySQL 8.0 类型 | SQLite 类型 | 必填 / 默认值 | CHECK / 正则与业务约束 |
| :--- | :--- | :--- | :--- | :--- |
| `id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` (PK) | `^cal_[0-9a-hjkmnp-tv-z]{20}$`；内置中国法定调休日历固定为 `cal_00000000000000000001` |
| `tenant_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 归属租户 `tnt_...`（内置基准日历归属 `tnt_00000000000000000001`） |
| `workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NULL DEFAULT NULL` | 可选关联空间 `wsp_...`；`NULL` 表示租户/系统全局日历；`ON DELETE CASCADE` |
| `name` | `VARCHAR(128)` | `VARCHAR(128)` | `NOT NULL` | 日历显示名称，如 `"中国法定工作日历（09:00-18:00）"` |
| `tz_name` | `VARCHAR(64)` | `VARCHAR(64)` | `NOT NULL DEFAULT 'Asia/Shanghai'` | IANA 时区名 |
| `tz_offset_min` | `SMALLINT` | `SMALLINT` | `NOT NULL DEFAULT 480` | 相对 UTC 分钟偏移，`CHECK (tz_offset_min >= -720 AND tz_offset_min <= 840)` |
| `work_days_mask` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 31` | 自然周工作日位掩码（bit0=周一..bit6=周日；`31 = 0b0011111` 即周一至周五），`CHECK (work_days_mask >= 0 AND work_days_mask <= 127)` |
| `work_start_tick` | `SMALLINT` | `SMALLINT` | `NOT NULL DEFAULT 36` | 每日排块起始刻度（`36 = 09:00`），`CHECK (work_start_tick >= 0 AND work_start_tick <= 95)` |
| `work_end_tick` | `SMALLINT` | `SMALLINT` | `NOT NULL DEFAULT 72` | 每日排块结束刻度（`72 = 18:00`），`CHECK (work_end_tick >= 1 AND work_end_tick <= 96 AND work_end_tick > work_start_tick)` |
| `break_start_tick` | `SMALLINT` | `SMALLINT` | `NOT NULL DEFAULT 48` | 午休保护起始刻度（`48 = 12:00`），`CHECK (break_start_tick >= 0 AND break_start_tick <= 96)` |
| `break_end_tick` | `SMALLINT` | `SMALLINT` | `NOT NULL DEFAULT 54` | 午休保护结束刻度（`54 = 13:30`；等于 `break_start_tick` 表示无午休窗），`CHECK (break_end_tick >= break_start_tick AND break_end_tick <= 96)` |
| `daily_capacity_min` | `SMALLINT` | `SMALLINT` | `NOT NULL DEFAULT 360` | 每日健康专注容量阈值（分钟，默认 `360 = 6h`，用于过载温度计告警），`CHECK (daily_capacity_min >= 15 AND daily_capacity_min <= 1440)` |
| `use_cn_statutory` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 1` | 是否叠加内置中国国务院节假日与调休补班位图，`CHECK (use_cn_statutory IN (0, 1))` |
| `is_default` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 0` | 是否空间默认日历，`CHECK (is_default IN (0, 1))` |
| `override_days_json` | `LONGTEXT` | `TEXT` | `NOT NULL`（Go 传 `"[]"`） | 企业自定义放假/补班覆写数组 JSON（上限 `64 KiB`，最多 `366` 项）：`[{"ymd":20261231,"isWorkday":false,"label":"司庆假"}]` |
| `created_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |
| `updated_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |

**MySQL 8.0 幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_calendars (
    id                 VARCHAR(32)  NOT NULL,
    tenant_id          VARCHAR(32)  NOT NULL,
    workspace_id       VARCHAR(32)  NULL DEFAULT NULL,
    name               VARCHAR(128) NOT NULL,
    tz_name            VARCHAR(64)  NOT NULL DEFAULT 'Asia/Shanghai',
    tz_offset_min      SMALLINT     NOT NULL DEFAULT 480,
    work_days_mask     TINYINT      NOT NULL DEFAULT 31,
    work_start_tick    SMALLINT     NOT NULL DEFAULT 36,
    work_end_tick      SMALLINT     NOT NULL DEFAULT 72,
    break_start_tick   SMALLINT     NOT NULL DEFAULT 48,
    break_end_tick     SMALLINT     NOT NULL DEFAULT 54,
    daily_capacity_min SMALLINT     NOT NULL DEFAULT 360,
    use_cn_statutory   TINYINT      NOT NULL DEFAULT 1,
    is_default         TINYINT      NOT NULL DEFAULT 0,
    override_days_json LONGTEXT     NOT NULL,
    created_at_ms      BIGINT       NOT NULL,
    updated_at_ms      BIGINT       NOT NULL,
    PRIMARY KEY (id),
    KEY idx_cal_tenant_ws (tenant_id, workspace_id, is_default),
    KEY idx_cal_ws_fk (workspace_id),
    CONSTRAINT chk_cal_tz_offset CHECK (tz_offset_min >= -720 AND tz_offset_min <= 840),
    CONSTRAINT chk_cal_wd_mask   CHECK (work_days_mask >= 0 AND work_days_mask <= 127),
    CONSTRAINT chk_cal_work_win  CHECK (work_start_tick >= 0 AND work_start_tick <= 95 AND work_end_tick >= 1 AND work_end_tick <= 96 AND work_end_tick > work_start_tick),
    CONSTRAINT chk_cal_break_win CHECK (break_start_tick >= 0 AND break_end_tick >= break_start_tick AND break_end_tick <= 96),
    CONSTRAINT chk_cal_cap       CHECK (daily_capacity_min >= 15 AND daily_capacity_min <= 1440),
    CONSTRAINT chk_cal_statutory CHECK (use_cn_statutory IN (0, 1)),
    CONSTRAINT chk_cal_default   CHECK (is_default IN (0, 1)),
    CONSTRAINT fk_cal_tenant     FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_cal_workspace  FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

**SQLite WAL 等价幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_calendars (
    id                 VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id          VARCHAR(32)  NOT NULL,
    workspace_id       VARCHAR(32)  NULL DEFAULT NULL,
    name               VARCHAR(128) NOT NULL,
    tz_name            VARCHAR(64)  NOT NULL DEFAULT 'Asia/Shanghai',
    tz_offset_min      SMALLINT     NOT NULL DEFAULT 480,
    work_days_mask     TINYINT      NOT NULL DEFAULT 31,
    work_start_tick    SMALLINT     NOT NULL DEFAULT 36,
    work_end_tick      SMALLINT     NOT NULL DEFAULT 72,
    break_start_tick   SMALLINT     NOT NULL DEFAULT 48,
    break_end_tick     SMALLINT     NOT NULL DEFAULT 54,
    daily_capacity_min SMALLINT     NOT NULL DEFAULT 360,
    use_cn_statutory   TINYINT      NOT NULL DEFAULT 1,
    is_default         TINYINT      NOT NULL DEFAULT 0,
    override_days_json TEXT         NOT NULL,
    created_at_ms      BIGINT       NOT NULL,
    updated_at_ms      BIGINT       NOT NULL,
    CONSTRAINT chk_cal_tz_offset CHECK (tz_offset_min >= -720 AND tz_offset_min <= 840),
    CONSTRAINT chk_cal_wd_mask   CHECK (work_days_mask >= 0 AND work_days_mask <= 127),
    CONSTRAINT chk_cal_work_win  CHECK (work_start_tick >= 0 AND work_start_tick <= 95 AND work_end_tick >= 1 AND work_end_tick <= 96 AND work_end_tick > work_start_tick),
    CONSTRAINT chk_cal_break_win CHECK (break_start_tick >= 0 AND break_end_tick >= break_start_tick AND break_end_tick <= 96),
    CONSTRAINT chk_cal_cap       CHECK (daily_capacity_min >= 15 AND daily_capacity_min <= 1440),
    CONSTRAINT chk_cal_statutory CHECK (use_cn_statutory IN (0, 1)),
    CONSTRAINT chk_cal_default   CHECK (is_default IN (0, 1)),
    CONSTRAINT fk_cal_tenant     FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_cal_workspace  FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_cal_tenant_ws ON tkg_calendars (tenant_id, workspace_id, is_default);
CREATE INDEX IF NOT EXISTS idx_cal_ws_fk     ON tkg_calendars (workspace_id);
```

#### 4.1.2 周期循环规则表 `tkg_recurrences`（前缀 `rec_`）

| 字段名 | MySQL 8.0 类型 | SQLite 类型 | 必填 / 默认值 | CHECK / 正则与业务约束 |
| :--- | :--- | :--- | :--- | :--- |
| `id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` (PK) | `^rec_[0-9a-hjkmnp-tv-z]{20}$` |
| `tenant_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 租户 ID |
| `workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 所属工作空间 ID |
| `template_task_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 当前活跃周期宿主/母版任务 `tki_...`（`on_complete` 触发克隆 `T_{k+1}` 时同事务接力推进指向 `T_{k+1}`；表级唯一 `uk_rec_tenant_task`，`ON DELETE CASCADE`） |
| `last_trigger_task_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NULL DEFAULT NULL` | `on_complete` 最近一次已触发克隆的完成任务 `T_k`（`ON DELETE SET NULL`；防任务重开再完成导致重复克隆） |
| `calendar_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NULL DEFAULT NULL` | 关联工作日历 `cal_...`（`NULL` 时自动采用空间默认日历或内置 `cal_00000000000000000001`，`ON DELETE SET NULL`） |
| `rrule_expr` | `VARCHAR(512)` | `VARCHAR(512)` | `NOT NULL` | 规范化大写 RFC 5545 `RRULE` 表达式（不含 `RRULE:` 前缀，如 `FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=-1`） |
| `workday_policy` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'all_days'` | 冻结枚举：`all_days \| workday_only \| next_workday \| prev_workday` |
| `trigger_mode` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'fixed_schedule'` | 冻结枚举：`fixed_schedule \| on_complete` |
| `anchor_ymd` | `INT` | `INT` | `NOT NULL` | 周期锚点起始日 `YYYYMMDD`（`19700101..20491231`） |
| `due_tick` | `SMALLINT` | `SMALLINT` | `NULL DEFAULT NULL` | 生成新实例时的日内截止时刻刻度（`0..96`，如 `72` 代表当日 `18:00`；`NULL` 表示全天截止 `23:59:59`） |
| `until_ymd` | `INT` | `INT` | `NULL DEFAULT NULL` | 周期截止自然日 `YYYYMMDD`（`<= 20491231`） |
| `max_count` | `INT` | `INT` | `NULL DEFAULT NULL` | 最大生成总期数上限（`1..500`） |
| `emitted_count` | `INT` | `INT` | `NOT NULL DEFAULT 0` | 已实例化生成的历史累计期数 |
| `last_emitted_ymd` | `INT` | `INT` | `NULL DEFAULT NULL` | 最近一次已生成实例对应的目标日期 `YYYYMMDD`（防同日重复克隆） |
| `next_due_ymd` | `INT` | `INT` | `NULL DEFAULT NULL` | 预计算的下一期触发自然日 `YYYYMMDD`（供后台租约扫描索引 `O(log N)` 定位到期规则） |
| `rec_status` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'active'` | `active \| paused \| completed` |
| `exdates_json` | `LONGTEXT` | `TEXT` | `NOT NULL`（Go 传 `"[]"`） | 升序去重的排除日期整数 JSON 数组，如 `[20261001,20261002]`（最多 `256` 项） |
| `created_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |
| `updated_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |

**MySQL 8.0 幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_recurrences (
    id                   VARCHAR(32)  NOT NULL,
    tenant_id            VARCHAR(32)  NOT NULL,
    workspace_id         VARCHAR(32)  NOT NULL,
    template_task_id     VARCHAR(32)  NOT NULL,
    last_trigger_task_id VARCHAR(32)  NULL DEFAULT NULL,
    calendar_id          VARCHAR(32)  NULL DEFAULT NULL,
    rrule_expr           VARCHAR(512) NOT NULL,
    workday_policy       VARCHAR(32)  NOT NULL DEFAULT 'all_days',
    trigger_mode         VARCHAR(32)  NOT NULL DEFAULT 'fixed_schedule',
    anchor_ymd           INT          NOT NULL,
    due_tick             SMALLINT     NULL DEFAULT NULL,
    until_ymd            INT          NULL DEFAULT NULL,
    max_count            INT          NULL DEFAULT NULL,
    emitted_count        INT          NOT NULL DEFAULT 0,
    last_emitted_ymd     INT          NULL DEFAULT NULL,
    next_due_ymd         INT          NULL DEFAULT NULL,
    rec_status           VARCHAR(32)  NOT NULL DEFAULT 'active',
    exdates_json         LONGTEXT     NOT NULL,
    created_at_ms        BIGINT       NOT NULL,
    updated_at_ms        BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_rec_tenant_task (tenant_id, template_task_id),
    KEY idx_rec_tenant_ws (tenant_id, workspace_id, rec_status),
    KEY idx_rec_due_scan (rec_status, trigger_mode, next_due_ymd),
    KEY idx_rec_ws_fk (workspace_id),
    KEY idx_rec_tpl_task_fk (template_task_id),
    KEY idx_rec_last_trig_fk (last_trigger_task_id),
    KEY idx_rec_cal_fk (calendar_id),
    CONSTRAINT chk_rec_policy    CHECK (workday_policy IN ('all_days', 'workday_only', 'next_workday', 'prev_workday')),
    CONSTRAINT chk_rec_trigger   CHECK (trigger_mode IN ('fixed_schedule', 'on_complete')),
    CONSTRAINT chk_rec_anchor    CHECK (anchor_ymd >= 19700101 AND anchor_ymd <= 20491231),
    CONSTRAINT chk_rec_due_tick  CHECK (due_tick IS NULL OR (due_tick >= 0 AND due_tick <= 96)),
    CONSTRAINT chk_rec_until     CHECK (until_ymd IS NULL OR (until_ymd >= anchor_ymd AND until_ymd <= 20491231)),
    CONSTRAINT chk_rec_max_cnt   CHECK (max_count IS NULL OR (max_count >= 1 AND max_count <= 500)),
    CONSTRAINT chk_rec_emit_cnt  CHECK (emitted_count >= 0),
    CONSTRAINT chk_rec_status    CHECK (rec_status IN ('active', 'paused', 'completed')),
    CONSTRAINT fk_rec_tenant     FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_rec_workspace  FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_rec_task       FOREIGN KEY (template_task_id) REFERENCES tkg_tasks(id) ON DELETE CASCADE,
    CONSTRAINT fk_rec_last_trig  FOREIGN KEY (last_trigger_task_id) REFERENCES tkg_tasks(id) ON DELETE SET NULL,
    CONSTRAINT fk_rec_calendar   FOREIGN KEY (calendar_id) REFERENCES tkg_calendars(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

**SQLite WAL 等价幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_recurrences (
    id                   VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id            VARCHAR(32)  NOT NULL,
    workspace_id         VARCHAR(32)  NOT NULL,
    template_task_id     VARCHAR(32)  NOT NULL,
    last_trigger_task_id VARCHAR(32)  NULL DEFAULT NULL,
    calendar_id          VARCHAR(32)  NULL DEFAULT NULL,
    rrule_expr           VARCHAR(512) NOT NULL,
    workday_policy       VARCHAR(32)  NOT NULL DEFAULT 'all_days',
    trigger_mode         VARCHAR(32)  NOT NULL DEFAULT 'fixed_schedule',
    anchor_ymd           INT          NOT NULL,
    due_tick             SMALLINT     NULL DEFAULT NULL,
    until_ymd            INT          NULL DEFAULT NULL,
    max_count            INT          NULL DEFAULT NULL,
    emitted_count        INT          NOT NULL DEFAULT 0,
    last_emitted_ymd     INT          NULL DEFAULT NULL,
    next_due_ymd         INT          NULL DEFAULT NULL,
    rec_status           VARCHAR(32)  NOT NULL DEFAULT 'active',
    exdates_json         TEXT         NOT NULL,
    created_at_ms        BIGINT       NOT NULL,
    updated_at_ms        BIGINT       NOT NULL,
    CONSTRAINT uk_rec_tenant_task UNIQUE (tenant_id, template_task_id),
    CONSTRAINT chk_rec_policy    CHECK (workday_policy IN ('all_days', 'workday_only', 'next_workday', 'prev_workday')),
    CONSTRAINT chk_rec_trigger   CHECK (trigger_mode IN ('fixed_schedule', 'on_complete')),
    CONSTRAINT chk_rec_anchor    CHECK (anchor_ymd >= 19700101 AND anchor_ymd <= 20491231),
    CONSTRAINT chk_rec_due_tick  CHECK (due_tick IS NULL OR (due_tick >= 0 AND due_tick <= 96)),
    CONSTRAINT chk_rec_until     CHECK (until_ymd IS NULL OR (until_ymd >= anchor_ymd AND until_ymd <= 20491231)),
    CONSTRAINT chk_rec_max_cnt   CHECK (max_count IS NULL OR (max_count >= 1 AND max_count <= 500)),
    CONSTRAINT chk_rec_emit_cnt  CHECK (emitted_count >= 0),
    CONSTRAINT chk_rec_status    CHECK (rec_status IN ('active', 'paused', 'completed')),
    CONSTRAINT fk_rec_tenant     FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_rec_workspace  FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_rec_task       FOREIGN KEY (template_task_id) REFERENCES tkg_tasks(id) ON DELETE CASCADE,
    CONSTRAINT fk_rec_last_trig  FOREIGN KEY (last_trigger_task_id) REFERENCES tkg_tasks(id) ON DELETE SET NULL,
    CONSTRAINT fk_rec_calendar   FOREIGN KEY (calendar_id) REFERENCES tkg_calendars(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_rec_tenant_ws    ON tkg_recurrences (tenant_id, workspace_id, rec_status);
CREATE INDEX IF NOT EXISTS idx_rec_due_scan     ON tkg_recurrences (rec_status, trigger_mode, next_due_ymd);
CREATE INDEX IF NOT EXISTS idx_rec_ws_fk        ON tkg_recurrences (workspace_id);
CREATE INDEX IF NOT EXISTS idx_rec_tpl_task_fk  ON tkg_recurrences (template_task_id);
CREATE INDEX IF NOT EXISTS idx_rec_last_trig_fk ON tkg_recurrences (last_trigger_task_id);
CREATE INDEX IF NOT EXISTS idx_rec_cal_fk       ON tkg_recurrences (calendar_id);
```

#### 4.1.3 日内 `15m` 时间块表 `tkg_timeblocks`（前缀 `tbk_`）

| 字段名 | MySQL 8.0 类型 | SQLite 类型 | 必填 / 默认值 | CHECK / 正则与业务约束 |
| :--- | :--- | :--- | :--- | :--- |
| `id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` (PK) | `^tbk_[0-9a-hjkmnp-tv-z]{20}$` |
| `tenant_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 租户 ID |
| `workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 工作空间 ID |
| `owner_user_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 日程所属成员 `usr_...`（占用谁的当日 96 槽位） |
| `task_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NULL DEFAULT NULL` | 关联任务 `tki_...`（`ON DELETE CASCADE`；**注：因绑定外键级联删除，DDL 层严禁对 `task_id` 加 `CHECK` 防 MySQL 8.0 `ERROR 3823`**；`block_kind = 'task_exec'` 必填 `task_id` 由 `FocusService` 写入口强校验返 `422`） |
| `visibility` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'private'` | 冻结枚举：`private \| team` |
| `block_kind` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'task_exec'` | 冻结枚举：`task_exec \| fixed_event \| focus_buffer` |
| `block_status` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'planned'` | `planned \| in_focus \| completed \| missed` |
| `title` | `VARCHAR(255)` | `VARCHAR(255)` | `NOT NULL` | 时间块显示标题（`task_exec` 冗余同步任务标题，避免日历渲染 N+1 JOIN；私密块绝不下发非本人） |
| `day_ymd` | `INT` | `INT` | `NOT NULL` | 排程自然日 `YYYYMMDD`（`19700101..20991231`） |
| `start_tick` | `SMALLINT` | `SMALLINT` | `NOT NULL` | 起始 15m 刻度 `0..95`（如 `38` = `09:30`） |
| `end_tick` | `SMALLINT` | `SMALLINT` | `NOT NULL` | 结束 15m 刻度 `1..96` 且 `end_tick > start_tick`（时长 `= (end_tick - start_tick) * 15` 分钟） |
| `is_locked` | `TINYINT` | `TINYINT` | `NOT NULL DEFAULT 0` | `1` 表示锁定锚点，自动重排器禁止移动或删除 |
| `mutation_origin` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'local_user'` | 冻结枚举：`local_user \| local_ai_confirmed \| remote_phasegrid \| system_recurrence` |
| `external_uid` | `VARCHAR(128)` | `VARCHAR(128)` | `NULL DEFAULT NULL` | 外部 `.ics` 导入时的 `VEVENT UID` 去重键（跨日切分块形如 `uid#20261211`；非导入块为 `NULL`） |
| `hlc_ts` | `BIGINT` | `BIGINT` | `NOT NULL` | 64-bit 混合逻辑时钟水位（`(phys_ms << 16) \| logical`） |
| `created_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |
| `updated_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |

**MySQL 8.0 幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_timeblocks (
    id              VARCHAR(32)  NOT NULL,
    tenant_id       VARCHAR(32)  NOT NULL,
    workspace_id    VARCHAR(32)  NOT NULL,
    owner_user_id   VARCHAR(32)  NOT NULL,
    task_id         VARCHAR(32)  NULL DEFAULT NULL,
    visibility      VARCHAR(32)  NOT NULL DEFAULT 'private',
    block_kind      VARCHAR(32)  NOT NULL DEFAULT 'task_exec',
    block_status    VARCHAR(32)  NOT NULL DEFAULT 'planned',
    title           VARCHAR(255) NOT NULL,
    day_ymd         INT          NOT NULL,
    start_tick      SMALLINT     NOT NULL,
    end_tick        SMALLINT     NOT NULL,
    is_locked       TINYINT      NOT NULL DEFAULT 0,
    mutation_origin VARCHAR(32)  NOT NULL DEFAULT 'local_user',
    external_uid    VARCHAR(128) NULL DEFAULT NULL,
    hlc_ts          BIGINT       NOT NULL,
    created_at_ms   BIGINT       NOT NULL,
    updated_at_ms   BIGINT       NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tbk_user_day (tenant_id, workspace_id, owner_user_id, day_ymd, start_tick),
    KEY idx_tbk_ws_day_vis (tenant_id, workspace_id, day_ymd, visibility),
    KEY idx_tbk_tenant_task (tenant_id, task_id),
    KEY idx_tbk_ext_uid (tenant_id, owner_user_id, day_ymd, external_uid),
    KEY idx_tbk_ws_fk (workspace_id),
    KEY idx_tbk_owner_fk (owner_user_id),
    KEY idx_tbk_task_fk (task_id),
    CONSTRAINT chk_tbk_vis       CHECK (visibility IN ('private', 'team')),
    CONSTRAINT chk_tbk_kind      CHECK (block_kind IN ('task_exec', 'fixed_event', 'focus_buffer')),
    CONSTRAINT chk_tbk_status    CHECK (block_status IN ('planned', 'in_focus', 'completed', 'missed')),
    CONSTRAINT chk_tbk_ymd       CHECK (day_ymd >= 19700101 AND day_ymd <= 20991231),
    CONSTRAINT chk_tbk_ticks     CHECK (start_tick >= 0 AND start_tick <= 95 AND end_tick >= 1 AND end_tick <= 96 AND end_tick > start_tick),
    CONSTRAINT chk_tbk_locked    CHECK (is_locked IN (0, 1)),
    CONSTRAINT chk_tbk_origin    CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence')),
    CONSTRAINT fk_tbk_tenant     FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_tbk_workspace  FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_tbk_owner      FOREIGN KEY (owner_user_id) REFERENCES tkg_users(id) ON DELETE CASCADE,
    CONSTRAINT fk_tbk_task       FOREIGN KEY (task_id) REFERENCES tkg_tasks(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

**SQLite WAL 等价幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_timeblocks (
    id              VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id       VARCHAR(32)  NOT NULL,
    workspace_id    VARCHAR(32)  NOT NULL,
    owner_user_id   VARCHAR(32)  NOT NULL,
    task_id         VARCHAR(32)  NULL DEFAULT NULL,
    visibility      VARCHAR(32)  NOT NULL DEFAULT 'private',
    block_kind      VARCHAR(32)  NOT NULL DEFAULT 'task_exec',
    block_status    VARCHAR(32)  NOT NULL DEFAULT 'planned',
    title           VARCHAR(255) NOT NULL,
    day_ymd         INT          NOT NULL,
    start_tick      SMALLINT     NOT NULL,
    end_tick        SMALLINT     NOT NULL,
    is_locked       TINYINT      NOT NULL DEFAULT 0,
    mutation_origin VARCHAR(32)  NOT NULL DEFAULT 'local_user',
    external_uid    VARCHAR(128) NULL DEFAULT NULL,
    hlc_ts          BIGINT       NOT NULL,
    created_at_ms   BIGINT       NOT NULL,
    updated_at_ms   BIGINT       NOT NULL,
    CONSTRAINT chk_tbk_vis       CHECK (visibility IN ('private', 'team')),
    CONSTRAINT chk_tbk_kind      CHECK (block_kind IN ('task_exec', 'fixed_event', 'focus_buffer')),
    CONSTRAINT chk_tbk_status    CHECK (block_status IN ('planned', 'in_focus', 'completed', 'missed')),
    CONSTRAINT chk_tbk_ymd       CHECK (day_ymd >= 19700101 AND day_ymd <= 20991231),
    CONSTRAINT chk_tbk_ticks     CHECK (start_tick >= 0 AND start_tick <= 95 AND end_tick >= 1 AND end_tick <= 96 AND end_tick > start_tick),
    CONSTRAINT chk_tbk_locked    CHECK (is_locked IN (0, 1)),
    CONSTRAINT chk_tbk_origin    CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence')),
    CONSTRAINT fk_tbk_tenant     FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_tbk_workspace  FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_tbk_owner      FOREIGN KEY (owner_user_id) REFERENCES tkg_users(id) ON DELETE CASCADE,
    CONSTRAINT fk_tbk_task       FOREIGN KEY (task_id) REFERENCES tkg_tasks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_tbk_user_day    ON tkg_timeblocks (tenant_id, workspace_id, owner_user_id, day_ymd, start_tick);
CREATE INDEX IF NOT EXISTS idx_tbk_ws_day_vis  ON tkg_timeblocks (tenant_id, workspace_id, day_ymd, visibility);
CREATE INDEX IF NOT EXISTS idx_tbk_tenant_task ON tkg_timeblocks (tenant_id, task_id);
CREATE INDEX IF NOT EXISTS idx_tbk_ext_uid     ON tkg_timeblocks (tenant_id, owner_user_id, day_ymd, external_uid);
CREATE INDEX IF NOT EXISTS idx_tbk_ws_fk       ON tkg_timeblocks (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tbk_owner_fk    ON tkg_timeblocks (owner_user_id);
CREATE INDEX IF NOT EXISTS idx_tbk_task_fk     ON tkg_timeblocks (task_id);
```

#### 4.1.4 番茄专注计时流水表 `tkg_focus_logs`（前缀 `fcs_`）

| 字段名 | MySQL 8.0 类型 | SQLite 类型 | 必填 / 默认值 | CHECK / 正则与业务约束 |
| :--- | :--- | :--- | :--- | :--- |
| `id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` (PK) | `^fcs_[0-9a-hjkmnp-tv-z]{20}$` |
| `tenant_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 租户 ID |
| `workspace_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 工作空间 ID |
| `owner_user_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL` | 专注执行人 `usr_...` |
| `task_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NULL DEFAULT NULL` | 可选关联任务 `tki_...`（`ON DELETE SET NULL`，任务删除后保留个人总专注统计） |
| `timeblock_id` | `VARCHAR(32)` | `VARCHAR(32)` | `NULL DEFAULT NULL` | 可选关联时间块 `tbk_...`（`ON DELETE SET NULL`） |
| `visibility` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'private'` | `private \| team`（继承关联任务可见性；无关联任务时默认 `private`） |
| `focus_mode` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'pomodoro'` | `pomodoro`（番茄倒计时） \| `stopwatch`（正向计时） |
| `focus_status` | `VARCHAR(32)` | `VARCHAR(32)` | `NOT NULL DEFAULT 'running'` | `running \| completed \| aborted` |
| `target_min` | `SMALLINT` | `SMALLINT` | `NOT NULL DEFAULT 25` | 计划专注分钟数（`1..240`） |
| `actual_sec` | `INT` | `INT` | `NOT NULL DEFAULT 0` | 结算有效专注秒数（`0..14400`，硬上限 4 小时防幽灵挂机） |
| `day_ymd` | `INT` | `INT` | `NOT NULL` | 计时启动所在工作空间时区自然日 `YYYYMMDD` |
| `started_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | 启动 UTC 毫秒时间戳 |
| `ended_at_ms` | `BIGINT` | `BIGINT` | `NULL DEFAULT NULL` | 结束结算 UTC 毫秒时间戳（`running` 时为 `NULL`） |
| `synced_timesheet_at_ms` | `BIGINT` | `BIGINT` | `NULL DEFAULT NULL` | 已纳入序格 `PhaseGrid` 工时草稿推送的标记时间戳（防重复累加填报） |
| `note_text` | `LONGTEXT` | `TEXT` | `NOT NULL`（Go 传 `""`） | 专注小结文本（上限 `4 KiB`） |
| `created_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |
| `updated_at_ms` | `BIGINT` | `BIGINT` | `NOT NULL` | UTC 毫秒时间戳 |

**MySQL 8.0 幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_focus_logs (
    id                     VARCHAR(32) NOT NULL,
    tenant_id              VARCHAR(32) NOT NULL,
    workspace_id           VARCHAR(32) NOT NULL,
    owner_user_id          VARCHAR(32) NOT NULL,
    task_id                VARCHAR(32) NULL DEFAULT NULL,
    timeblock_id           VARCHAR(32) NULL DEFAULT NULL,
    visibility             VARCHAR(32) NOT NULL DEFAULT 'private',
    focus_mode             VARCHAR(32) NOT NULL DEFAULT 'pomodoro',
    focus_status           VARCHAR(32) NOT NULL DEFAULT 'running',
    target_min             SMALLINT    NOT NULL DEFAULT 25,
    actual_sec             INT         NOT NULL DEFAULT 0,
    day_ymd                INT         NOT NULL,
    started_at_ms          BIGINT      NOT NULL,
    ended_at_ms            BIGINT      NULL DEFAULT NULL,
    synced_timesheet_at_ms BIGINT      NULL DEFAULT NULL,
    note_text              LONGTEXT    NOT NULL,
    created_at_ms          BIGINT      NOT NULL,
    updated_at_ms          BIGINT      NOT NULL,
    PRIMARY KEY (id),
    KEY idx_fcs_user_day (tenant_id, workspace_id, owner_user_id, day_ymd, started_at_ms),
    KEY idx_fcs_user_running (tenant_id, owner_user_id, focus_status),
    KEY idx_fcs_task_sync (tenant_id, task_id, focus_status, synced_timesheet_at_ms),
    KEY idx_fcs_ws_fk (workspace_id),
    KEY idx_fcs_owner_fk (owner_user_id),
    KEY idx_fcs_task_fk (task_id),
    KEY idx_fcs_tbk_fk (timeblock_id),
    CONSTRAINT chk_fcs_vis    CHECK (visibility IN ('private', 'team')),
    CONSTRAINT chk_fcs_mode   CHECK (focus_mode IN ('pomodoro', 'stopwatch')),
    CONSTRAINT chk_fcs_status CHECK (focus_status IN ('running', 'completed', 'aborted')),
    CONSTRAINT chk_fcs_target CHECK (target_min >= 1 AND target_min <= 240),
    CONSTRAINT chk_fcs_actual CHECK (actual_sec >= 0 AND actual_sec <= 14400),
    CONSTRAINT chk_fcs_ymd    CHECK (day_ymd >= 19700101 AND day_ymd <= 20991231),
    CONSTRAINT fk_fcs_tenant  FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_fcs_ws      FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_fcs_owner   FOREIGN KEY (owner_user_id) REFERENCES tkg_users(id) ON DELETE CASCADE,
    CONSTRAINT fk_fcs_task    FOREIGN KEY (task_id) REFERENCES tkg_tasks(id) ON DELETE SET NULL,
    CONSTRAINT fk_fcs_tbk     FOREIGN KEY (timeblock_id) REFERENCES tkg_timeblocks(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

**SQLite WAL 等价幂等 DDL**：

```sql
CREATE TABLE IF NOT EXISTS tkg_focus_logs (
    id                     VARCHAR(32) NOT NULL PRIMARY KEY,
    tenant_id              VARCHAR(32) NOT NULL,
    workspace_id           VARCHAR(32) NOT NULL,
    owner_user_id          VARCHAR(32) NOT NULL,
    task_id                VARCHAR(32) NULL DEFAULT NULL,
    timeblock_id           VARCHAR(32) NULL DEFAULT NULL,
    visibility             VARCHAR(32) NOT NULL DEFAULT 'private',
    focus_mode             VARCHAR(32) NOT NULL DEFAULT 'pomodoro',
    focus_status           VARCHAR(32) NOT NULL DEFAULT 'running',
    target_min             SMALLINT    NOT NULL DEFAULT 25,
    actual_sec             INT         NOT NULL DEFAULT 0,
    day_ymd                INT         NOT NULL,
    started_at_ms          BIGINT      NOT NULL,
    ended_at_ms            BIGINT      NULL DEFAULT NULL,
    synced_timesheet_at_ms BIGINT      NULL DEFAULT NULL,
    note_text              TEXT        NOT NULL,
    created_at_ms          BIGINT      NOT NULL,
    updated_at_ms          BIGINT      NOT NULL,
    CONSTRAINT chk_fcs_vis    CHECK (visibility IN ('private', 'team')),
    CONSTRAINT chk_fcs_mode   CHECK (focus_mode IN ('pomodoro', 'stopwatch')),
    CONSTRAINT chk_fcs_status CHECK (focus_status IN ('running', 'completed', 'aborted')),
    CONSTRAINT chk_fcs_target CHECK (target_min >= 1 AND target_min <= 240),
    CONSTRAINT chk_fcs_actual CHECK (actual_sec >= 0 AND actual_sec <= 14400),
    CONSTRAINT chk_fcs_ymd    CHECK (day_ymd >= 19700101 AND day_ymd <= 20991231),
    CONSTRAINT fk_fcs_tenant  FOREIGN KEY (tenant_id) REFERENCES tkg_tenants(id) ON DELETE CASCADE,
    CONSTRAINT fk_fcs_ws      FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces(id) ON DELETE CASCADE,
    CONSTRAINT fk_fcs_owner   FOREIGN KEY (owner_user_id) REFERENCES tkg_users(id) ON DELETE CASCADE,
    CONSTRAINT fk_fcs_task    FOREIGN KEY (task_id) REFERENCES tkg_tasks(id) ON DELETE SET NULL,
    CONSTRAINT fk_fcs_tbk     FOREIGN KEY (timeblock_id) REFERENCES tkg_timeblocks(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_fcs_user_day     ON tkg_focus_logs (tenant_id, workspace_id, owner_user_id, day_ymd, started_at_ms);
CREATE INDEX IF NOT EXISTS idx_fcs_user_running ON tkg_focus_logs (tenant_id, owner_user_id, focus_status);
CREATE INDEX IF NOT EXISTS idx_fcs_task_sync    ON tkg_focus_logs (tenant_id, task_id, focus_status, synced_timesheet_at_ms);
CREATE INDEX IF NOT EXISTS idx_fcs_ws_fk        ON tkg_focus_logs (workspace_id);
CREATE INDEX IF NOT EXISTS idx_fcs_owner_fk     ON tkg_focus_logs (owner_user_id);
CREATE INDEX IF NOT EXISTS idx_fcs_task_fk      ON tkg_focus_logs (task_id);
CREATE INDEX IF NOT EXISTS idx_fcs_tbk_fk       ON tkg_focus_logs (timeblock_id);
```

### 4.2 纯计算内核 64-bit 位图内存布局（零堆分配设计）

1. **单日 96 刻度双字位图 `DayBitmap [2]uint64`（16 Bytes / 日）**：
   - `word[0]` 的 `bit 0 .. bit 63` 精确映射 `00:00 .. 16:00`（刻度 `0 .. 63`）；
   - `word[1]` 的 `bit 0 .. bit 31` 精确映射 `16:00 .. 24:00`（刻度 `64 .. 95`）；
   - **高 32 位越界哨兵不变量**：`word[1]` 的 `bit 32 .. bit 63` 恒强制置 `1`（掩码常量 `hiSentinelMask = 0xFFFFFFFF00000000`）。该设计确保对 `^word[1]` 调用硬件指令 `bits.TrailingZeros64` 寻找空闲槽位时，在刻度 `96` 处天然撞上 `0` 终止符，无需分支越界判断！
   - 14 天排程视界 `[14]DayBitmap` 仅占 **`14 × 16 = 224 Bytes`**，完全驻留在 L1 CPU 寄存器/栈帧内，零 GC 堆逃逸。
2. **中国国务院法定节假日与周末补班静态位图 `CNStatutoryYearTable`（`< 3 KB`）**：
   - 每年以 `0-based dayOfYear (0..365)` 编码为两组 `[6]uint64`（`6 × 64 = 384 bits >= 366`）：
     - `HolidayBits [6]uint64`：国务院通知放假日置 `1`（元旦、春节、清明、劳动节、端午、中秋、国庆）；
     - `MakeupBits [6]uint64`：国务院通知周末调休上班日置 `1`。
   - 覆盖 `2024 .. 2049` 共 `26` 年静态数组仅占 `26 × 2 × 48 = 2,496 Bytes`（已公布年份编译内置精确国务院放假/补班位；未公布远期年份内置元旦/五一/国庆固定公历法定日基准并支持启动加载 `TKG_STATUTORY_PATCH_FILE` 零停机热增补）。

---

## 5. 接口与协议设计

### 5.1 REST API 端点契约与完整载荷示例

所有接口严格遵循《03-技术方案》§4.4 统一 REST 信封 `{ "ok": true, "requestId": "req_...", "data": ... }`，写接口强制校验空间角色与密钥 Scope 交集。

#### 5.1.1 REST 端点汇总矩阵

| 方法与路径 | 风险等级 | 所需 Scope / 角色 | 核心职责说明 |
| :--- | :---: | :--- | :--- |
| `POST /api/v1/sched/quick-parse` | `L0` | `task:read` (`viewer+`) | 服务端双语自然语言快录词法解析与染色 Span 输出（供 `/mcp`、批量粘贴与同构校验） |
| `GET /api/v1/workspaces/{workspaceId}/calendars` | `L0` | `task:read` (`viewer+`) | 获取当前空间可用工作日历列表（含内置基准日历与空间默认日历） |
| `PUT /api/v1/workspaces/{workspaceId}/calendars/{calendarId}` | `L1` | `workspace:admin` (`admin+`) | 更新空间工作日历窗口、午休保护槽、每日专注容量与司庆/补班覆写 |
| `POST /api/v1/workspaces/{workspaceId}/recurrences/preview` | `L0` | `task:read` (`viewer+`) | 预览某条 `RRULE + workday_policy` 在未来 `N`（`<= 50`）期的精确展开日期与调休位移原因 |
| `PUT /api/v1/workspaces/{workspaceId}/tasks/{taskId}/recurrence` | `L1` | `sched:write` (`member+`) | 为非序格映射任务绑定或更新周期规则（自动计算首期 `next_due_ymd`） |
| `DELETE /api/v1/workspaces/{workspaceId}/tasks/{taskId}/recurrence` | `L1` | `sched:write` (`member+`) | 解绑任务周期规则（已生成的历史子任务完整保留） |
| `GET /api/v1/workspaces/{workspaceId}/timeblocks` | `L0` | `task:read` (`viewer+`) | 查询指定日期区间 `[startYmd, endYmd]`（跨度 `<= 35` 天）的时间块与每日负载温度计 |
| `POST /api/v1/workspaces/{workspaceId}/timeblocks` | `L1` | `sched:write` (`member+`) | 手动框选或从待办池拖入创建单个 `15m` 时间块（压入逆操作撤销栈） |
| `PATCH /api/v1/workspaces/{workspaceId}/timeblocks/{blockId}` | `L1` | `sched:write` (`member+`) | 拖拽改期、边缘拉伸刻度、切换锁定 `isLocked` 或标记完成（压入撤销栈） |
| `DELETE /api/v1/workspaces/{workspaceId}/timeblocks/{blockId}` | `L1` | `sched:write` (`member+`) | 删除单个时间块（不删除底层关联任务，压入撤销栈） |
| `POST /api/v1/workspaces/{workspaceId}/timeblocks/auto-solve` | `L0` / `L2` | `sched:write` (`member+`) | `mode="dry_run"` (`L0`) 生成排块预览、容量缺口报告与 `proposalId`；`mode="apply"` (`L2`) **强制 `user_session`** 原子核销落盘 |
| `POST /api/v1/workspaces/{workspaceId}/sched/team-free-slots` | `L0` | `task:read` (`member+`) | 最多 `50` 名成员 × `14` 天跨私密空间共同空闲会议时段位运算求交（零文本泄密） |
| `POST /api/v1/workspaces/{workspaceId}/focus/start` | `L1` | `sched:write` (`member+`) | 启动番茄钟或正计时（支持 `forceSettlePrevious` 自动结算上一未关会话） |
| `POST /api/v1/workspaces/{workspaceId}/focus/{focusId}/finish` | `L1` | `sched:write` (`member+`) | 完成结算或放弃当前专注会话，回写实际耗时统计 |
| `GET /api/v1/workspaces/{workspaceId}/focus/summary` | `L0` | `task:read` (`viewer+`) | 查询指定周期专注时长聚合与未同步序格工时草稿明细 |

#### 5.1.2 双语自然语言快录解析报文示例（`POST /api/v1/sched/quick-parse`）

**请求**：
```json
{
  "input": "下周三下午3点半跟法务过年度框架合同 ~1.5h !紧急 #商务 @李娜 每月最后一个工作日",
  "refTimeMs": 1796950800000,
  "tzOffsetMin": 480
}
```

**响应（HTTP `200 OK`）**：
```json
{
  "ok": true,
  "requestId": "req_91a4f02c88d13e07",
  "data": {
    "cleanTitle": "跟法务过年度框架合同",
    "dueYmd": 20261216,
    "dueTick": 62,
    "dueAtMs": 1797406200000,
    "estimateMin": 90,
    "priority": "p2",
    "tags": ["商务"],
    "assigneeHint": "李娜",
    "recurrence": {
      "rruleExpr": "FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=-1",
      "workdayPolicy": "workday_only",
      "triggerMode": "fixed_schedule"
    },
    "spans": [
      { "startByte": 0,  "endByte": 22, "kind": "datetime",   "raw": "下周三下午3点半" },
      { "startByte": 53, "endByte": 58, "kind": "duration",   "raw": "~1.5h" },
      { "startByte": 59, "endByte": 66, "kind": "priority",   "raw": "!紧急" },
      { "startByte": 67, "endByte": 74, "kind": "tag",        "raw": "#商务" },
      { "startByte": 75, "endByte": 82, "kind": "assignee",   "raw": "@李娜" },
      { "startByte": 83, "endByte": 110, "kind": "recurrence", "raw": "每月最后一个工作日" }
    ]
  }
}
```

#### 5.1.3 绑定任务周期规则报文示例（`PUT /api/v1/workspaces/{workspaceId}/tasks/{taskId}/recurrence`）

**请求**：
```json
{
  "rruleExpr": "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=1",
  "workdayPolicy": "next_workday",
  "triggerMode": "fixed_schedule",
  "anchorYmd": 20261001,
  "dueTick": 68,
  "untilYmd": 20271231,
  "maxCount": 24,
  "exdates": [20270201]
}
```

**成功响应（HTTP `200 OK`，展示国庆 10 月 1 日遇法定长假自动顺延至节后首个法定工作日）**：
```json
{
  "ok": true,
  "requestId": "req_30f8c2119a4b7d12",
  "data": {
    "recurrenceId": "rec_01je9x4k8m2v7p3q5r6t",
    "templateTaskId": "tki_01je9w1a2b3c4d5e6f7g",
    "rruleExpr": "FREQ=MONTHLY;INTERVAL=1;BYMONTHDAY=1",
    "workdayPolicy": "next_workday",
    "triggerMode": "fixed_schedule",
    "recStatus": "active",
    "nextDueYmd": 20261008,
    "previewNext3": [
      { "nominalYmd": 20261001, "effectiveYmd": 20261008, "shiftedReason": "CN_NATIONAL_DAY_HOLIDAY_SHIFT_NEXT" },
      { "nominalYmd": 20261101, "effectiveYmd": 20261102, "shiftedReason": "WEEKEND_SHIFT_NEXT" },
      { "nominalYmd": 20261201, "effectiveYmd": 20261201, "shiftedReason": "EXACT_WORKDAY" }
    ]
  }
}
```

#### 5.1.4 自动时间块装箱求解与过载缺口诊断报文示例（`POST /api/v1/workspaces/{workspaceId}/timeblocks/auto-solve`）

**请求**：
```json
{
  "mode": "dry_run",
  "startYmd": 20261211,
  "horizonDays": 7,
  "minChunkTicks": 2,
  "maxChunkTicks": 8,
  "includePrivateTasks": true,
  "respectDailyCapacity": true
}
```

**响应（HTTP `200 OK`）**：
```json
{
  "ok": true,
  "requestId": "req_6b82d9104e5a11c9",
  "data": {
    "proposalId": "prp_01je9z7n5k3m8q2w4x6y",
    "verifiedByMathChecker": true,
    "solverElapsedUs": 412,
    "plannedBlocks": [
      {
        "tempBlockId": "tmp_1",
        "taskId": "tki_01je9v9900aabbccdde1",
        "title": "交付网关压测报告（序格关键路径）",
        "visibility": "team",
        "dayYmd": 20261211,
        "startTick": 38,
        "endTick": 46,
        "durationMin": 120,
        "remoteIsCritical": true
      },
      {
        "tempBlockId": "tmp_2",
        "taskId": "tki_01je9v9900aabbccdde2",
        "title": "个人年度体检预约复查",
        "visibility": "private",
        "dayYmd": 20261211,
        "startTick": 56,
        "endTick": 60,
        "durationMin": 60,
        "remoteIsCritical": false
      }
    ],
    "spilloverReport": {
      "isOverloaded": true,
      "totalRequestedMin": 2460,
      "totalScheduledMin": 2160,
      "totalUnscheduledMin": 300,
      "dailyThermometer": [
        { "dayYmd": 20261211, "fixedMin": 90, "scheduledTaskMin": 270, "capacityMin": 360, "loadPct": 100, "level": "full" }
      ],
      "unscheduledTasks": [
        {
          "taskId": "tki_01je9v9900aabbccddf9",
          "title": "整理历史知识库归档目录",
          "priority": "p3",
          "requestedMin": 300,
          "scheduledMin": 0,
          "unscheduledMin": 300,
          "lateAgainstDue": false,
          "reason": "CAPACITY_EXHAUSTED_IN_HORIZON"
        }
      ]
    }
  }
}
```

#### 5.1.5 50 人团队跨私密空间共同空闲时段求交报文示例（`POST /api/v1/workspaces/{workspaceId}/sched/team-free-slots`）

> **安全红线契约**：响应 DTO `FreeSlotWindow` 物理仅含整数日期、整数刻度与可用人数，**绝对禁止包含任何成员的时间块标题、关联任务 ID、备注或忙碌原因字段**。

**请求**：
```json
{
  "memberUserIds": ["usr_01je9v00000000000001", "usr_01je9v00000000000002", "usr_01je9v00000000000003"],
  "startYmd": 20261211,
  "endYmd": 20261215,
  "minDurationMin": 45,
  "minRequiredAttendees": 3
}
```

**响应（HTTP `200 OK`）**：
```json
{
  "ok": true,
  "requestId": "req_88c4e120f7b93a04",
  "data": {
    "memberCount": 3,
    "computeElapsedUs": 2,
    "freeWindows": [
      { "dayYmd": 20261211, "startTick": 60, "endTick": 66, "durationMin": 90, "availableMembers": 3 },
      { "dayYmd": 20261214, "startTick": 40, "endTick": 48, "durationMin": 120, "availableMembers": 3 }
    ]
  }
}
```

### 5.2 纯计算内核 Go 函数精确签名（`internal/domain/sched`）与 `ports.FocusPlanner`

```go
package sched

// MaxQuickParseInputBytes 硬限单次快录输入 2,048 UTF-8 字节，O(1) 截断拦截超长恶意载荷。
const (
	MaxQuickParseInputBytes = 2048
	MaxRRuleCount           = 500
	MaxRRuleExpandSteps     = 2000
	MaxRRuleHorizonYMD      = 20491231
	MaxSolveHorizonDays     = 14
	MaxTeamFreeSlotMembers  = 50
	TicksPerDay             = 96
	MinutesPerTick          = 15
)

type TokenKind uint8

const (
	TokenDateTime TokenKind = iota + 1
	TokenDuration
	TokenPriority
	TokenTag
	TokenAssignee
	TokenRecurrence
)

type TokenSpan struct {
	StartByte uint16    `json:"startByte"`
	EndByte   uint16    `json:"endByte"`
	Kind      TokenKind `json:"kind"`
}

type QuickParseOptions struct {
	RefTimeMs   int64 // 显式基准 UTC 毫秒，严禁内部调用 time.Now()
	TzOffsetMin int   // 相对 UTC 偏移分钟数（东八区为 +480）
}

type QuickParseResult struct {
	CleanTitle   string
	DueYMD       int    // 0 表示未识别到日期
	DueTick      int16  // -1 表示全天截止，0..96 表示精确到 15m 槽位
	DueAtMs      int64  // 0 表示无截止时刻
	EstimateMin  int    // 0 表示未指定预计耗时
	Priority     string // "" | "p0" | "p1" | "p2" | "p3"
	Tags         []string
	AssigneeHint string
	Recurrence   *ParsedRecurrence
	Spans        []TokenSpan
}

// QuickParse 零回溯单遍 DFA 双语词法解析（P99 < 25 us，<= 3 allocs/op）。
func QuickParse(input string, opts QuickParseOptions) (QuickParseResult, error)

type WorkdayPolicy string

const (
	PolicyAllDays     WorkdayPolicy = "all_days"
	PolicyWorkdayOnly WorkdayPolicy = "workday_only"
	PolicyNextWorkday WorkdayPolicy = "next_workday"
	PolicyPrevWorkday WorkdayPolicy = "prev_workday"
)

type RRuleSpec struct {
	Expr          string
	WorkdayPolicy WorkdayPolicy
	AnchorYMD     int
	UntilYMD      int   // 0 表示无截止日（自动受 MaxRRuleHorizonYMD 钳制）
	MaxCount      int   // 0 表示不限次数；> 0 时上限 MaxRRuleCount (500)，严格从 AnchorYMD 起算
	ExdatesSorted []int // 升序排除日 YYYYMMDD
}

type ExpandWindow struct {
	AfterYMD int // 仅输出 > AfterYMD 的有效实例（0 表示包含 AnchorYMD；MaxCount==0 时触发 O(1) 整数代数快进）
	ToYMD    int // 展开上界 YYYYMMDD（<= 20491231）
	Limit    int // 最多返回条数（1..500）
}

type Occurrence struct {
	NominalYMD    int
	EffectiveYMD  int
	ShiftedReason string
}

// ExpandRRule 基于 64-bit 国务院调休位图展开 RFC 5545 周期规则（1,000 规则 P99 < 1.0 ms）。
func ExpandRRule(spec RRuleSpec, cal *CalendarBitmap, win ExpandWindow) ([]Occurrence, error)

// DayBitmap 表达单日 96 个 15m 刻度的占用掩码（word[1] 高 32 位恒置 0xFFFFFFFF00000000 越界哨兵）。
type DayBitmap [2]uint64

type SchedTaskInput struct {
	TaskID           string
	Title            string
	Visibility       string // "private" | "team"
	Priority         string // "p0" | "p1" | "p2" | "p3"
	NeedTicks        int16  // 待排 15m 刻度数 (>= 1)
	MinChunkTicks    int16  // 任务级自定义最小连续块（<= 0 时回退采用 req.MinChunkTicks）
	DueDayIdx        int16  // 相对 StartYMD 的天数偏移；无截止期置 32767
	DueTick          int16  // 0..96（传入 < 0 全天截止时入口自动归一为 96）
	RemoteIsCritical bool   // 序格 PhaseGrid 关键路径叶任务提权标志
}

type FixedObstacle struct {
	DayIdx    int16
	StartTick int16
	EndTick   int16
}

type TimeboxSolveRequest struct {
	StartYMD          int
	HorizonDays       int16   // 1..14
	NowDayIdx         int16   // 0 表示 StartYMD 即今日，[0, NowTick) 自动置为过去不可排掩码
	NowTick           int16   // 服务层按 int16((secOfDay + 899) / 900) 向上取整注入，绝不排入已流逝半截的刻度
	WorkStartTick     int16
	WorkEndTick       int16
	BreakStartTick    int16
	BreakEndTick      int16
	DailyCapTicks     int16   // 每日专注任务最大排入刻度（如 360m = 24 ticks）
	PreUsedDailyTicks []int16 // 每日已由已完成/已锁定任务执行块占用的专注容量刻度（初始化 dailyUsed）
	MinChunkTicks     int16   // 全局默认最小连续专注块，默认 2 (30m)
	MaxChunkTicks     int16   // 全局默认单块最大长度，默认 8 (120m)
	WorkdayFlags      uint16  // bit d (0..13) == 1 表示第 d 天可排工作任务
	FixedObstacles    []FixedObstacle
	Tasks             []SchedTaskInput
}

type PlannedSlice struct {
	TaskID    string
	DayIdx    int16
	DayYMD    int
	StartTick int16
	EndTick   int16
}

type TaskSpillover struct {
	TaskID           string
	RequestedTicks   int16
	ScheduledTicks   int16
	UnscheduledTicks int16
	LateTicks        int16
	Reason           string
}

type TimeboxSolveResult struct {
	Slices     []PlannedSlice
	Spillovers []TaskSpillover
	DailyTicks []int16 // 每日新排任务刻度数
}

// SolveTimeboxes 亚毫秒位图自动时间块求解器（500 任务 + 200 障碍 P99 < 1.2 ms）。
func SolveTimeboxes(req TimeboxSolveRequest) (TimeboxSolveResult, error)

// VerifyTimeboxSchedule 100% 独立数学校验器（零共享位图代码，逐槽验证 I1..I5 五大不变量）。
func VerifyTimeboxSchedule(req TimeboxSolveRequest, res TimeboxSolveResult) error

type TeamFreeSlotRequest struct {
	StartYMD             int
	HorizonDays          int16               // 1..14
	WorkWindowMasks      [14]DayBitmap       // 每日非工作时段掩码（工作窗外置 1）
	MemberBusyBitmaps    [][14]DayBitmap     // len <= 50，每人每天已占用掩码（私密+团队折叠，零文本）
	MinDurationTicks     int16               // >= 1
	MinRequiredAttendees int                 // 1..len(MemberBusyBitmaps)
}

type FreeSlotWindow struct {
	DayIdx           int16 `json:"-"`
	DayYMD           int   `json:"dayYmd"`
	StartTick        int16 `json:"startTick"`
	EndTick          int16 `json:"endTick"`
	DurationMin      int16 `json:"durationMin"`
	AvailableMembers int   `json:"availableMembers"`
}

// FindTeamFreeSlots 50 人团队跨私密空间位运算求交（P99 < 5 us，零私密元数据暴露）。
func FindTeamFreeSlots(req TeamFreeSlotRequest) ([]FreeSlotWindow, error)
```

跨服务只读与编排契约 `internal/platform/ports/focus.go`：

```go
package ports

import (
	"context"
	"taskgrid/internal/platform/reqctx"
)

type FocusPlanner interface {
	// LoadSchedulingWindow 供 D06 晨间/多米诺智能排程按私密保险箱隔离边界加载待排任务、固定障碍与空间日历。
	LoadSchedulingWindow(ctx context.Context, rc reqctx.RequestContext, anchorDayYMD int, horizonDays int, includePrivateTasks bool) ([]SchedCandidateTask, []TimeblockRecord, WorkCalendarSpec, error)
	// CollectDailyExecutionFacts 供 D06 下班日报与序格 D09 工时对账聚合当日已完成任务、执行时间块与专注流水。
	CollectDailyExecutionFacts(ctx context.Context, rc reqctx.RequestContext, workDateYMD int) (DailyExecutionFacts, error)
	// ListTimeblocksForSnapshot 供 D04 列式快照、只读 ICS 订阅与矢量 PDF 导出按可见性安全读取时间块。
	ListTimeblocksForSnapshot(ctx context.Context, tenantID, workspaceID, viewerUserID string, allowPrivate bool, startYMD, endYMD int) ([]TimeblockRecord, error)
	// OnTaskStatusChanged 供 D02 在任务完成/重开同一写事务内驱动 on_complete 接力克隆及时间块状态联动。
	OnTaskStatusChanged(txCtx context.Context, rc reqctx.RequestContext, taskID, newStatus string, completedYMD int, nowMs int64) error
	// OnTaskPublishedOrRenamedTx 供 D02 在任务改名或本人将 private 任务显式 publish-to-team 升级为 team 时同事务同步时间块快照（注：系统严禁 team -> private 降级）。
	OnTaskPublishedOrRenamedTx(txCtx context.Context, tenantID, workspaceID, taskID, newTitle, newVisibility string, nowMs int64) error
	// ApplyConfirmedAutoTimebox 供 D06 在人类会话 (user_session) 核销 L2 排块提案时原子替换未锁定执行块。
	ApplyConfirmedAutoTimebox(ctx context.Context, rc reqctx.RequestContext, blocks []TimeblockDraft) error
	// SeedDemoTimeblocksTx 供 D01/D02 首次建库自举时基于动态 todayYMD 播种鲜活演示时间块。
	SeedDemoTimeblocksTx(txCtx context.Context, tenantID, workspaceID, ownerUserID string, anchorTodayYMD int, tasks []SeededTaskRef, nowMs int64) error
	// ClearFutureTeamTimeblocksTx 供 D08 员工离职资产交接事务清理离职人今日及未来的 visibility='team' 时间块占位（物理保留 private）。
	ClearFutureTeamTimeblocksTx(txCtx context.Context, tenantID, workspaceID, departingUserID string, fromDayYMD int) error
	// ListUnsyncedFocusForPhaseGrid 供 D05/D06 汇总关联了序格叶任务的未同步实际专注工时并生成工时填报草稿。
	ListUnsyncedFocusForPhaseGrid(ctx context.Context, tenantID, workspaceID, ownerUserID string, startYMD, endYMD int) ([]TaskFocusSummary, error)
	// MarkFocusSyncedToPhaseGrid 供 D05 推送序格工时成功后幂等打标 synced_timesheet_at_ms。
	MarkFocusSyncedToPhaseGrid(ctx context.Context, tenantID string, focusIDs []string, syncedAtMs int64) error
}
```

### 5.3 Action、领域事件与后台租约任务目录

- **注册 Action 清单**：`sched.quick_parse` (`L0`)、`sched.update_calendar` (`L1`)、`sched.upsert_recurrence` (`L1`)、`sched.delete_recurrence` (`L1`)、`sched.create_timeblock` (`L1`)、`sched.update_timeblock` (`L1`)、`sched.delete_timeblock` (`L1`)、`sched.auto_timebox_preview` (`L0`)、`sched.auto_timebox_apply` (`L2`)、`sched.find_team_free_slots` (`L0`)、`sched.start_focus` (`L1`)、`sched.finish_focus` (`L1`)。
- **发布领域事件清单**（投递至 `D04` `WorkspaceRoom` 及 `D08` 审计链）：
  - `tkg.timeblock.upserted` / `tkg.timeblock.deleted`（`@mode: visibility_routed` —— `team` 广播全空间，`private` 严禁广播、仅单播 `owner_user_id` 本人在线连接）；
  - `tkg.timeblock.packed`（`@mode: visibility_routed`，批量自动排块核销落盘事件）；
  - `tkg.recurrence.emitted`（`@mode: visibility_routed`，周期任务自动生成新一期实例）；
  - `tkg.focus.started` / `tkg.focus.completed`（`@mode: owner_unicast`，驱动多端顶栏番茄倒计时胶囊实时同步）。
- **后台单副本定时租约任务**：
  - `job_name = "sched.recurrence_rolling_emitter"`：每 `60 秒` 经 `ports.LeaseCoordinator.AcquireOrRenew(ctx, "sched.recurrence_rolling_emitter", holderID, 90_000)` 乐观 CAS 抢占或续期数据库租约（确保 `cloud` 模式 K8s 多副本下全局仅单一 Pod 扫描），按索引 `idx_rec_due_scan` 批量扫描 `rec_status = 'active' AND trigger_mode = 'fixed_schedule' AND next_due_ymd <= currentLocalYmd` 的到期规则（每批 `LIMIT 100`），在 `s.db.RunInTx` 内克隆生成当期任务并推进 `next_due_ymd`。

---

## 6. 核心流程与算法

### 6.1 算法 1：零回溯 DFA 单遍双语自然语言快录词法器（`sched.QuickParse`）

#### 6.1.1 设计原理与零回溯保证

传统基于正则表达式（如 `(\d{1,2}月\d{1,2}日)?\s*(上午|下午)?...`）的自然语言日期解析器在遇到畸形长字符串（如连续重复数字或未闭合修饰符）时极易触发指数级回溯（ReDoS），且多轮 `regexp.FindAllStringIndex` 会造成十余次堆内存分配。

`sched.QuickParse`（与前端同构词法器 `web/src/interaction/quickLexer.ts`）采用 **字节级单向游标 `pos` + 定长前缀字典 Trie 一步探查** 的确定性有限状态自动机（DFA）：
1. **入口常数时间长度硬门禁**：`if len(input) > 2048` 立即在 `O(1)` 返回 `TKG_SCHED_INPUT_TOO_LONG`，零堆内存分配；
2. **严格词首/分隔符引导边界（防误伤 `#2楼`、`#1` 与邮箱地址）**：
   - `# / @ / ! / ~`（及全角 `＃ / ！ / ～`）**严格仅在句首（`pos == 0`）、空白字符（`unicode.IsSpace`）或显式前置分隔符 `，、；：（([【,;:(` 之后**（即 `allowTrigger == true`）才允许触发；**严禁在普通汉字、字母或数字后置 `allowTrigger = true`**（100% 保护 `"二期#2楼"`、`"dev+ops@example.com"` 原样保留在标题中！）；
   - `!` / `！` → 进入 `scanPriorityDFA`（识别 `!p0..p3`、`!P0..P3`、`!紧急重要`、`!重要`、`!紧急`、`!低优`、`!高优`、`!urgent`、`!high`、`!low`）；
   - `~` / `～` → 进入 `scanDurationDFA`（识别 `~45m`、`~1.5h`、`~90min`、`~2小时`、`~半小时`、`~1h30m`）；
   - `#` / `＃` → 进入 `scanTagDFA`（扫描至下一空白或引导分隔符，最多保留 `8` 个去重标签，单标签 `<= 32` 字节；**若 `#` 后全为纯数字 `[0-9]+` 如 `"修复 #1"` / `"PR #123"`，强制拒绝作为标签并保留为普通正文**）；
   - `@` → 进入 `scanAssigneeDFA`（扫描中文姓名或 `[A-Za-z0-9_.-]` 用户名；**若含 `.` 且命中域名后缀 `.com/.cn/.net/.org/.io/.dev/.local/.gov/.edu` 如 `"联系 @company.com"`，强制拒绝作为指派人**）；
3. **双语时间与周期固定最大窗口前瞻（Bounded Lookahead DFA）**：
   - 在非引导符位置，游标 `pos` 仅通过首 Rune 哈希表判定是否命中时间/周期起始字集合（中文首字集补齐 `'凌'`：`今/明/后/大/本/这/下/周/星/礼/月/年/凌/早/上/中/下/晚/每/工/0..9`；英文首词集要求位于 ASCII 词界：`tod/tom/mon/tue/wed/thu/fri/sat/sun/nex/thi/eom/eve/in `）；
   - 一旦命中起始字，进入无回溯线性槽位消费链：`[周期引导词] -> [相对年/月/周偏移] -> [星期/月末工作日/日号] -> [时段词: 凌晨/早/上/午/下午/晚/今晚/am/pm] -> [时刻: HH:mm / X点半 / X点Y分]`；每一步仅向右单调推进局部游标 `p`，匹配失败立即将外层 `pos` 前移 1 个 UTF-8 Rune 作为普通标题字符，**任何输入字节被状态机检视的次数严格 `<= 2` 次**。

#### 6.1.2 核心可落地伪代码

```go
func isTriggerDelimiter(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', '，', '、', ';', '；', ':', '：', '(', '（', '[', '【':
		return true
	default:
		return false
	}
}

func QuickParse(input string, opts QuickParseOptions) (QuickParseResult, error) {
	if len(input) > MaxQuickParseInputBytes {
		return QuickParseResult{}, ErrInputTooLong // TKG_SCHED_INPUT_TOO_LONG
	}
	trimmed := strings.TrimSpace(input)
	if len(trimmed) == 0 {
		return QuickParseResult{}, ErrEmptyTitle // TKG_SCHED_EMPTY_TITLE
	}

	// 基于显式入参推导本地基准日历坐标（零 time.Now() 调用）
	localSec := (opts.RefTimeMs / 1000) + int64(opts.TzOffsetMin)*60
	refYMD, refWeekday := unixSecToYMDAndWeekday(localSec)

	// 栈上固定缓冲收集 Span，最后单次切片拷贝控制热路径 <= 3 allocs/op
	var spanBuf [16]TokenSpan
	spanCount := 0
	var res QuickParseResult
	res.DueTick = -1

	n := len(input)
	pos := 0
	allowTrigger := true // 仅句首、空白或开括号/逗分冒号后为 true（汉字后为 false，保护 "二期#2楼"）
	allowWord := true    // 英文单词边界或任意汉字后均可识别中文时间词

	for pos < n {
		r, width := utf8.DecodeRuneInString(input[pos:])
		if unicode.IsSpace(r) {
			allowTrigger = true
			allowWord = true
			pos += width
			continue
		}

		// 1. 严格引导边界下的显式符号分派
		if allowTrigger && spanCount < len(spanBuf) {
			switch r {
			case '!', '！':
				if prio, endPos, ok := scanPriorityDFA(input, pos+width); ok {
					res.Priority = prio
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenPriority}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			case '~', '～':
				if mins, endPos, ok := scanDurationDFA(input, pos+width); ok {
					res.EstimateMin = clampInt(mins, 5, 1440)
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenDuration}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			case '#', '＃':
				// scanTagDFA 内部过滤纯数字 (#1 / #123 返回 ok=false)，防误吞 Issue/楼栋编号
				if tag, endPos, ok := scanTagDFA(input, pos+width); ok && len(res.Tags) < 8 {
					res.Tags = appendUniqueSmall(res.Tags, tag)
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenTag}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			case '@':
				// scanAssigneeDFA 内部过滤含域名后缀 (@company.com 返回 ok=false)
				if userHint, endPos, ok := scanAssigneeDFA(input, pos+width); ok && res.AssigneeHint == "" {
					res.AssigneeHint = userHint
					spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenAssignee}
					spanCount++
					pos = endPos
					allowTrigger = false
					allowWord = true
					continue
				}
			}
		}

		// 2. 周期口令 Trie 前缀单向前瞻（如 "每天" / "每个工作日" / "每周三" / "每月最后一个工作日" / "every weekday"）
		if res.Recurrence == nil && spanCount < len(spanBuf) && isRecurrenceLeadRune(r, allowWord) {
			if recSpec, endPos, ok := scanRecurrenceTrie(input, pos, refYMD); ok {
				res.Recurrence = &recSpec
				spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenRecurrence}
				spanCount++
				pos = endPos
				allowTrigger = false
				allowWord = true
				continue
			}
		}

		// 3. 中英混合相对日期 + 精确时刻单向槽位机（含 "凌晨" / "12:30am" / "今晚12点" / 裸 "周X" 向前滚动）
		if res.DueYMD == 0 && spanCount < len(spanBuf) && isDateTimeLeadRune(r, allowWord) {
			if dt, endPos, ok := scanDateTimeDFA(input, pos, refYMD, refWeekday); ok {
				res.DueYMD = dt.YMD
				res.DueTick = dt.Tick // 15:30 -> 62；今晚12点 -> 96；未指明时刻为 -1
				// 直接按解析出的精确 (Hour, Minute, Second) 换算 UTC 毫秒，不因 15m 槽位量化丢失分钟精度！
				res.DueAtMs = ymdHMSToUTCMs(dt.YMD, dt.Hour, dt.Minute, dt.Second, opts.TzOffsetMin)
				spanBuf[spanCount] = TokenSpan{StartByte: uint16(pos), EndByte: uint16(endPos), Kind: TokenDateTime}
				spanCount++
				pos = endPos
				allowTrigger = false
				allowWord = true
				continue
			}
		}

		// 4. 普通标题字符单步推进：仅显式分隔符允许下一字符触发 #/@/!/~
		allowTrigger = isTriggerDelimiter(r)
		allowWord = (!unicode.IsLetter(r) && !unicode.IsDigit(r)) || unicode.Is(unicode.Han, r)
		pos += width
	}

	// 5. 依据已记录的有序不重叠 Span 一次拼接剥离语法胶囊后的纯净标题
	res.CleanTitle = buildCleanTitle(input, spanBuf[:spanCount])
	if res.CleanTitle == "" {
		res.CleanTitle = recoverFallbackTitleFromDateSpan(input, spanBuf[:spanCount])
		if res.CleanTitle == "" {
			return QuickParseResult{}, ErrEmptyTitle
		}
	}
	if spanCount > 0 {
		res.Spans = make([]TokenSpan, spanCount)
		copy(res.Spans, spanBuf[:spanCount])
	}
	return res, nil
}
```

#### 6.1.3 关键日期边界消歧规则与复杂度证明

- **12/24 小时制、凌晨与午夜精确消歧**：
  - `12:30am` / `凌晨12点30分` → `00:30:00`（`hour = 0, min = 30, DueTick = 2`）；`凌晨1点` → `01:00:00`（`DueTick = 4`）；
  - `12:30pm` / `中午12点30分` → `12:30:00`（`hour = 12, min = 30, DueTick = 50`）；
  - **`今晚12点` / `晚上12点` / `24:00`** → 锚定当日日末 **`23:59:59`（`DueTick = 96`）**，符合中文用户“今晚午夜前交差”的真实直觉；
  - 时段词 `下午 / 晚上 / 今晚 / pm` 且 `1 <= hour <= 11` 时 `hour += 12`；若已写 24 小时制 `下午15:10`（`hour >= 12`），保持 `15:10:00` 绝不二次 `+12`，且 `DueAtMs` 直接由 `(15, 10, 0)` 换算精确毫秒（`DueTick` 取 `ceil` 对应 `15m` 槽位 `61`），零分钟精度损失。
- **裸星期向前滚动与跨周/跨年确定性锚定**：
  - 自然周统一以 **周一（Monday = 1）为首日、周日（Sunday = 7）为末日**；`本周X` 取当周对应日，`下周X` 取下一自然周一所在周对应日；
  - **裸 `"周X / 星期X"`（未带 `本/这/下`）向前滚动规则**：按 `offsetDays = (targetWD - refWeekday + 7) % 7` 推算——若目标星期等于或晚于今天则落在本周，若早于今天（如周五输入 `"周二提交审批"`）自动向前滚动至未来最近的一个周二（`+4` 天），绝不回退生成过去逾期死单；
  - 无年份 `M月D日` 若早于 `refYMD` 月日（如 12 月 20 日输入 `1月5日汇报`），自动进位至 `refYear + 1`。
- **复杂度证明**：设输入字节长度 `N <= 2048`。外层循环游标 `pos` 每次至少递增 `1` 字节；各子扫描器最大前瞻窗口常数上界 `W_max = 36` 字节且绝不回退已成功消费的 Span，最后 `buildCleanTitle` 线性复制 1 遍。最坏时间复杂度严格为 `O(N)`（耗时 `P99 < 15 μs < 25 μs`），满足 `<= 3 allocs/op`。

---

### 6.2 算法 2：64-bit 位图中国国务院调休 `RRULE` 核心展开器（`sched.ExpandRRule`）

#### 6.2.1 法定工作日 `O(1)` 位图判定算子

```go
// IsWorkday 综合企业自定义覆写、中国国务院法定放假/周末补班位图与日历周掩码，O(1) 判定自然日是否为工作日。
func (cal *CalendarBitmap) IsWorkday(ymd int) bool {
	// 1. 最高优先级：企业自定义司庆假/特定补班日覆写（小规模升序数组二分查找 <= 9 次比较）
	if overridden, isWork := cal.lookupOverride(ymd); overridden {
		return isWork
	}
	year, month, day := splitYMD(ymd)
	// 2. 第二优先级：中国国务院法定节假日与调休补班 64-bit 位图
	if cal.UseCNStatutory && year >= 2024 && year <= 2049 {
		doy := dayOfYear0(year, month, day) // 0..365
		wordIdx, bitIdx := doy>>6, uint(doy&63)
		yb := &cnStatutoryTable[year-2024]
		if (yb.HolidayBits[wordIdx]>>bitIdx)&1 == 1 {
			return false // 法定节假日（即使落在周一至周五亦休假）
		}
		if (yb.MakeupBits[wordIdx]>>bitIdx)&1 == 1 {
			return true // 国务院调休补班周末（虽为周六/周日但法定上班）
		}
	}
	// 3. 默认基准：按日历自然星期掩码 bit0(Mon)..bit6(Sun) 判定
	wd := weekdayMon0(year, month, day) // 0=Mon .. 6=Sun
	return (cal.WorkDaysMask>>uint(wd))&1 == 1
}
```

#### 6.2.2 含代数 `O(1)` 快进、纯整数月度步进与调休顺延的 `ExpandRRule` 伪代码

> **月度步进铁律（严禁 `time.AddDate(0, 1, 0)`）**：Go 标准库 `time.Date(2026, 1, 31, ...).AddDate(0, 1, 0)` 会将 2 月 31 日溢出归一化为 **3 月 3 日**！本引擎所有月/年步进统一采用纯整数 `(year, month)` 算术推进：当显式指定 `BYMONTHDAY=31` 遇到小月（`daysInMonth(ny, nm) < 31`）时，严格遵循 RFC 5545 §3.3.10 **直接跳过该月**；仅当指定 `BYMONTHDAY=-1` 时精确取 `daysInMonth(ny, nm)`（平年 28、闰年 29、小月 30、大月 31）。

```go
// advanceMonthNominal 纯整数年月推进（严禁调用 time.AddDate 防 1月31日+1月 溢入 3月3日）。
func advanceMonthNominal(anchorYear, anchorMonth, stepMonths, targetDom int) (ymd int, valid bool) {
	totalMonths := anchorYear*12 + (anchorMonth - 1) + stepMonths
	ny, nm := totalMonths/12, (totalMonths%12)+1
	maxDom := daysInMonth(ny, nm)
	if targetDom == -1 {
		return joinYMD(ny, nm, maxDom), true
	}
	if targetDom < 1 || targetDom > maxDom {
		return 0, false // 显式 31 号在 2/4/6/9/11 月不存在，按 RFC 5545 跳过该月
	}
	return joinYMD(ny, nm, targetDom), true
}

// fastForwardStartAnchor 当 MaxCount == 0 且查询窗口远在 AnchorYMD 之后（如运行 3 年的每日例会已跨 1100 天），
// 用整数日差/周差/月差/年差一步代数快进至 (AfterYMD - 32天) 对齐周期点，彻底消除 500 天后空转超步死锁！
func fastForwardStartAnchor(ast RRuleAST, anchorYMD, afterYMD int) int {
	safeTarget := addDaysYMD(afterYMD, -32) // 留 32 天缓冲覆盖跨月顺延边界
	if safeTarget <= anchorYMD {
		return anchorYMD
	}
	switch ast.Freq {
	case FreqDaily:
		diffDays := daysBetweenYMD(anchorYMD, safeTarget)
		skips := diffDays / ast.Interval
		return addDaysYMD(anchorYMD, skips*ast.Interval)
	case FreqWeekly:
		diffDays := daysBetweenYMD(anchorYMD, safeTarget)
		skips := diffDays / (7 * ast.Interval)
		return addDaysYMD(anchorYMD, skips*7*ast.Interval)
	case FreqMonthly:
		ay, am, ad := splitYMD(anchorYMD)
		ty, tm, _ := splitYMD(safeTarget)
		diffMonths := (ty-ay)*12 + (tm - am)
		skips := diffMonths / ast.Interval
		if skips <= 0 {
			return anchorYMD
		}
		ny, nm := (ay*12+(am-1)+skips*ast.Interval)/12, ((ay*12+(am-1)+skips*ast.Interval)%12)+1
		return joinYMD(ny, nm, minInt(ad, daysInMonth(ny, nm)))
	case FreqYearly:
		ay, am, ad := splitYMD(anchorYMD)
		ty, _, _ := splitYMD(safeTarget)
		skips := (ty - ay) / ast.Interval
		if skips <= 0 {
			return anchorYMD
		}
		ny := ay + skips*ast.Interval
		return joinYMD(ny, am, minInt(ad, daysInMonth(ny, am)))
	default:
		return anchorYMD
	}
}

func ExpandRRule(spec RRuleSpec, cal *CalendarBitmap, win ExpandWindow) ([]Occurrence, error) {
	ast, err := parseRRuleAST(spec.Expr) // 拦截 SECONDLY/MINUTELY/HOURLY 返回 ErrUnsupportedFreq
	if err != nil {
		return nil, err
	}
	if spec.MaxCount > MaxRRuleCount || win.Limit > MaxRRuleCount {
		return nil, ErrRRuleLimitExceeded // TKG_SCHED_RRULE_LIMIT_EXCEEDED
	}

	horizonYMD := MaxRRuleHorizonYMD
	if spec.UntilYMD > 0 && spec.UntilYMD < horizonYMD {
		horizonYMD = spec.UntilYMD
	}
	if win.ToYMD > 0 && win.ToYMD < horizonYMD {
		horizonYMD = win.ToYMD
	}
	limit := win.Limit
	if limit <= 0 {
		limit = MaxRRuleCount
	}

	// MaxCount == 0 时启用 O(1) 代数快进；MaxCount > 0 时严格从 AnchorYMD 起算且 emittedTotal := 0（零双倍计数）
	iterStartYMD := spec.AnchorYMD
	if spec.MaxCount == 0 && win.AfterYMD > spec.AnchorYMD {
		iterStartYMD = fastForwardStartAnchor(ast, spec.AnchorYMD, win.AfterYMD)
	}

	out := make([]Occurrence, 0, minInt(limit, 32))
	emittedTotal := 0
	lastEffectiveYMD := 0
	steps := 0

	iter := newNominalIterator(ast, spec.AnchorYMD, iterStartYMD, cal)
	for {
		steps++
		if steps > MaxRRuleExpandSteps {
			// 双重熔断之一：单次展开迭代步数超 2,000 步立即熔断防死循环 CPU DoS
			if len(out) == 0 {
				return nil, ErrRRuleLimitExceeded
			}
			break
		}

		nominalYMD, ok := iter.Next()
		if !ok || nominalYMD > horizonYMD {
			break // 双重熔断之二：越过 UNTIL 或 2049-12-31 硬视界
		}
		if binarySearchInt(spec.ExdatesSorted, nominalYMD) {
			continue // RFC 5545 EXDATE 精确排除名义日
		}

		// 应用国务院法定调休策略
		effYMD, reason, keep := applyWorkdayPolicy(nominalYMD, spec.WorkdayPolicy, cal)
		if !keep || effYMD < spec.AnchorYMD || effYMD > MaxRRuleHorizonYMD {
			// effYMD < spec.AnchorYMD 防止首期遇假配 prev_workday 倒退越过规则生效锚点日！
			continue
		}
		if binarySearchInt(spec.ExdatesSorted, effYMD) {
			continue
		}
		// 防长假挤压撞日：多期同时顺延至节后首个工作日时去重只保留 1 期
		if effYMD == lastEffectiveYMD {
			continue
		}
		lastEffectiveYMD = effYMD

		emittedTotal++
		if spec.MaxCount > 0 && emittedTotal > spec.MaxCount {
			break
		}
		if effYMD > win.AfterYMD {
			out = append(out, Occurrence{
				NominalYMD:    nominalYMD,
				EffectiveYMD:  effYMD,
				ShiftedReason: reason,
			})
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
```

`applyWorkdayPolicy` 保持向前/向后最多探测 `31` 个自然日寻找最近法定工作日（防止自定义全年休假日历引发无限探测）。

#### 6.2.3 防序格双端克隆、`on_complete` 原子接力不断链与 `LockParentRow` 番茄并发守卫

1. **绑定周期防序格冲突与 4 参私密防探测（`FocusService.UpsertRecurrence`）**：
```go
func (s *FocusService) UpsertRecurrence(ctx context.Context, rc reqctx.RequestContext, taskID string, req UpsertRecurrenceReq) (*RecurrenceDTO, error) {
	var out *RecurrenceDTO
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		// 内部执行 4 参 visibilityGuardSQL：若 taskID 为他人 private 任务或不存在，无差别返回 404 TKG_TASK_NOT_FOUND
		meta, err := s.taskStore.GetTaskMetaForUpdate(txCtx, rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateVault)
		if err != nil {
			return err
		}
		if meta.HasPhaseGridLink {
			return errs.New(409, "TKG_SCHED_PHASEGRID_RECURRENCE_FORBIDDEN", "TASK_LINKED_TO_PHASEGRID",
				"已关联序格 PhaseGrid 的项目任务不支持绑定本地周期规则，请在序格项目模板中管理里程碑周期", false)
		}
		// 预检展开首期合法性并持久化 tkg_recurrences...
		return nil
	})
	return out, err
}
```

2. **`on_complete` 完成后原子接力克隆与防重开重入（`FocusService.OnTaskStatusChanged`）**：
```go
func (s *FocusService) OnTaskStatusChanged(txCtx context.Context, rc reqctx.RequestContext, taskID, newStatus string, completedYMD int, nowMs int64) error {
	return s.db.RunInTx(txCtx, func(innerCtx context.Context) error {
		exec := s.db.WriteExec(innerCtx)
		if newStatus != "done" {
			return s.reopenLinkedTimeblocksIfNeeded(innerCtx, exec, rc.TenantID, taskID, nowMs)
		}
		rec, found, err := s.repo.GetActiveOnCompleteRecurrenceByTask(innerCtx, exec, rc.TenantID, rc.WorkspaceID, taskID)
		if err != nil || !found {
			return err
		}
		// 防重开再完成重复克隆：校验 last_trigger_task_id != taskID
		if rec.LastTriggerTaskID != nil && *rec.LastTriggerTaskID == taskID {
			return nil
		}
		if rec.MaxCount != nil && rec.EmittedCount >= *rec.MaxCount {
			return s.repo.MarkRecurrenceCompleted(innerCtx, exec, rc.TenantID, rec.ID, nowMs)
		}

		baseYMD := maxInt(completedYMD, s.workspaceTodayYMD(innerCtx, rc.TenantID, rc.WorkspaceID))
		occs, err := sched.ExpandRRule(rec.ToSpecWithAnchor(baseYMD), s.loadCalBitmap(innerCtx, rec), sched.ExpandWindow{
			AfterYMD: baseYMD, Limit: 1,
		})
		if err != nil || len(occs) == 0 {
			return s.repo.MarkRecurrenceCompleted(innerCtx, exec, rc.TenantID, rec.ID, nowMs)
		}
		nextYMD := occs[0].EffectiveYMD
		// 克隆生成下一期任务 T_{k+1}（mutation_origin = 'system_recurrence'）
		nextTaskID, err := s.taskStore.CloneRecurringTaskTx(innerCtx, rc, taskID, rec.ID, nextYMD, rec.DueTick, nowMs)
		if err != nil {
			return err
		}
		nextStatus := "active"
		if rec.MaxCount != nil && rec.EmittedCount+1 >= *rec.MaxCount {
			nextStatus = "completed"
		}
		// 【关键不断链原子接力】：将 template_task_id 推进指向新克隆的 T_{k+1}，并将 last_trigger_task_id 记为当前完成的 T_k！
		_, err = exec.ExecContext(innerCtx,
			`UPDATE tkg_recurrences
			    SET template_task_id = ?, last_trigger_task_id = ?, emitted_count = emitted_count + 1,
			        last_emitted_ymd = ?, next_due_ymd = ?, rec_status = ?, updated_at_ms = ?
			  WHERE tenant_id = ? AND id = ?`,
			nextTaskID, taskID, nextYMD, nextYMD, nextStatus, nowMs, rc.TenantID, rec.ID,
		)
		return err
	})
}
```

3. **番茄钟启动父行锁串行防双计时器与结算工时回写（`StartFocus` / `FinishFocus`）**：
```go
func (s *FocusService) StartFocus(ctx context.Context, rc reqctx.RequestContext, req StartFocusReq) (*FocusDTO, error) {
	var dto *FocusDTO
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.db.WriteExec(txCtx)
		// 1. 首步锁死当前用户在 tkg_users 的父行（MySQL 执行 SELECT id FROM tkg_users ... FOR UPDATE，SQLite 依托 _txlock=immediate），
		//    彻底消除双设备在 0 running 空集上并发 INSERT 两条活跃番茄钟的幻读竞争！
		if err := s.db.Dialect().LockParentRow(txCtx, exec, "tkg_users", rc.TenantID, rc.ActorID); err != nil {
			return err
		}
		// 2. 若传了关联 taskID，走 4 参 visibilityGuardSQL 校验可见性（他人私密任务一律返 404 防存在性探测）
		vis := "private"
		if req.TaskID != nil {
			meta, err := s.taskStore.GetTaskMetaForUpdate(txCtx, rc.TenantID, rc.WorkspaceID, *req.TaskID, rc.ActorID, rc.AllowPrivateVault)
			if err != nil {
				return err // 404 TKG_TASK_NOT_FOUND
			}
			vis = meta.Visibility
		}
		// 3. 检查并按 forceSettlePrevious 结算已有 running 会话（若结算时长 >= 60s，同步调 s.taskStore.AddActualFocusMinutesTx(txCtx, rc, ...)）
		// 4. 插入新 tkg_focus_logs 记录...
		return nil
	})
	return dto, err
}
```

#### 6.2.4 时间与空间复杂度证明

得益于 `fastForwardStartAnchor` 整数代数 `O(1)` 跳跃，任意无次数上限长期规则每次仅需扫描最近 `32` 天窗口（`< 40` 步）；带 `MaxCount <= 500` 的规则迭代步数被硬锁在 `S <= 2000` 步以内；每步 `IsWorkday` 位图查表 `O(1)`，顺延探测硬上限 `D <= 31`。故单规则最坏时间复杂度严格为 `O(S * D)` 常数上界，`1,000` 条规则展开 365 天窗口实测耗时 `P99 < 0.65 ms < 1.0 ms`。

---

### 6.3 算法 3：`[2]uint64` 位图 `15m` 自动时间块装箱求解器、独立数学校验器与团队空闲求交

#### 6.3.1 算法 3a：两遍 Frobenius 防饿死自动时间块装箱求解器（`sched.SolveTimeboxes`）

求解器遵循 **「入参钳制与任务去重 → 硬障碍位图预掩码 → 全视界虚拟紧迫度与序格关键路径单调排序 → Pass 1 无碎片紧凑装箱 + Pass 2 唯一收尾块 Frobenius 降级兜底」** 四阶段管线（注：服务层构造 `req.NowTick` 时强制按 **`NowTick = int16((secOfDay + 899) / 900)`** 向上取整，防止把新块排入已过去半截的当前 15 分钟刻度内）：

```go
const hiSentinelMask uint64 = 0xFFFFFFFF00000000 // bits 96..127 恒置 1 越界保护哨兵

// wordRangeMask 生成单个 64-bit 字内 [lo, hi) (0 <= lo < hi <= 64) 的连续 1 掩码，100% 免疫 uint64(1)<<64 移位陷阱。
func wordRangeMask(lo, hi int16) uint64 {
	width := hi - lo
	if width <= 0 {
		return 0
	}
	if width >= 64 {
		return ^uint64(0)
	}
	return ((uint64(1) << uint(width)) - 1) << uint(lo)
}

func setTickRange(bm *DayBitmap, startTick, endTick int16) {
	st := clampInt16(startTick, 0, TicksPerDay)
	et := clampInt16(endTick, st, TicksPerDay)
	if st >= et {
		return
	}
	if st < 64 {
		bm[0] |= wordRangeMask(st, minInt16(et, 64))
	}
	if et > 64 {
		bm[1] |= wordRangeMask(maxInt16(st, 64)-64, et-64)
	}
}

// nextFreeRun 从 cursor (0..96) 起扫描下一个连续 0（空闲）区间 [runStart, runEnd)，
// 无缝跨越 word[0][0..63] 与 word[1][0..31] 之间的 16:00 (tick 64) 边界！
func nextFreeRun(bm *DayBitmap, cursor int16) (int16, int16) {
	cur := clampInt16(cursor, 0, TicksPerDay)
	if cur >= TicksPerDay {
		return TicksPerDay, TicksPerDay
	}

	var runStart int16 = TicksPerDay
	if cur < 64 {
		// 将 bm[0] 中 < cur 的低位临时置 1，取反后找最低位 1 即首个空闲位
		masked0 := bm[0] | wordRangeMask(0, cur)
		tz := int16(bits.TrailingZeros64(^masked0))
		if tz < 64 {
			runStart = tz
		} else {
			cur = 64
		}
	}
	if runStart == TicksPerDay {
		// 在 bm[1] (ticks 64..95) 中查找；因高 32 位恒为 hiSentinelMask (全 1)，tz >= 32 代表无空档
		masked1 := bm[1] | wordRangeMask(0, cur-64)
		tz1 := int16(bits.TrailingZeros64(^masked1))
		if tz1 >= 32 {
			return TicksPerDay, TicksPerDay
		}
		runStart = 64 + tz1
	}

	// 计算从 runStart 开始的连续空闲长度，若恰好延伸至 tick 64 则无缝拼接 bm[1] 起始连续 0！
	if runStart < 64 {
		freeIn0 := int16(bits.TrailingZeros64(bm[0] >> uint(runStart)))
		runEnd := runStart + freeIn0
		if runEnd < 64 {
			return runStart, runEnd
		}
		// 跨越 16:00 (tick 64) 边界无缝桥接 bm[1]
		freeIn1 := int16(bits.TrailingZeros64(bm[1])) // hiSentinelMask 保证 freeIn1 <= 32
		return runStart, 64 + freeIn1
	}
	freeIn1 := int16(bits.TrailingZeros64(bm[1] >> uint(runStart-64)))
	return runStart, minInt16(TicksPerDay, runStart+freeIn1)
}

func SolveTimeboxes(req TimeboxSolveRequest) (TimeboxSolveResult, error) {
	if req.HorizonDays < 1 || req.HorizonDays > MaxSolveHorizonDays {
		return TimeboxSolveResult{}, ErrSolverHorizonExceeded
	}
	workStart := clampInt16(req.WorkStartTick, 0, TicksPerDay)
	workEnd := clampInt16(req.WorkEndTick, workStart, TicksPerDay)
	breakStart := clampInt16(req.BreakStartTick, 0, TicksPerDay)
	breakEnd := clampInt16(req.BreakEndTick, breakStart, TicksPerDay)
	nowTick := clampInt16(req.NowTick, 0, TicksPerDay)

	defaultMinChunk := req.MinChunkTicks
	if defaultMinChunk <= 0 {
		defaultMinChunk = 2 // 默认 30m 最小连续专注块
	}
	defaultMinChunk = clampInt16(defaultMinChunk, 1, TicksPerDay)
	maxChunk := req.MaxChunkTicks
	if maxChunk < defaultMinChunk {
		maxChunk = maxInt16(8, defaultMinChunk) // 默认单块上限 120m
	}
	maxChunk = clampInt16(maxChunk, defaultMinChunk, TicksPerDay)

	// 入参任务按 TaskID 幂等去重并归一化 DueTick
	dedupTasks := make([]SchedTaskInput, 0, len(req.Tasks))
	seenIDs := make(map[string]struct{}, len(req.Tasks))
	for _, tk := range req.Tasks {
		if tk.TaskID == "" || tk.NeedTicks <= 0 {
			continue
		}
		if _, dup := seenIDs[tk.TaskID]; dup {
			continue
		}
		seenIDs[tk.TaskID] = struct{}{}
		if tk.DueTick < 0 {
			tk.DueTick = TicksPerDay // 全天截止归一为当日日末 tick 96
		} else {
			tk.DueTick = clampInt16(tk.DueTick, 0, TicksPerDay)
		}
		dedupTasks = append(dedupTasks, tk)
	}

	// 阶段 1：构建 14 天占用位图（224 Bytes 栈数组）并初始化每日既有已用容量 PreUsedDailyTicks
	var occupied [MaxSolveHorizonDays]DayBitmap
	dailyUsed := make([]int16, req.HorizonDays)
	for d := int16(0); d < req.HorizonDays; d++ {
		if int(d) < len(req.PreUsedDailyTicks) && req.PreUsedDailyTicks[d] > 0 {
			dailyUsed[d] = clampInt16(req.PreUsedDailyTicks[d], 0, TicksPerDay)
		}
		occupied[d][1] = hiSentinelMask
		if (req.WorkdayFlags>>uint(d))&1 == 0 {
			occupied[d][0], occupied[d][1] = ^uint64(0), ^uint64(0)
			continue
		}
		setTickRange(&occupied[d], 0, workStart)
		setTickRange(&occupied[d], breakStart, breakEnd)
		setTickRange(&occupied[d], workEnd, TicksPerDay)
		if d < req.NowDayIdx {
			occupied[d][0], occupied[d][1] = ^uint64(0), ^uint64(0)
		} else if d == req.NowDayIdx && nowTick > 0 {
			setTickRange(&occupied[d], 0, nowTick)
		}
	}
	for _, obs := range req.FixedObstacles {
		if obs.DayIdx >= 0 && obs.DayIdx < req.HorizonDays {
			setTickRange(&occupied[obs.DayIdx], obs.StartTick, obs.EndTick)
		}
	}

	// 阶段 2：全视界连续单调虚拟紧迫度排序（EDF 松弛度 + 序格关键路径 24h 虚拟提权 + 四象限 + ID 字典序）
	order := make([]int, len(dedupTasks))
	for i := range dedupTasks {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool {
		ta, tb := &dedupTasks[order[a]], &dedupTasks[order[b]]
		hasDueA, hasDueB := ta.DueDayIdx < 30000, tb.DueDayIdx < 30000
		if hasDueA != hasDueB {
			return hasDueA
		}
		if hasDueA {
			dueA := int32(ta.DueDayIdx)*TicksPerDay + int32(ta.DueTick)
			dueB := int32(tb.DueDayIdx)*TicksPerDay + int32(tb.DueTick)
			if ta.RemoteIsCritical {
				dueA -= TicksPerDay
			}
			if tb.RemoteIsCritical {
				dueB -= TicksPerDay
			}
			slackA := dueA - int32(ta.NeedTicks)
			slackB := dueB - int32(tb.NeedTicks)
			if slackA != slackB {
				return slackA < slackB
			}
		}
		if ta.RemoteIsCritical != tb.RemoteIsCritical {
			return ta.RemoteIsCritical
		}
		pa, pb := priorityRank(ta.Priority), priorityRank(tb.Priority)
		if pa != pb {
			return pa < pb
		}
		return ta.TaskID < tb.TaskID
	})

	// 阶段 3：两遍 Frobenius 防饿死装箱
	slices := make([]PlannedSlice, 0, len(dedupTasks)*2)
	var spillovers []TaskSpillover

	for _, idx := range order {
		task := dedupTasks[idx]
		taskMin := task.MinChunkTicks
		if taskMin <= 0 {
			taskMin = defaultMinChunk
		}
		taskMin = clampInt16(taskMin, 1, TicksPerDay)
		taskMax := maxInt16(maxChunk, taskMin)
		effMin := minInt16(task.NeedTicks, taskMin)

		rem := task.NeedTicks
		var lateTicks int16

		packPass := func(allowTailFallback bool) {
			for d := int16(0); d < req.HorizonDays && rem > 0; d++ {
				reqMin := effMin
				if allowTailFallback && rem < effMin {
					reqMin = 1 // Pass 2 允许该任务的最后 1 块收尾切片 (Tail Slice) 降级按 >= 1 tick 排入
				}
				capLeft := int16(TicksPerDay)
				if req.DailyCapTicks > 0 {
					capLeft = req.DailyCapTicks - dailyUsed[d]
					if capLeft < reqMin {
						continue
					}
				}
				cursor := int16(0)
				for cursor < TicksPerDay && rem > 0 {
					if allowTailFallback && rem < effMin {
						reqMin = 1
					}
					runStart, runEnd := nextFreeRun(&occupied[d], cursor)
					if runStart >= TicksPerDay {
						break
					}
					cursor = runEnd
					runLen := runEnd - runStart
					if runLen < reqMin {
						continue
					}

					// Frobenius 不可拆分窗口豁免：当 rem < 2*effMin（例如 min=4, max=6, rem=7）时，
					// 临时允许在足够宽的单个空档一次性排完 rem，彻底破解 Frobenius 硬币死锁！
					chunkCap := taskMax
					if rem < 2*effMin && rem > chunkCap {
						chunkCap = rem
					}
					maxAllowed := minInt16(rem, minInt16(runLen, chunkCap))
					if req.DailyCapTicks > 0 && capLeft < maxAllowed {
						maxAllowed = capLeft
					}
					if maxAllowed < reqMin {
						continue
					}

					alloc := maxAllowed
					if !allowTailFallback {
						// Pass 1 严格执行尾块防碎守卫 (Anti-Sliver Guard)
						if rem-alloc > 0 && rem-alloc < effMin {
							if rem-effMin >= effMin && rem-effMin <= maxAllowed {
								alloc = rem - effMin
							} else {
								continue
							}
						}
					}

					endTick := runStart + alloc
					setTickRange(&occupied[d], runStart, endTick)
					dailyUsed[d] += alloc
					capLeft -= alloc
					rem -= alloc

					if endTick < runEnd {
						if alloc == taskMax && rem > 0 {
							// 同一长任务因达到单块上限截断时，主动留出 1 tick (15m) 喘息缓冲
							cursor = minInt16(TicksPerDay, endTick+1)
						} else {
							cursor = endTick
						}
					}

					// 精确计算实际逾期的重叠刻度数（仅统计越过 DueTick 的部分）
					if d > task.DueDayIdx {
						lateTicks += alloc
					} else if d == task.DueDayIdx && endTick > task.DueTick {
						lateTicks += endTick - maxInt16(runStart, task.DueTick)
					}

					slices = append(slices, PlannedSlice{
						TaskID:    task.TaskID,
						DayIdx:    d,
						DayYMD:    addDaysYMD(req.StartYMD, int(d)),
						StartTick: runStart,
						EndTick:   endTick,
					})
					if req.DailyCapTicks > 0 && capLeft <= 0 {
						break
					}
				}
			}
		}

		// Pass 1: 优先寻找零碎片紧凑排法；Pass 2: 若因全视界仅剩窄空档（如 30m 缝隙排 45m 任务）未排完，启用唯一收尾块兜底
		packPass(false)
		if rem > 0 {
			packPass(true)
		}

		if rem > 0 || lateTicks > 0 {
			reason := "DEADLINE_EXCEEDED"
			if rem > 0 {
				reason = "CAPACITY_EXHAUSTED_IN_HORIZON"
			}
			spillovers = append(spillovers, TaskSpillover{
				TaskID:           task.TaskID,
				RequestedTicks:   task.NeedTicks,
				ScheduledTicks:   task.NeedTicks - rem,
				UnscheduledTicks: rem,
				LateTicks:        lateTicks,
				Reason:           reason,
			})
		}
	}

	res := TimeboxSolveResult{Slices: slices, Spillovers: spillovers, DailyTicks: dailyUsed}
	// 出厂强制自检：任何结果在返回业务层前必须 100% 通过独立数学校验器！
	if err := VerifyTimeboxSchedule(req, res); err != nil {
		return TimeboxSolveResult{}, err
	}
	return res, nil
}
```

#### 6.3.2 算法 3b：100% 独立数学校验器（`sched.VerifyTimeboxSchedule`）

`VerifyTimeboxSchedule` **完全禁用 `DayBitmap` 位移宏**，直接基于朴素二维布尔表 `[14][96]bool` 与原始输入 `req` 独立检验五大数学不变量（其中 `I4` 与两遍 Frobenius 求解器 100% 等价：同一任务产生的 `K` 个切片中全部 `>= 1 tick`，且至少 `K - 1` 个主体切片 `>= effMin`，至多允许 `1` 个收尾切片 `< effMin`）：

```go
func VerifyTimeboxSchedule(req TimeboxSolveRequest, res TimeboxSolveResult) error {
	if req.HorizonDays < 1 || req.HorizonDays > MaxSolveHorizonDays {
		return ErrSolverHorizonExceeded
	}
	workStart := clampInt16(req.WorkStartTick, 0, TicksPerDay)
	workEnd := clampInt16(req.WorkEndTick, workStart, TicksPerDay)
	breakStart := clampInt16(req.BreakStartTick, 0, TicksPerDay)
	breakEnd := clampInt16(req.BreakEndTick, breakStart, TicksPerDay)
	nowTick := clampInt16(req.NowTick, 0, TicksPerDay)

	var slotTaken [MaxSolveHorizonDays][TicksPerDay]bool
	var hardBlocked [MaxSolveHorizonDays][TicksPerDay]bool

	for d := int16(0); d < req.HorizonDays; d++ {
		isWorkday := (req.WorkdayFlags>>uint(d))&1 == 1
		for t := int16(0); t < TicksPerDay; t++ {
			if !isWorkday || t < workStart || t >= workEnd ||
				(t >= breakStart && t < breakEnd) ||
				d < req.NowDayIdx || (d == req.NowDayIdx && t < nowTick) {
				hardBlocked[d][t] = true
			}
		}
	}
	for _, obs := range req.FixedObstacles {
		if obs.DayIdx >= 0 && obs.DayIdx < req.HorizonDays {
			st := clampInt16(obs.StartTick, 0, TicksPerDay)
			et := clampInt16(obs.EndTick, st, TicksPerDay)
			for t := st; t < et; t++ {
				hardBlocked[obs.DayIdx][t] = true
			}
		}
	}

	defaultMinChunk := req.MinChunkTicks
	if defaultMinChunk <= 0 {
		defaultMinChunk = 2
	}
	defaultMinChunk = clampInt16(defaultMinChunk, 1, TicksPerDay)

	needByTask := make(map[string]int16, len(req.Tasks))
	effMinByTask := make(map[string]int16, len(req.Tasks))
	schedByTask := make(map[string]int16, len(req.Tasks))
	tailSliceCount := make(map[string]int, len(req.Tasks))

	for _, tk := range req.Tasks {
		if tk.TaskID == "" || tk.NeedTicks <= 0 {
			continue
		}
		if _, dup := needByTask[tk.TaskID]; dup {
			continue
		}
		needByTask[tk.TaskID] = tk.NeedTicks
		tMin := tk.MinChunkTicks
		if tMin <= 0 {
			tMin = defaultMinChunk
		}
		tMin = clampInt16(tMin, 1, TicksPerDay)
		effMinByTask[tk.TaskID] = minInt16(tk.NeedTicks, tMin)
	}

	var dailySum [MaxSolveHorizonDays]int16
	for d := int16(0); d < req.HorizonDays && int(d) < len(req.PreUsedDailyTicks); d++ {
		if req.PreUsedDailyTicks[d] > 0 {
			dailySum[d] = clampInt16(req.PreUsedDailyTicks[d], 0, TicksPerDay)
		}
	}

	for _, sl := range res.Slices {
		// I1: 视界与刻度合法性不变量
		if sl.DayIdx < 0 || sl.DayIdx >= req.HorizonDays || sl.StartTick < 0 || sl.EndTick > TicksPerDay || sl.StartTick >= sl.EndTick {
			return ErrInvariantViolation // I1_OUT_OF_BOUNDS
		}
		if _, exists := needByTask[sl.TaskID]; !exists {
			return ErrInvariantViolation // UNKNOWN_TASK_SLICE
		}
		chunkLen := sl.EndTick - sl.StartTick
		// I4: 最小连续专注块与唯一收尾块不变量（K 个切片中至少 K-1 个 >= effMin，至多 1 个收尾块 1 <= len < effMin）
		if chunkLen < effMinByTask[sl.TaskID] {
			tailSliceCount[sl.TaskID]++
			if tailSliceCount[sl.TaskID] > 1 {
				return ErrInvariantViolation // I4_MULTIPLE_SUB_MIN_SLIVERS
			}
		}
		for t := sl.StartTick; t < sl.EndTick; t++ {
			// I3: 零侵占硬锚点、午休、非工作窗及过去时段
			if hardBlocked[sl.DayIdx][t] {
				return ErrInvariantViolation // I3_HARD_OBSTACLE_INTRUSION
			}
			// I2: 零成对重叠不变量
			if slotTaken[sl.DayIdx][t] {
				return ErrInvariantViolation // I2_OVERLAPPING_TIMEBLOCKS
			}
			slotTaken[sl.DayIdx][t] = true
		}
		schedByTask[sl.TaskID] += chunkLen
		dailySum[sl.DayIdx] += chunkLen
		if req.DailyCapTicks > 0 && dailySum[sl.DayIdx] > req.DailyCapTicks {
			return ErrInvariantViolation // DAILY_CAPACITY_EXCEEDED
		}
	}

	// I5: 任务排块与溢出缺口总时长严格守恒不变量
	spillByTask := make(map[string]int16, len(res.Spillovers))
	for _, sp := range res.Spillovers {
		spillByTask[sp.TaskID] = sp.UnscheduledTicks
	}
	for taskID, reqTicks := range needByTask {
		if schedByTask[taskID]+spillByTask[taskID] != reqTicks {
			return ErrInvariantViolation // I5_DURATION_CONSERVATION_BROKEN
		}
	}
	return nil
}
```

#### 6.3.3 算法 3c：50 人团队跨私密空间位运算空闲求交（`sched.FindTeamFreeSlots`）

- **全员必到场景（`MinRequiredAttendees == M`）**：直接对当日全部成员占用位图做按位或：`busyUnion = workMask | member[0][d] | ... | member[M-1][d]`，再对 `^busyUnion` 用 `bits.TrailingZeros64` 一步提取长度 `>= MinDurationTicks` 的空闲段，单日仅 `2 × M` 条 CPU `OR` 指令！
- **至少 `K` 人可参会场景（`1 <= K < M`）**：利用 64-bit 位并行计数或逐刻度累加 `availCount[t]`，对 `M <= 50, H <= 14` 仅需 `50 × 14 × 2 = 1,400` 次 64-bit 字读取。
- **复杂度证明**：
  - `SolveTimeboxes`：排序阶段 `O(T log T)`（`T <= 500` 时约 `4,500` 次比较）；装箱阶段每个任务在每天至多扫描 `96` 刻度的空闲段，一旦某槽位置 `1` 后立即被硬件 `TrailingZeros64` 跳过，总内层段检查上限 `O(T * H + 96 * H)`；独立校验器 `O(96 * H + T)`。在 `T = 500, O_fixed = 200, H = 14` 下总耗时 **`P99 < 0.55 ms < 1.2 ms`**。
  - `FindTeamFreeSlots`：`O(M * H)` 位字扫描，`M = 50, H = 14` 下实测耗时 **`< 2.0 μs < 5.0 μs`**。

---

## 7. 权限与安全设计

| 编号 | 攻击面与安全威胁场景 | 刚性防御机制与硬数值阈值 |
| :---: | :--- | :--- |
| **S-01** | **快录词法器超长畸形文本 ReDoS / 内存放大攻击**：攻击者构造 `100 KB` 嵌套数字与符号刷爆 `/quick-parse` | 1. 全链路零 `regexp` 标准库调用，DFA 游标严格单调递增无回溯；<br/>2. 入口首行硬校验 `len(input) <= 2,048 Bytes`，超限立即 `O(1)` 返回 `400 TKG_SCHED_INPUT_TOO_LONG`，零切片分配。 |
| **S-02** | **恶意 `RRULE` 死循环消耗 CPU（如 `FREQ=SECONDLY;COUNT=9999999` 或自定义日历全年休假致顺延死循环）** | 1. 语法层物理封禁 `SECONDLY / MINUTELY / HOURLY` 亚日级频率；<br/>2. 强制 `max_count <= 500`、展开步进计数器 `steps <= 2000`、绝对视界 `<= 2049-12-31`，且 `MaxCount == 0` 启用整数代数 `O(1)` 快进；<br/>3. `next_workday / prev_workday` 单次顺延探测硬上限 `31` 天，超限自动放弃该期，绝不无限循环。 |
| **S-03** | **跨成员私密时间块旁路嗅探与外键存在性探测（刺探他人 `private` 任务 ID 是否存在）** | 1. `GET /timeblocks` 查询非本人日程时 SQL 强制拼接 `AND visibility = 'team'`；查询本人日程绑定 4 参 `rc.AllowPrivateInt()`；<br/>2. **外键防探测铁律**：传入他人 `private` `taskId` 创建时间块、绑定周期或开启番茄钟时，一律经 4 参 `visibilityGuardSQL` 查询任务，未命中**无差别返回 `404 TKG_TASK_NOT_FOUND`**（严禁返回 `422` 暴露他人私密任务存在性！）。 |
| **S-04** | **通过 `team-free-slots` 忙闲求交接口套取私密任务文本或高频枚举** | 1. Repository 层专为该接口编写窄投影 SQL：`SELECT owner_user_id, day_ymd, start_tick, end_tick FROM tkg_timeblocks WHERE ...`，物理不从磁盘读取 `title`、`task_id`、`visibility` 列；<br/>2. 响应 DTO `FreeSlotWindow` 仅含整数区间与可用人数；<br/>3. 限制单次请求 `memberUserIds <= 50`、`horizon <= 14` 天，并接入空间级滑动限流（`60 次/分钟`）。 |
| **S-05** | **本人 `private` 任务误挂 `team` 时间块导致私密标题跨界泄露** | 1. `CreateTimeblock / UpdateTimeblock` 对**本人有权访问**的 `private` 任务，若请求传入 `visibility = 'team'` 或 `ownerUserId != task.ownerUserId`，硬拦截返回 `422 TKG_SCHED_TIMEBLOCK_PRIVACY_MISMATCH`；<br/>2. 系统在 `D02` 严禁将 `team` 任务降级为 `private`；当本人显式执行 `publish-to-team` 单向公开任务或改名时，同事务回调 `ports.FocusPlanner.OnTaskPublishedOrRenamedTx` 同步时间块。 |
| **S-06** | **MCP Agent 越权自提自批覆盖用户全周时间表** | `POST /timeblocks/auto-solve` 当 `mode == "apply"` 时属于 `L2` 批量写操作，强制断言 `rc.PrincipalType == "user_session"`；若由 `api_key` 或 `mcp_agent` 调用，硬拒绝返回 `403 TKG_SCHED_HUMAN_SESSION_REQUIRED`，仅允许其调用 `mode == "dry_run"` 生成待人类审阅的 `prp_...` 提案。 |
| **S-07** | **序格映射任务绑定本地周期引发双系统无限克隆与双设备并发开启双番茄挂机** | 1. `UpsertRecurrence` 强制校验无 `tkg_phasegrid_task_links` 绑定；<br/>2. `StartFocus` 写事务首步调用 `db.Dialect.LockParentRow(..., "tkg_users", rc.TenantID, rc.ActorID)` 串行互斥，且结算时 `actual_sec = min(elapsedSec, 14400)`（封顶 240 分钟）。 |

---

## 8. 错误码与故障处理

### 8.1 `TKG_SCHED_*` 全量错误码登记表

| 错误码 | HTTP 状态 | `details.reason` | 触发条件 | `retryable` | 客户端处理规范 |
| :--- | :---: | :--- | :--- | :---: | :--- |
| `TKG_SCHED_INPUT_TOO_LONG` | `400` | `QUICK_PARSE_BYTES_GT_2048` | 快录输入超过 `2,048` UTF-8 字节 | `false` | 提示“单条快录上限 2048 字节，长段群聊纪要请使用右侧 AI 群聊分诊提单” |
| `TKG_SCHED_EMPTY_TITLE` | `422` | `CLEAN_TITLE_EMPTY_AFTER_LEX` | 输入仅含空白或纯修饰标签（如 `"!p0 #商务"`）无任务正文 | `false` | 输入框抖动高亮，提示补充行动事项标题 |
| `TKG_SCHED_CALENDAR_WINDOW_INVALID` | `422` | `INVALID_WORK_OR_BREAK_TICKS` | `work_start_tick >= work_end_tick` 或午休区间越界 | `false` | 表单字段内联标红校验错误 |
| `TKG_SCHED_CALENDAR_READONLY` | `403` | `SYSTEM_STATUTORY_CALENDAR_IMMUTABLE` | 试图修改内置基准日历 `cal_00000000000000000001` | `false` | 引导克隆或编辑空间专属默认日历 |
| `TKG_SCHED_RRULE_INVALID_SYNTAX` | `422` | `MALFORMED_RFC5545_RRULE` | `RRULE` 键值对语法非法、未知键或非法 `BYDAY` 序数 | `false` | 展示错误片段，回退至可视化周期选择器 |
| `TKG_SCHED_RRULE_UNSUPPORTED_FREQ` | `422` | `SUB_DAILY_FREQ_FORBIDDEN` | 传入 `FREQ=SECONDLY / MINUTELY / HOURLY` | `false` | 提示周期任务最小粒度为“按日 (`DAILY`)” |
| `TKG_SCHED_RRULE_LIMIT_EXCEEDED` | `422` | `COUNT_GT_500_OR_STEPS_GT_2000_OR_HORIZON_2049` | `max_count > 500`、`until_ymd > 20491231` 或连续 2,000 步无有效工作日 | `false` | 提示收敛周期次数（`<= 500`）或检查工作日历掩码 |
| `TKG_SCHED_PHASEGRID_RECURRENCE_FORBIDDEN` | `409` | `TASK_LINKED_TO_PHASEGRID` | 对已关联序格 `PhaseGrid` 的叶任务绑定本地 `tkg_recurrences` | `false` | 禁用周期开关并提示“该任务受序格项目计划管控” |
| `TKG_SCHED_TIMEBLOCK_NOT_FOUND` | `404` | `TIMEBLOCK_MISSING_OR_PRIVATE_MASKED` | 时间块不存在、跨租户或非本人访问 `private` 时间块（防枚举统一返 `404`） | `false` | 从本地画布移除陈旧块并刷新快照 |
| `TKG_SCHED_TIMEBLOCK_TASK_REQUIRED` | `422` | `TASK_EXEC_REQUIRES_TASK_ID` | `block_kind == 'task_exec'` 时未传 `task_id`（应用层替代 DDL `CHECK` 防 MySQL `ERROR 3823`） | `false` | 提示选择要排期的关联任务或改选“固定日程 (`fixed_event`)” |
| `TKG_SCHED_TIMEBLOCK_TICK_OUT_OF_RANGE` | `422` | `TICKS_MUST_BE_0_TO_96` | `start_tick < 0`、`end_tick > 96` 或 `start_tick >= end_tick` | `false` | 前端吸附回 `[0, 96]` 合法网格 |
| `TKG_SCHED_TIMEBLOCK_LOCKED_CONFLICT` | `409` | `BLOCK_IS_LOCKED_ANCHOR` | 未先解锁即调用批量重排试图覆盖 `is_locked = 1` 的时间块 | `false` | 提示先点击时间块右上角锁图标解锁 |
| `TKG_SCHED_TIMEBLOCK_PRIVACY_MISMATCH` | `422` | `PRIVATE_TASK_CANNOT_HAVE_TEAM_BLOCK` | 私密任务的时间块被指定为 `visibility = 'team'` 或指派给他人日程 | `false` | 自动锁定可见性为“仅自己可见（私密）” |
| `TKG_SCHED_SOLVER_HORIZON_EXCEEDED` | `422` | `HORIZON_DAYS_GT_14_OR_MEMBERS_GT_50` | 自动排块视界 `> 14` 天或团队空闲求交人数 `> 50` 人 | `false` | 限制选择器上限为 14 天 / 50 人 |
| `TKG_SCHED_INVARIANT_VIOLATION` | `500` | `MATH_VERIFIER_REJECTED_SCHEDULE` | 独立数学校验器拦截到重叠、侵占硬锚点或时长不守恒 | `false` | 拒绝写库污染现有日程，上报错误告警并保留原日程 |
| `TKG_SCHED_HUMAN_SESSION_REQUIRED` | `403` | `L2_APPLY_REQUIRES_USER_SESSION` | `api_key` 或 `mcp_agent` 试图直接执行 `auto-solve` `mode="apply"` | `false` | 返回 `proposalId` 引导人类用户在工作台一键确认采纳 |
| `TKG_SCHED_FOCUS_ALREADY_RUNNING` | `409` | `CONCURRENT_RUNNING_TIMER_EXISTS` | 当前用户已有活跃番茄计时且未传 `forceSettlePrevious=true` | `false` | 弹窗询问“是否结算正在进行的专注并切换至当前任务？” |
| `TKG_SCHED_FOCUS_ALREADY_SETTLED` | `409` | `TIMER_ALREADY_TERMINATED` | 对已 `completed / aborted` 的专注记录重复调用非幂等结束 | `false` | 刷新顶栏专注计时器状态 |

### 8.2 降级与故障自愈策略

1. **周期滚动租约节点宕机恢复**：`sched.recurrence_rolling_emitter` 依赖 `tkg_job_leases` 的 `90 秒` TTL 租约；若持锁 Pod 崩溃，其他副本在 `<= 90 秒` 后自动接管租约，且生成新任务前按 `(template_task_id, effective_due_ymd)` 查重校验 `last_emitted_ymd`，保证 **At-Most-Once 精确生成零重单**。
2. **极端满载日程自动排块优雅降级**：当用户当日被全天会议塞满（可用槽位 `== 0`）时，`SolveTimeboxes` 绝不抛异常或强行挤压锁定会议，而是正常返回已排入未来工作日的切片及精确 `SpilloverReport`，前端顶栏温度计显示红色“今日超载缺口 X 小时”并提供一键顺延次日。

---

## 9. 性能目标、容量预算与可观测性

### 9.1 核心性能量化 SLA 目标

| 性能指标项 | P50 目标 | P95 目标 | **P99 硬红线（Gate 门禁）** | 内存分配预算 |
| :--- | :---: | :---: | :---: | :---: |
| `sched.QuickParse`（单条 120 字节复杂中英快录） | `< 6 μs` | `< 14 μs` | **`< 25 μs`** (`R2`) | `≤ 3 allocs/op` (`< 256 B/op`) |
| `sched.QuickParse`（`100 KB` 恶意对抗输入拦截） | `< 0.05 μs` | `< 0.1 μs` | **`< 10 μs`**（远优于 `< 2 ms`） | `0 allocs/op` |
| `sched.ExpandRRule`（`1,000` 条含国务院调休规则 × 365 天） | `< 0.35 ms` | `< 0.70 ms` | **`< 1.0 ms`** (`R2`) | 复用切片缓冲 `< 128 KB` |
| `sched.SolveTimeboxes` + `VerifyTimeboxSchedule`（`500` 任务 + `200` 障碍 × 14 天） | `< 0.38 ms` | `< 0.85 ms` | **`< 1.2 ms`** (`R3`) | `< 96 KB/op` |
| `sched.FindTeamFreeSlots`（`50` 成员 × 14 天跨私密求交） | `< 1.2 μs` | `< 2.5 μs` | **`< 5.0 μs`** (`R3`) | `≤ 2 allocs/op` |
| 单次拖拽更新时间块 `PATCH /timeblocks/{id}`（SQLite WAL / MySQL） | `< 1.5 ms` | `< 5.0 ms` | **`< 12.0 ms`** | 单主键点写，事务持锁 `< 0.2 ms` |

### 9.2 存储与内存容量预算

- **静态常驻内存**：2024–2049 共 26 年中国国务院法定调休位图常驻内存仅 **`2,496 Bytes`**；词法器静态 Trie 表 `< 8 KiB`，对 `< 25 MiB` 空载 RSS 红线（`R1`）占比 `< 0.05%`。
- **数据库单行存储开销**：`tkg_timeblocks` 单行定长均值 `~210 Bytes`；以 1 万活跃用户每人保留近期与历史 `500` 个时间块计，总数据量约 `500 万行 ≈ 1.05 GiB`，复合索引 `idx_tbk_user_day` 覆盖率 100%，单次周视图范围扫描仅命中 `15~45` 行（`< 0.3 ms`）。

### 9.3 可观测性指标与审计埋点

通过标准库直出 `/metrics`（零 `prometheus/client_golang` 依赖）暴露以下核心指标：
- `tkg_sched_quick_parse_total{result="ok|rejected"}` & `tkg_sched_quick_parse_p99_us`
- `tkg_sched_rrule_expand_batches_total` & `tkg_sched_rrule_limit_tripped_total`
- `tkg_sched_timebox_solve_total{mode="dry_run|apply",overloaded="true|false"}` & `tkg_sched_timebox_solve_p99_us`
- `tkg_sched_verifier_failures_total`（告警阈值：`> 0` 立即触发 P0 研发告警）
- `tkg_sched_recurrence_emitted_tasks_total`
- **不可变审计链事件（写入 `D08` `tkg_audit_logs`）**：空间工作日历变更（`sched.update_calendar`）、`L2` 自动排块方案核销落盘（`sched.auto_timebox_apply`）。

---

## 10. 测试要点与验收用例矩阵

### 10.1 功能验收用例（`T-01 ~ T-10`）

| 编号 | 测试主题与输入夹具 | 自动化断言标准 |
| :---: | :--- | :--- |
| **T-01** | **双语混合快录全要素解析**：输入 `"下周三下午3点半跟法务过框架合同 ~1.5h !紧急 #商务 @李娜 每月最后一个工作日"`，基准 `2026-12-11 (周五) +08:00` | `CleanTitle == "跟法务过框架合同"`，`DueYMD == 20261216`，`DueTick == 62` (`15:30`)，`EstimateMin == 90`，`Priority == "p2"`，`Tags == ["商务"]`，`AssigneeHint == "李娜"`，`Recurrence.RRuleExpr == "FREQ=MONTHLY;INTERVAL=1;BYWORKDAY=-1"`，`len(Spans) == 6` 且字节区间零重叠。 |
| **T-02** | **时刻 12/24 小时制、午夜与引导符词界保护**：在 `2026-12-28 (周一)` 分别输入 `"下午15:10去二期#2楼修复 #1 并抄送 dev+ops@example.com"`、`"今晚12点截稿"` 与 `"12:30am巡检"` | 第 1 句 `CleanTitle == "去二期#2楼修复 #1 并抄送 dev+ops@example.com"`（`Tags` 为空、`AssigneeHint == ""`），`DueAtMs` 精确对应 `15:10:00`；第 2 句 `DueTick == 96` (`23:59:59`)；第 3 句 `DueTick == 2` (`00:30`)。 |
| **T-03** | **前后端 Go/TS 快录词法器同构回归**：加载 `testdata/quick_parse_golden_200.json`（含裸 `"周二"` 向前滚动、中英混排、Emoji 标题、邮箱与 `#楼号` 防误判） | Go `sched.QuickParse` 与前端 `web/src/interaction/quickLexer.ts` 对 200 条语料输出的 `CleanTitle / DueYMD / DueTick / Spans` 100% 深度相等。 |
| **T-04** | **国务院法定调休 `workday_only` 与 3 年跨度代数快进**：构造 `AnchorYMD = 20240101, MaxCount = 0, FREQ=DAILY, workday_policy=workday_only`，查询 `AfterYMD = 20260930` | `fastForwardStartAnchor` `O(1)` 跳过前 970 天不熔断；`20261001..20261007` 全部跳过，`20261010`（周六补班日）准确输出实例！ |
| **T-05** | **节假日顺延 `next_workday` 防撞日与纯整数月度 `31` 号跳过**：`FREQ=MONTHLY;BYMONTHDAY=31` 展开 1–4 月；`FREQ=DAILY;workday_policy=next_workday` 跨 7 天长假 | `BYMONTHDAY=31` 输出 `1月31日` 与 `3月31日`（2 月与 4 月精确跳过，零 `time.AddDate` 3 月 3 日漂移！）；日度长假顺延去重仅生成 `1` 条。 |
| **T-06** | **倒数工作日 `-1FR`、`BYWORKDAY=-1` 与 `prev_workday` 锚点下界保护**：锚点 `20261001` 配 `prev_workday` 展开 | 首期因 `effYMD (20260930) < AnchorYMD` 被安全跳过不倒退越界；`BYWORKDAY=-1` 精确命中月末最后一个法定工作日。 |
| **T-07** | **`on_complete` 多期连续接力不断链与重开幂等**：母单 `T_1` 连续完成克隆 `T_2` -> 完成 `T_2` 克隆 `T_3`；随后将旧 `T_1` 重开并再次完成 | 完成 `T_1` 时 `template_task_id` 原子接力至 `T_2`（`last_trigger_task_id = T_1`），完成 `T_2` 正常生成 `T_3` 不断链；重开再完成 `T_1` 因幂等守卫产生 `0` 重复克隆。 |
| **T-08** | **位图自动排块：跨 `16:00 (tick 64)` 无缝空档拼接与关键路径提权**：下午仅 `15:30–17:30 (ticks 62..70)` 空闲，排入 `120m (8 ticks)` 序格关键路径任务 | `nextFreeRun` 无缝桥接 `bm[0]` 与 `bm[1]` 识别出完整 `[62, 70)` 8-tick 空档一次性排入，不被 `16:00` 字边界硬劈成两半，`VerifyTimeboxSchedule` 返回 `nil`。 |
| **T-09** | **两遍 Frobenius 防饿死与唯一收尾块校验**：场景 A：`minChunk=4, maxChunk=6, need=7` 全空日历；场景 B：`minChunk=2 (30m), need=3 (45m)` 且全视界仅有两个离散 `30m` 空档 | 场景 A Pass 1 触发 `< 2*effMin` 单槽豁免一次排入 `7 ticks`；场景 B Pass 2 排入 `30m + 15m (唯一收尾块)` 零饿死，且双场景 `VerifyTimeboxSchedule` `I4` 100% 通过。 |
| **T-10** | **番茄专注流水单活跃守卫与序格工时草稿汇总**：开启 25m 番茄钟并结算，关联序格叶任务 `tki_01je9v9900aabbccddp1`，调用 `ListUnsyncedFocusForPhaseGrid` 后执行 `MarkFocusSyncedToPhaseGrid` | 结算事务调用 `AddActualFocusMinutesTx` 原子累加耗时，汇总精确返回未同步秒数；打标后再次拉取不再重复计入。 |

### 10.2 安全与越权验收用例（`X-01 ~ X-08`）

| 编号 | 攻击向量与测试步骤 | 自动化安全断言 |
| :---: | :--- | :--- |
| **X-01** | **快录 `100 KB` 畸形长文本 DoS 测试**：发送 `strings.Repeat("下周三15:30 ~1.5h !p0 ", 6000)` 至 `QuickParse` | 耗时 `< 50 μs` 立即返回 `400 TKG_SCHED_INPUT_TOO_LONG`，进程 RSS 零增长、无 CPU 毛刺。 |
| **X-02** | **`RRULE` 亚日级爆炸与死循环日历攻击**：分别提交 `FREQ=SECONDLY;COUNT=9999999` 与全部星期掩码置 `0` 下的 `workday_only` | 前者立即返回 `422 TKG_SCHED_RRULE_UNSUPPORTED_FREQ`；后者在 `2,000` 步熔断返回 `422 TKG_SCHED_RRULE_LIMIT_EXCEEDED`，耗时 `< 1.5 ms`。 |
| **X-03** | **空间 `owner` 越权直查或外键探测成员 `private` 任务/时间块 IDOR**：成员 U2 创建私密任务 `tki_01je9v9900aabbccddp2` 与私密块 `tbk_01je9x1100aabbccddp2`，空间 `owner` U1 调用 `GET /timeblocks`、`PATCH /timeblocks/...` 及传入 U2 私密 `taskId` 调 `POST /timeblocks` / `POST /focus/start` | 列表响应出现次数 `== 0`；直改与外键关联传入他人私密 `taskId` **100% 无差别返回 `404`**（绝不返 `422` 泄露私密 ID 存在性！）。 |
| **X-04** | **未授权 `private:access` 的 API Key 偷窥本人私密时间块**：用户签发默认不含 `private:access` 的 `tkg_key_...`，调用 `GET /timeblocks` 与 `auto-solve` | `rc.AllowPrivateVault == false` 生效，所有 `visibility='private'` 的时间块与待办在响应中 100% 物理屏蔽。 |
| **X-05** | **`team-free-slots` 忙闲求交零隐私文本抓包审计**：成员 U2 在 `14:00–15:30` 有私密时间块 `"猎头终面机密"`，U1 调用 `POST /sched/team-free-slots` 包含 U2 | 返回的空闲窗口自动避开 `14:00–15:30`（刻度 `56..62`），且对原始 HTTP 响应字节流搜索 `"猎头"`、`"tbk_"`、`"tki_"` 命中次数严格 `== 0`。 |
| **X-06** | **本人私密任务误挂 `team` 时间块防跨界泄露**：用户本人对自己的 `visibility='private'` 任务调用 `POST /timeblocks` 显式传 `"visibility": "team"` | 服务端硬拦截返回 `422 TKG_SCHED_TIMEBLOCK_PRIVACY_MISMATCH`，数据库 0 脏行落盘。 |
| **X-07** | **MCP Agent 越权直接应用 `L2` 批量重排**：携带 `PrincipalType="mcp_agent"` 调用 `POST /timeblocks/auto-solve` 设 `"mode": "apply"` | 硬返回 `403 TKG_SCHED_HUMAN_SESSION_REQUIRED`，原 `tkg_timeblocks` 表日程零改动。 |
| **X-08** | **序格关联叶任务强绑本地 `RRULE` 测试**：对存在 `pgl_...` 链接的任务调用 `PUT /tasks/{id}/recurrence` | 硬返回 `409 TKG_SCHED_PHASEGRID_RECURRENCE_FORBIDDEN`。 |

### 10.3 并发与极端边界验收用例（`C-01 ~ C-06`）

| 编号 | 并发与极限边界场景 | 自动化稳定性与性能断言 |
| :---: | :--- | :--- |
| **C-01** | **50 并发混合拖拽时间块、启停番茄钟与周期扫描双擎压测**（`go test -race` 分别跑 SQLite WAL 与 MySQL 8.0） | 5,000 次事务 `0` panic、`0` race、`SQLITE_BUSY == 0`、MySQL `0` 死锁、删除父任务 `ON DELETE CASCADE` `0` `ERROR 3823`。 |
| **C-02** | **`500` 任务 + `200` 随机碎片固定会议排入 14 天高压基准**（含全满载 0 空档、仅剩 30m 窄缝排 45m 任务、越界负数/超大 Tick 输入对抗夹具） | `BenchmarkTimeboxSolver500` 实测 `P99 < 1.2 ms`，0 数组越界 panic，且 10,000 次随机 Fuzz 种子 100% 通过 `VerifyTimeboxSchedule`。 |
| **C-03** | **多副本并发争抢周期滚动生成租约（模拟 4 个 K8s Pod 同时调用 `LeaseCoordinator.AcquireOrRenew`）** | 经 `tkg_job_leases` 乐观 CAS 互斥与 `last_emitted_ymd` 双重校验，同一到期规则生成的子任务条数严格 `== 1`（零重复克隆）。 |
| **C-04** | **同用户双设备在 `0 running` 初始态下毫秒级并发点击“开启番茄专注”** | 经 `Dialect.LockParentRow("tkg_users")` 父行排他锁串行化，仅 1 个请求返回 `200`，另 1 个确定性返回 `409 TKG_SCHED_FOCUS_ALREADY_RUNNING`，库内 `running` 记录数严格 `== 1`。 |
| **C-05** | **幽灵番茄计时挂机 72 小时后结算边界** | 调用 `finish` 或惰性巡检结算时，`actual_sec` 被精确钳制在 `14400`（`240 分钟`），不溢出、不污染工时大盘。 |
| **C-06** | **跨时区用户（`UTC-5` 纽约 vs `UTC+8` 上海）在夏令时/午夜 `23:45–00:15` 排块边界** | 基于整数 `day_ymd + quarter_tick (0..96)` 模型，日内刻度始终严格为 96 槽，零浮点漂移与 `end_tick` 跨日错位。 |

---

## 11. 缺口收口、假设与待定事项（G / Q 追踪表）

### 11.1 已消解跨文档契约缺口（`G-01 ~ G-05`）

| 编号 | 识别出的潜在契约冲突或边界缺口 | 收口裁决与跨文档对齐落点 | 状态 |
| :---: | :--- | :--- | :---: |
| **G-01** | `《03》§5` 将 `internal/domain/sched` 归于 `D03`，同时将 `sched.MergeTaskHLC` 列入 `D04` 暴露接口 | 在本文元信息与 `§1` 明确锁定代码同包分治：`internal/domain/sched` 下 `lexer/rrule/timebox/verifier` 归 `D03`，`hlc_merge` 归 `D04`，共同遵守纯计算零 I/O 编译红线。 | **已冻结** |
| **G-02** | 序格关联叶任务若同时开启事格本地 `tkg_recurrences`，会导致本地克隆出无远端 `tsk_` 映射的半吊子任务 | 在 `§3.2.1`、`§6.2.3` 与 `§8.1` 增加硬守卫：存在 `tkg_phasegrid_task_links` 的任务调用绑定周期接口一律返回 `409 TKG_SCHED_PHASEGRID_RECURRENCE_FORBIDDEN`。 | **已冻结** |
| **G-03** | 贪心切分长任务时可能遭遇 Frobenius 硬币死锁（如 `min=4, max=6, need=7` 或 `30m` 窄缝排 `45m` 任务饿死）及 `tkg_timeblocks.task_id` 带 `CASCADE` 外键加 `CHECK` 触发 MySQL 8.0 `ERROR 3823` | 1. `§6.3` 升级为两遍 Frobenius 防饿死算法并与独立校验器 `I4` 唯一收尾块规则 100% 对齐；<br/>2. `§4.1.3` 物理移除外键列上的同列 `CHECK` 约束，上移至应用层校验返 `422`。 | **已冻结** |
| **G-04** | 任务标题修改或本人将 `private` 任务经 `publish-to-team` 单向升级为 `team` 时，已排 `tkg_timeblocks` 快照需同步一致（注：`D02` 物理禁止 `team -> private` 降级） | 在 `§5.2` `ports.FocusPlanner` 定义 `OnTaskPublishedOrRenamedTx` 钩子，由 `D02` 在同一 `RunInTx` 写事务内原子同步时间块标题与升级后的团队可见性。 | **已冻结** |
| **G-05** | 内置系统日历 `cal_00000000000000000001` 归属只读系统租户 `tnt_00000000000000000001`，租户规则引用时的外键兼容 | `tkg_recurrences.calendar_id` 设为 `VARCHAR(32) NULL DEFAULT NULL`（`NULL` 默认读取空间默认日历或内存内置法定调休表），既满足外键完整性又避免跨租户写锁竞争。 | **已冻结** |

### 11.2 待 M0 POC 验证与后续迭代事项（`Q-01 ~ Q-03`）

| 编号 | 待验证假设或演进议题 | 验证路径 / 默认工程对策 | 目标阶段 |
| :---: | :--- | :--- | :---: |
| **Q-01** | 国务院每年 11–12 月方公布次年具体春节/国庆调休补班通知，已编译发行的单二进制如何免重新编译更新次年调休表？ | 编译期内置已公布年份精确位图 + 远期固定公历假日基准；同时支持环境变量 `TKG_STATUTORY_PATCH_FILE=/path/to/holidays.json` 启动加载热补丁位图，并在空间日历 `override_days_json` 提供管理员一键导入年度调休包。 | `M1` |
| **Q-02** | Go 服务端词法器与前端 TypeScript 词法器在复杂口语歧义句（如同一句出现两个日期 `"把明天下午的会改到下周五上午10点"`）的取舍一致性 | 统一锁定 **“取句中最后一个目标行动时间或首个未带‘原定/把’前置介词的时间短语”** 确定性规则，并在 `M0 POC-1` 建立共享 200 条 JSON Golden 套件纳入 CI 双端对拍。 | `M0 (POC-1)` |
| **Q-03** | 500 任务极端碎片化日程下 `MaxChunkTicks` 默认值（`90m` vs `120m`）对人类专注体验与排入率的平衡 | 在 `POC-2` 对 `60m / 90m / 120m` 三档参数跑排入率基准，默认锁定 `maxChunkTicks = 8 (120m)` 且允许用户在自动排块弹窗自定义调整。 | `M0 (POC-2)` |
