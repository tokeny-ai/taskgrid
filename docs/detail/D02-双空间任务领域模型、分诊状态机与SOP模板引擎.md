# D02 · 事格 TaskGrid — 双空间任务领域模型、分诊状态机与 SOP 模板引擎详细设计

| 文档属性 | 内容 |
| :--- | :--- |
| **文档编号** | `TKG-DETAIL-D02` |
| **版本号** | `v1.1.0` |
| **状态** | Phase 2 R-P2 红队收口冻结基线（可直接按图编码与编写单测） |
| **所属模块短名** | `TASK` |
| **代码包路径** | `internal/service/task`（依赖 `internal/platform/*` 与 `internal/domain/sched` 纯计算词法/HLC 核） |
| **唯一归属物理表** | `tkg_lists`（`lst_`）, `tkg_templates`（`tpl_`）, `tkg_tasks`（`tki_`）, `tkg_checklists`（`chk_`）（共 **4 张**） |
| **错误码命名空间** | `TKG_TASK_*` |
| **暴露内部接口** | `ports.TaskStore`, `ports.TemplateCatalog`（并实现 `D01` `ports.WorkspaceBootstrapHook`） |
| **上游依据** | [01-市场调研](../01-个人与团队任务管理市场调研报告.md) `§1.1–§1.3` · [02-系统设计](../02-系统设计.md) `§1 (R1/R4/R5/R7/R8), §2 (NG-1/NG-2), §3.2, §4, §6 (D1/D3/D10)` · [03-技术方案](../03-技术方案.md) `§2–§5` · [04-开发计划](../04-开发计划.md) `§2.2, §2.4, §3` · [05-SaaS方案](../05-SaaS商业模式与多租户架构方案.md) `§5` |
| **关联同级文档** | [D01](./D01-核心底座、双库事务与Tokeny身份权限设计.md)（`RequestContext` 与双擎事务） · `D03`（快录词法、调休周期与 `15m` 时间块求解） · `D04`（字段级 HLC 合并、实时房间广播、紧凑快照与撤销栈） · `D05`（序格双向桥与只读宏观投影） · `D06`（AI 群聊榨汁建单与微步拆解） · `D08`（活跃任务配额、离职仅团队任务交接与审计） |

### 版本修订记录

| 版本 | 日期 | 作者 | 修订摘要 |
| :--- | :--- | :--- | :--- |
| `v1.0.0` | 2026-12-11 | 架构组（主笔 1） | 初版冻结：锁定 `tki_ / lst_ / chk_ / tpl_` 四表双擎零方言 DDL、个人私密保险箱与团队分诊流 SQL 行级硬隔离、任务 6 态转换约束矩阵、Base62 Fractional Indexing 零重排与局部重平衡算法、扁平检查项 `drive_progress` 整数比例联动、16 套零黑话本土岗位 SOP 模板目录及 `todayYMD` 动态相对锚定演示种子生成器。 |
| `v1.1.0` | 2026-12-11 | 架构组（主笔 1） | R-P2 五路红队评审外科手术收口：`hlc_map_json` 统一为 11 个二字母短键并改调 `hlc.AdvanceAfter(existingRowMaxHLC)`；私密操作零 `tkg_workspaces.rev` 跳号防侧信道；移除序格 `cancelled` 终态误判并补齐 Unicode Bidi 双向控制符清洗；锁死清单不可改 `kind/visibility`、保存模板限 `user_session` 及移动锚点 4 参可见性防探测；Base62 补齐尾插线性步进 `stepKeyLinear` 与事务内内存定位重排（杜绝空串/超长串先落库）；补全 `ports.TaskStore` 全套方法签名与 `ReassignTeamAssetsTx`、对齐 `D05` `MarkOutboundDirtyInTx/NotifyOutboundFlush` 与 `D08` `429 TKG_GOV_QUOTA_*`；SQLite 补齐全部外键单列左前缀索引；演示种子联动播种 4 个今日 `15m` 时间块并清理示例非法 ULID 字符。 |

### 本文归属的跨文档契约声明（全体 `D03–D08` 强制遵循）

1. **任务主键前缀唯一铁律**：事格本地行动任务主键一律使用 **`tki_<20位Crockford-Base32>`**（物理区别于兄弟系统 `序格 PhaseGrid` 的远端任务主键 `tsk_...`），任何内部日志、API DTO、WebSocket 帧与双向桥映射表严禁混用。
2. **两层扁平执行层级硬边界（恪守 `NG-1`）**：领域模型严格锁定为 `List (lst_) -> Task (tki_) -> Flat ChecklistItem (chk_)`；`tkg_tasks` 与 `tkg_checklists` 物理上**不设** `parent_task_id` 或 `parent_item_id` 自引用列，从 Schema 层根绝无限嵌套 WBS 树蔓延。
3. **私密保险箱零特权穿透与零 `rev` 跳号铁律**：凡查询、统计、导出、广播、移动锚点定位或离职移交 `tkg_lists` / `tkg_tasks` / `tkg_checklists`，必须走 `D02` 封装的 4 参数行级可见性谓词 `(visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))`（工作空间 `owner/admin` 无任何豁免权）；**`visibility == 'private'` 的一切写操作严禁递增 `tkg_workspaces.rev`**（仅递增行级 `row_rev`），彻底消除私密活跃度跳号侧信道并与 `D04` `latestTeamRev` 严格一致。
4. **字段级 HLC 11 短键字典与序格字段写保护边界**：`tkg_tasks.hlc_map_json` 全局锁定为 `ti, st, pr, ls, as, es, pd, du, pg, br, nt` 11 个二字母短键；当 `tkg_tasks.has_phasegrid_link = 1` 且 `remote_readonly_state != 'none'` 时，`D02` 拒绝状态与进度修改（`409 TKG_TASK_REMOTE_READONLY`），但允许本地自由增删勾选**微步检查项**（不回写污染序格）。

---

## 1. 范围与职责

### 1.1 分阶段交付能力矩阵

| 里程碑 | 核心能力子域 | 交付颗粒度与退出标准 |
| :---: | :--- | :--- |
| **M1（领域核心与模板库）** | 双空间行动清单（`tkg_lists`） | 空间初始化自动播种个人私密收集箱（`kind='inbox'`）与团队公共分诊池（`kind='triage'`）；支持个人清单（`personal`）与团队共享清单（`team`）增删改、归档与 Base62 拖拽排序。 |
| **M1（领域核心与模板库）** | 行动任务 6 态状态机与分诊流（`tkg_tasks`） | `triage \| todo \| doing \| blocked \| done \| cancelled` 6 态严格校验；支持单行 `quickInput` 直通 `D03` `sched.QuickParse` 极速建单；支持团队 `triage` 认领（Claim）、指派（Assign）、驳回（Reject）及本人私密任务显式公开（`publish-to-team`）。 |
| **M1（领域核心与模板库）** | 扁平微步检查项与进度联动（`tkg_checklists`） | 单任务上限 `50` 条扁平微步骤；支持勾选按整数比例 `floor(done * 100 / total)` 自动刷新父任务 `progress_pct`，完成父任务自动写 `completed_at_ms` 与 `progress_pct = 100`。 |
| **M1（领域核心与模板库）** | 16 套本土岗位与团队 SOP 模板市场（`tkg_templates`） | 内置只读系统租户 `tnt_00000000000000000001` 下 16 套涵盖财务、法务、研发、运营、人事、销售及个人效能的 SOP 样板；支持相对日期偏移一键实例化与空间自定义模板沉淀。 |
| **M2（协同、序格联动与 AI 承接）** | 字段级 HLC 水位、撤销逆操作与跨模块接口 | 每次字段变更调用 `hlc.AdvanceAfter(existingRowMaxHLC)` 更新 11 短键 `hlc_map_json`、**仅在 `visibility=='team'` 时递增空间 `rev`**、向 `D04` 推送按 `visibility` 分流的实时帧与 `Ctrl+Z` 逆操作补偿包；向 `D05` 调用 `MarkOutboundDirtyInTx` + `NotifyOutboundFlush`；向 `D06/D08` 提供事务级批量落单与 `ReassignTeamAssetsTx` 离职团队资产移交接口。 |
| **M3（开箱惊艳演示工作台）** | `todayYMD` 动态相对锚定种子引擎 | 首次启动自动按当日时区自然日 `todayYMD` 锚定生成鲜活跨空间演示任务与检查项，并联动 `ports.FocusPlanner.SeedDemoTimeblocksTx` 播种当日 `09:30–16:30` 的 4 个 `15m` 时间块，永久消除“打开今日视图一片空白”问题。 |

### 1.2 明确的非目标与跨模块职责边界

| 排除能力项 | 排除原因与归属文档 |
| :--- | :--- |
| 多级 WBS 父子汇总包络、前后置 `FS/SS/FF/SF` 依赖与甘特基线（`NG-1`） | 归口兄弟产品 **序格 PhaseGrid**；当团队清单膨胀为复杂多阶段项目时，`D02` 仅提供 `POST /lists/{id}/phasegrid-export-pack` 导出标准立项数据包引导跳转序格。 |
| 研发 Sprint 冻结迭代、Story Points 燃尽图与 5×5 风险矩阵（`NG-2`） | 归口 **序格 PhaseGrid D09**；`D02` 聚焦全行业通用的公共收件箱分诊（Triage）与四视图敏捷交办。 |
| 双语快录 DFA 词法器算法实现、`RRULE` 周期展开与 `15m` 时间块表 | 归属 **D03**（`D02` 在 `POST /tasks` 传入 `quickInput` 时同步调用纯函数 `sched.QuickParse` 填充结构化字段）。 |
| 字段级 HLC 离线三路合并算法、WebSocket 广播协程与紧凑列式编码器 | 归属 **D04**（`D02` 通过 `ports.TaskStore` 提供列式扫描游标，通过 `ports.RoomBroadcaster` 发布变更事件）。 |
| `tkg_phasegrid_task_links` 映射表与 7 态跳板远端 HTTP 回写 | 归属 **D05**（`D05` 入站同步通过 `ports.TaskStore.ApplyPhaseGridInboundTx` 更新本地任务并标记 `mutation_origin='remote_phasegrid'`）。 |
| 离职员工资产交接单生命周期与不可变 SHA-256 审计哈希链 | 归属 **D08**（`D08` 在交接事务内调用 `D02` `ports.TaskStore.ReassignTeamAssetsTx`，物理只改 `visibility='team'` 清单/任务/检查项，不查询私密数量）。 |

---

## 2. 需求追踪（Traceability Matrix）

| 需求 / 契约来源 | 核心约束摘要 | 本文落点章节 |
| :--- | :--- | :--- |
| **《01》§1.1 & 《02》R2 / D3** | 消除 25–45 秒建单摩擦，支持单行中英口语快录直建结构化待办。 | `§5.1`, `§6.3`, `§10 (T-02)` |
| **《01》§1.3 & 《02》R7** | 物理隔离个人私密保险箱（`visibility='private'`）与团队共享流（`visibility='team'`），管理员与离职交接均不可触碰他人私密任务。 | `§3.1`, `§4.1`, `§6.1`, `§7.1`, `§10 (X-01..X-03)` |
| **《02》R1 / R8** | 内嵌 16 套本土岗位与团队 SOP 行动模板；全站模板与演示种子 **0 自夸底层技术黑话**。 | `§4.3`, `§6.4`, `§10 (T-08, X-07)` |
| **《02》R4 / 《03》§4.2** | SQLite WAL + MySQL 8.0 `utf8mb4_bin` 双擎零方言漂移：定长 `VARCHAR` 索引列、`LONGTEXT/TEXT` 无默认字面量、可选外键 `NULL DEFAULT NULL`、无 MySQL `ERROR 3823` 外键检查冲突。 | `§4.1`, `§4.2`, `§6.2` |
| **《02》R5 / §3.2** | 序格宏观只读字段保护、微步检查项 100% 留存事格本地不污染序格、`mutation_origin != 'local_user'` 防回环边界。 | `§3.3`, `§5.2`, `§6.3`, `§10 (X-05)` |
| **《02》NG-1 / NG-2** | 严格限制为「任务 -> 扁平微步检查项」两层，不做多级 WBS 与 Sprint 燃尽图；提供升级至序格导流包。 | `§1.2`, `§3.1`, `§5.1`, `§10 (T-10)` |
| **《02》D1 / D10** | 任务主键前缀严格锁定 `tki_`（清单 `lst_`、检查项 `chk_`、模板 `tpl_`）；维护字段级 64-bit HLC 寄存器映射 `hlc_map_json`。 | `§3.1`, `§4.1`, `§6.3` |
| **《03》§4.1 & §5** | 冻结枚举（`list.kind` 4 值、`task.status` 6 值、`priority` 4 值）、系统保留模板 ID `tpl_00000000000000000001..16`、`TASK` 模块唯一归属 4 张表与 `TKG_TASK_*`。 | `§3`, `§4`, `§8.1` |
| **《04》§2.4 & §3** | 演示种子采用 `todayYMD` 动态相对锚定算法，任何日期首次启动打开今日视图均鲜活饱满。 | `§6.4`, `§10 (T-09)` |
| **《05》§5.2** | 单租户默认活跃未归档任务 `<= 10,000` 条、每任务检查项 `<= 50` 条配额硬上限防刷。 | `§6.3`, `§7.2`, `§8.1`, `§10 (X-08, C-05)` |

---

## 3. 领域模型与状态机

### 3.1 双空间任务领域模型（ER 图与核心不变量）

```mermaid
erDiagram
    TKG_WORKSPACES ||--o{ TKG_LISTS : "organizes (inbox/triage/personal/team)"
    TKG_WORKSPACES ||--o{ TKG_TASKS : "contains (tki_)"
    TKG_WORKSPACES ||--o{ TKG_TEMPLATES : "customizes (tpl_)"

    TKG_LISTS ||--o{ TKG_TASKS : "groups (strictly matching visibility)"
    TKG_TEMPLATES ||--o{ TKG_TASKS : "instantiates"
    TKG_TEMPLATES ||--o{ TKG_TEMPLATES : "forks_from"
    TKG_TASKS ||--o{ TKG_CHECKLISTS : "flat_micro_steps (chk_, max 50)"
```

#### 五条核心领域不变量（Domain Invariants）

1. **`INV-D02-1`（清单类型与可见性严格同构）**：
   - `kind IN ('inbox', 'personal')` **充要对应** `visibility = 'private'` 且 `owner_user_id` 必为创建者本人 `usr_...`；每名成员在每个工作空间拥有且仅拥有 `1` 个 `is_system_anchor = 1` 的个人私密收集箱（`inbox`）；
   - `kind IN ('triage', 'team')` **充要对应** `visibility = 'team'`；每个 `team` 类型工作空间拥有 `1` 个 `is_system_anchor = 1` 的公共分诊收件箱（`triage`）。
2. **`INV-D02-2`（任务与所属清单可见性不可分裂）**：
   - 任意时刻 `tkg_tasks.visibility == tkg_lists.visibility` 恒成立；
   - **禁止静默跨可见性拖拽**：普通 `PATCH` 或 `move` 接口只允许在相同 `visibility` 的清单间移动任务；将个人私密任务公开至团队必须由 `owner_user_id == rc.ActorID` 的人类会话显式调用 `/publish-to-team`（同步将该任务下属 `tkg_checklists.visibility` 刷为 `'team'`）；而已处于 `'team'` 的团队任务**物理禁止**转为 `'private'`（防止成员将公共客户线索私吞隐藏）。
3. **`INV-D02-3`（私密任务指派封闭性）**：
   - 当 `task.visibility == 'private'` 时，`assignee_user_id` 只能为 `NULL` 或等于 `task.owner_user_id` 本人，严禁指派给其他空间成员产生“幽灵不可见待办”。
4. **`INV-D02-4`（扁平检查项行级隔离镜像）**：
   - `tkg_checklists` 物理冗余父任务的 `(tenant_id, workspace_id, visibility, owner_user_id)` 且不设父检查项列；单表按主键查询或勾选检查项时直接套用同一套私密保险箱 SQL `WHERE` 谓词，彻底杜绝通过猜测 `chk_...` 绕过父任务鉴权的旁路漏洞。
5. **`INV-D02-5`（完成态与进度数值一致性）**：
   - 凡 `status == 'done'` 的任务，`completed_at_ms` 必为非空正整数且 `progress_pct == 100`；凡 `status IN ('triage', 'todo', 'doing', 'blocked')` 的未完结任务，`completed_at_ms` 与 `completed_by_user_id` 必为 `NULL`。

### 3.2 任务 6 态生命周期与团队分诊状态机

```mermaid
stateDiagram-v2
    [*] --> triage : "投入团队公共分诊箱 (群聊榨汁 / Webhook / 成员提单)"
    [*] --> todo : "个人快录建单 / 团队清单直接派单 / SOP 模板实例化"

    triage --> todo : "分诊派单 (triage: assign 指派负责人+迁入团队清单)"
    triage --> doing : "主动认领并立即开工 (triage: claim)"
    triage --> cancelled : "分诊驳回 / 重复无效单关闭 (triage: reject)"

    todo --> doing : "开始专注执行 / 启动番茄钟"
    todo --> blocked : "标记外部依赖受阻 (必填 blockedReason)"
    todo --> triage : "退回团队分诊池重新调配 (仅限 visibility=team 且无序格绑定)"
    todo --> done : "一键勾选完成 (写 completed_at_ms + progress_pct=100)"
    todo --> cancelled : "取消任务"

    doing --> todo : "暂停放回待办池"
    doing --> blocked : "执行中途受阻 (记录 blockedReason)"
    doing --> done : "勾选完成 (写 completed_at_ms + progress_pct=100)"
    doing --> cancelled : "终止取消"

    blocked --> doing : "阻塞解除恢复执行 (自动清空 blockedReason)"
    blocked --> todo : "阻塞解除排回待办"
    blocked --> done : "直接完成闭环 (清空 blockedReason + progress_pct=100)"
    blocked --> cancelled : "确认无法推进取消"

    done --> todo : "重新打开 (清空 completed_at_ms, 按检查项重算 progress_pct)"
    done --> doing : "重新打开并继续执行"

    cancelled --> todo : "恢复已取消任务至待办"
```

> **正交归档维度说明**：`archived_at_ms`（`NULL` = 活跃，非空 = 已归档）与 `status` 6 态正交保存，使已归档任务仍完整保留其归档前是 `done`（正常完工归档）还是 `cancelled`（作废归档）的真实历史统计口径。已归档任务禁止直接修改状态或字段，须先解档（校验活跃任务配额 `< max_active_tasks`）。

### 3.3 任务 6 态转换约束矩阵

| 当前状态 | 目标状态 / 动作 | 前置守卫条件（Guard） | 原子副作用（同一写事务内） | 违反时 HTTP / 错误码 / `details.reason` |
| :---: | :---: | :--- | :--- | :--- |
| `triage` | `todo` / `doing` (`POST .../triage`) | `task.visibility == 'team'`；目标 `listId` 为 `kind='team'` 清单；`assigneeUserId` 为空间活跃成员；`rc.HasScope("task:write")` | 更新 `list_id`、`assignee_user_id`、`priority`、`status`；递增空间 `rev`；广播 `tkg.task.triaged` | 非 `triage` 态调用返 `409` / `TKG_TASK_NOT_IN_TRIAGE` / `TASK_ALREADY_TRIAGED`<br/>目标清单为私密返 `409` / `TKG_TASK_VISIBILITY_MISMATCH` / `TARGET_LIST_VISIBILITY_CONFLICT` |
| `triage` | `cancelled` (`triage: reject`) | `rc.HasScope("task:write")` | `status='cancelled'`, `completed_at_ms=NULL`；记录驳回备注 | 无写权限返 `403` / `TKG_AUTH_INSUFFICIENT_SCOPE` |
| `todo / doing` | `blocked` | `rc.HasScope("task:write")`；`remote_readonly_state == 'none'`；`sanitizeTextNoBidi(blockedReason)` 剥离 Unicode Bidi 与控制字符后非空（缺省填 `"等待外部协同"`） | `status='blocked'`，保存清洗后 `blocked_reason`；若关联序格且属本地变更，调用 `D05` `MarkOutboundDirtyInTx` | 序格远端只读返 `409` / `TKG_TASK_REMOTE_READONLY` / `PHASEGRID_SUMMARY_OR_ARCHIVED` |
| `todo / doing / blocked / triage` | `done` | `rc.HasScope("task:write")`；`remote_readonly_state == 'none'`；若从 `triage` 直接完成且仍在 `triage` 清单，自动以当前 `ActorID` 兜底 `completed_by_user_id` | **`status='done'`, `completed_at_ms=nowMs`, `completed_by_user_id=rc.ActorID`, `progress_pct=100`, `blocked_reason=""`**；若绑定 `on_complete` 周期规则则通知 `D03` 滚动生成下一期；若关联序格则调用 `D05` `MarkOutboundDirtyInTx` | 远端只读返 `409` / `TKG_TASK_REMOTE_READONLY`<br/>任务已归档返 `409` / `TKG_TASK_ARCHIVED_IMMUTABLE` / `UNARCHIVE_REQUIRED` |
| `todo` | `triage` | `task.visibility == 'team' && task.has_phasegrid_link == 0` | 迁回空间锚点 `triage` 清单，清空 `assignee_user_id = NULL`，`progress_pct` 维持检查项比例 | 私密任务或序格映射任务退回分诊池返 `409` / `TKG_TASK_INVALID_TRANSITION` / `PRIVATE_OR_LINKED_CANNOT_TRIAGE` |
| `done / cancelled` | `todo / doing` | `rc.HasScope("task:write")`；`remote_readonly_state == 'none'`；`archived_at_ms IS NULL`（注：序格允许 `cancelled -> todo` 重开，经 `D05` 合法跳板同步回写，不作终态拦截） | 清空 `completed_at_ms = NULL, completed_by_user_id = NULL`；若 `drive_progress_by_checklist == 1 && checklist_total > 0` 重算 `progress_pct = (checklist_done * 100) / checklist_total`，否则置 `0`；关联序格时调 `MarkOutboundDirtyInTx` | 远端只读返 `409` / `TKG_TASK_REMOTE_READONLY`<br/>已归档返 `409` / `TKG_TASK_ARCHIVED_IMMUTABLE` |
| `cancelled` | `blocked / done` | **禁止直接跃迁**（已取消任务必须先显式恢复至 `todo` 再执行） | 拒绝变更 | `409` / `TKG_TASK_INVALID_TRANSITION` / `CANCELLED_MUST_REOPEN_TO_TODO_FIRST` |

---

## 4. 数据与存储设计

### 4.1 归属 4 张物理表双擎零方言 DDL

建表顺序严格按外键拓扑排列为 `tkg_lists -> tkg_templates -> tkg_tasks -> tkg_checklists`，**注意所有含 `ON DELETE SET NULL` 外键的列均不放入 MySQL `CHECK` 表达式中，从根源杜绝 MySQL 8.0 `ERROR 3823`**。

#### 4.1.1 MySQL 8.0 生产标准 DDL（`ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`）

```sql
-- 1. 双空间行动清单表（前缀 lst_）
CREATE TABLE IF NOT EXISTS tkg_lists (
    id                VARCHAR(32)  NOT NULL,
    tenant_id         VARCHAR(32)  NOT NULL,
    workspace_id      VARCHAR(32)  NOT NULL,
    owner_user_id     VARCHAR(32)  NULL DEFAULT NULL,
    kind              VARCHAR(32)  NOT NULL,
    visibility        VARCHAR(32)  NOT NULL,
    name              VARCHAR(128) NOT NULL,
    color_hex         VARCHAR(16)  NOT NULL,
    icon_key          VARCHAR(32)  NOT NULL,
    sort_key          VARCHAR(64)  NOT NULL,
    default_view      VARCHAR(32)  NOT NULL DEFAULT 'list',
    is_system_anchor  TINYINT      NOT NULL DEFAULT 0,
    archived_at_ms    BIGINT       NULL DEFAULT NULL,
    created_at_ms     BIGINT       NOT NULL,
    updated_at_ms     BIGINT       NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tkg_lists_ws_vis_sort (tenant_id, workspace_id, visibility, archived_at_ms, sort_key),
    KEY idx_tkg_lists_owner_kind (tenant_id, workspace_id, owner_user_id, kind),
    KEY idx_tkg_lists_ws_fk (workspace_id),
    KEY idx_tkg_lists_owner_fk (owner_user_id),
    CONSTRAINT fk_tkg_lists_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_lists_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_lists_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_lists_kind CHECK (kind IN ('inbox', 'triage', 'personal', 'team')),
    CONSTRAINT chk_tkg_lists_vis CHECK (visibility IN ('private', 'team')),
    CONSTRAINT chk_tkg_lists_kind_vis CHECK (
        (kind IN ('inbox', 'personal') AND visibility = 'private') OR
        (kind IN ('triage', 'team') AND visibility = 'team')
    ),
    CONSTRAINT chk_tkg_lists_view CHECK (default_view IN ('timebox', 'list', 'matrix', 'kanban')),
    CONSTRAINT chk_tkg_lists_anchor CHECK (is_system_anchor IN (0, 1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 2. SOP 行动模板表（前缀 tpl_；内置 16 套归属系统只读租户 tnt_00000000000000000001）
CREATE TABLE IF NOT EXISTS tkg_templates (
    id                    VARCHAR(32)  NOT NULL,
    tenant_id             VARCHAR(32)  NOT NULL,
    workspace_id          VARCHAR(32)  NULL DEFAULT NULL,
    parent_template_id    VARCHAR(32)  NULL DEFAULT NULL,
    slug                  VARCHAR(64)  NOT NULL,
    category              VARCHAR(32)  NOT NULL,
    target_scope          VARCHAR(32)  NOT NULL,
    title                 VARCHAR(128) NOT NULL,
    subtitle              VARCHAR(255) NOT NULL,
    role_badge            VARCHAR(32)  NOT NULL,
    estimated_total_min   INT          NOT NULL DEFAULT 60,
    task_count            SMALLINT     NOT NULL DEFAULT 1,
    is_builtin            TINYINT      NOT NULL DEFAULT 0,
    usage_count           INT          NOT NULL DEFAULT 0,
    sort_order            SMALLINT     NOT NULL DEFAULT 100,
    template_body_json    LONGTEXT     NOT NULL,
    created_by_user_id    VARCHAR(32)  NULL DEFAULT NULL,
    archived_at_ms        BIGINT       NULL DEFAULT NULL,
    created_at_ms         BIGINT       NOT NULL,
    updated_at_ms         BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_tkg_templates_tenant_slug (tenant_id, slug),
    KEY idx_tkg_templates_builtin_cat (is_builtin, category, sort_order),
    KEY idx_tkg_templates_tenant_ws (tenant_id, workspace_id, archived_at_ms),
    KEY idx_tkg_templates_ws_fk (workspace_id),
    KEY idx_tkg_templates_parent_fk (parent_template_id),
    KEY idx_tkg_templates_creator_fk (created_by_user_id),
    CONSTRAINT fk_tkg_templates_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_templates_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_templates_parent FOREIGN KEY (parent_template_id) REFERENCES tkg_templates (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_templates_creator FOREIGN KEY (created_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_templates_cat CHECK (category IN ('role_daily', 'finance_legal', 'ops_growth', 'tech_delivery', 'team_ritual', 'admin_hr')),
    CONSTRAINT chk_tkg_templates_scope CHECK (target_scope IN ('private', 'team')),
    CONSTRAINT chk_tkg_templates_builtin CHECK (is_builtin IN (0, 1)),
    CONSTRAINT chk_tkg_templates_cnt CHECK (task_count BETWEEN 1 AND 50 AND estimated_total_min >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 3. 事格行动任务主表（前缀严格锁定为 tki_，物理区别于序格远端 tsk_）
CREATE TABLE IF NOT EXISTS tkg_tasks (
    id                           VARCHAR(32)  NOT NULL,
    tenant_id                    VARCHAR(32)  NOT NULL,
    workspace_id                 VARCHAR(32)  NOT NULL,
    list_id                      VARCHAR(32)  NOT NULL,
    visibility                   VARCHAR(32)  NOT NULL,
    owner_user_id                VARCHAR(32)  NOT NULL,
    assignee_user_id             VARCHAR(32)  NULL DEFAULT NULL,
    reporter_user_id             VARCHAR(32)  NULL DEFAULT NULL,
    title                        VARCHAR(255) NOT NULL,
    notes_md                     LONGTEXT     NOT NULL,
    status                       VARCHAR(32)  NOT NULL DEFAULT 'todo',
    priority                     VARCHAR(32)  NOT NULL DEFAULT 'p2',
    progress_pct                 SMALLINT     NOT NULL DEFAULT 0,
    drive_progress_by_checklist  TINYINT      NOT NULL DEFAULT 1,
    checklist_total              SMALLINT     NOT NULL DEFAULT 0,
    checklist_done               SMALLINT     NOT NULL DEFAULT 0,
    estimate_min                 INT          NOT NULL DEFAULT 30,
    actual_focus_min             INT          NOT NULL DEFAULT 0,
    min_chunk_min                SMALLINT     NOT NULL DEFAULT 30,
    plan_day_ymd                 INT          NULL DEFAULT NULL,
    due_at_ms                    BIGINT       NULL DEFAULT NULL,
    due_has_time                 TINYINT      NOT NULL DEFAULT 0,
    blocked_reason               VARCHAR(255) NOT NULL,
    tags_json                    LONGTEXT     NOT NULL,
    sort_key                     VARCHAR(64)  NOT NULL,
    source_template_id           VARCHAR(32)  NULL DEFAULT NULL,
    recurrence_id                VARCHAR(32)  NULL DEFAULT NULL,
    has_phasegrid_link           TINYINT      NOT NULL DEFAULT 0,
    remote_is_critical           TINYINT      NOT NULL DEFAULT 0,
    remote_readonly_state        VARCHAR(32)  NOT NULL DEFAULT 'none',
    mutation_origin              VARCHAR(32)  NOT NULL DEFAULT 'local_user',
    row_rev                      BIGINT       NOT NULL DEFAULT 1,
    hlc_ts                       BIGINT       NOT NULL,
    hlc_map_json                 LONGTEXT     NOT NULL,
    completed_at_ms              BIGINT       NULL DEFAULT NULL,
    completed_by_user_id         VARCHAR(32)  NULL DEFAULT NULL,
    archived_at_ms               BIGINT       NULL DEFAULT NULL,
    created_at_ms                BIGINT       NOT NULL,
    updated_at_ms                BIGINT       NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tkg_tasks_ws_vis_list_sort (tenant_id, workspace_id, visibility, list_id, archived_at_ms, sort_key),
    KEY idx_tkg_tasks_ws_owner_priv (tenant_id, workspace_id, owner_user_id, visibility, archived_at_ms, status),
    KEY idx_tkg_tasks_ws_assignee_due (tenant_id, workspace_id, visibility, assignee_user_id, status, due_at_ms),
    KEY idx_tkg_tasks_ws_planday (tenant_id, workspace_id, plan_day_ymd, status),
    KEY idx_tkg_tasks_ws_rev (tenant_id, workspace_id, row_rev),
    KEY idx_tkg_tasks_ws_fk (workspace_id),
    KEY idx_tkg_tasks_list_fk (list_id),
    KEY idx_tkg_tasks_owner_fk (owner_user_id),
    KEY idx_tkg_tasks_assignee_fk (assignee_user_id),
    KEY idx_tkg_tasks_reporter_fk (reporter_user_id),
    KEY idx_tkg_tasks_tpl_fk (source_template_id),
    KEY idx_tkg_tasks_comp_by_fk (completed_by_user_id),
    CONSTRAINT fk_tkg_tasks_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_tasks_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_tasks_list FOREIGN KEY (list_id) REFERENCES tkg_lists (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_tasks_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_tasks_assignee FOREIGN KEY (assignee_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_tasks_reporter FOREIGN KEY (reporter_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_tasks_tpl FOREIGN KEY (source_template_id) REFERENCES tkg_templates (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_tasks_comp_by FOREIGN KEY (completed_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_tasks_vis CHECK (visibility IN ('private', 'team')),
    CONSTRAINT chk_tkg_tasks_status CHECK (status IN ('triage', 'todo', 'doing', 'blocked', 'done', 'cancelled')),
    CONSTRAINT chk_tkg_tasks_prio CHECK (priority IN ('p0', 'p1', 'p2', 'p3')),
    CONSTRAINT chk_tkg_tasks_prog CHECK (progress_pct BETWEEN 0 AND 100),
    CONSTRAINT chk_tkg_tasks_drive CHECK (drive_progress_by_checklist IN (0, 1)),
    CONSTRAINT chk_tkg_tasks_chk_cnt CHECK (checklist_total >= 0 AND checklist_total <= 50 AND checklist_done >= 0 AND checklist_done <= checklist_total),
    CONSTRAINT chk_tkg_tasks_est CHECK (estimate_min BETWEEN 0 AND 14400 AND actual_focus_min >= 0),
    CONSTRAINT chk_tkg_tasks_chunk CHECK (min_chunk_min IN (15, 30, 45, 60, 90, 120)),
    CONSTRAINT chk_tkg_tasks_duetime CHECK (due_has_time IN (0, 1)),
    CONSTRAINT chk_tkg_tasks_pg_flags CHECK (has_phasegrid_link IN (0, 1) AND remote_is_critical IN (0, 1)),
    CONSTRAINT chk_tkg_tasks_pg_ro CHECK (remote_readonly_state IN ('none', 'remote_summary_readonly', 'remote_project_readonly', 'remote_deleted')),
    CONSTRAINT chk_tkg_tasks_origin CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 4. 扁平微步检查项表（前缀 chk_；物理无 parent_id 列强制两层扁平）
CREATE TABLE IF NOT EXISTS tkg_checklists (
    id                  VARCHAR(32)  NOT NULL,
    tenant_id           VARCHAR(32)  NOT NULL,
    workspace_id        VARCHAR(32)  NOT NULL,
    task_id             VARCHAR(32)  NOT NULL,
    visibility          VARCHAR(32)  NOT NULL,
    owner_user_id       VARCHAR(32)  NOT NULL,
    title               VARCHAR(255) NOT NULL,
    is_checked          TINYINT      NOT NULL DEFAULT 0,
    estimate_min        SMALLINT     NOT NULL DEFAULT 15,
    sort_key            VARCHAR(64)  NOT NULL,
    checked_at_ms       BIGINT       NULL DEFAULT NULL,
    checked_by_user_id  VARCHAR(32)  NULL DEFAULT NULL,
    hlc_ts              BIGINT       NOT NULL,
    created_at_ms       BIGINT       NOT NULL,
    updated_at_ms       BIGINT       NOT NULL,
    PRIMARY KEY (id),
    KEY idx_tkg_checklists_task_sort (tenant_id, task_id, sort_key),
    KEY idx_tkg_checklists_ws_vis_owner (tenant_id, workspace_id, visibility, owner_user_id),
    KEY idx_tkg_checklists_ws_fk (workspace_id),
    KEY idx_tkg_checklists_task_fk (task_id),
    KEY idx_tkg_checklists_owner_fk (owner_user_id),
    KEY idx_tkg_checklists_chk_by_fk (checked_by_user_id),
    CONSTRAINT fk_tkg_checklists_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_checklists_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_checklists_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_checklists_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_checklists_chk_by FOREIGN KEY (checked_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_checklists_vis CHECK (visibility IN ('private', 'team')),
    CONSTRAINT chk_tkg_checklists_checked CHECK (is_checked IN (0, 1)),
    CONSTRAINT chk_tkg_checklists_est CHECK (estimate_min BETWEEN 0 AND 480)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

#### 4.1.2 SQLite WAL 等价 DDL（100% 语义与约束同构）

```sql
CREATE TABLE IF NOT EXISTS tkg_lists (
    id                VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id         VARCHAR(32)  NOT NULL,
    workspace_id      VARCHAR(32)  NOT NULL,
    owner_user_id     VARCHAR(32)  NULL DEFAULT NULL,
    kind              VARCHAR(32)  NOT NULL CHECK (kind IN ('inbox', 'triage', 'personal', 'team')),
    visibility        VARCHAR(32)  NOT NULL CHECK (visibility IN ('private', 'team')),
    name              VARCHAR(128) NOT NULL,
    color_hex         VARCHAR(16)  NOT NULL,
    icon_key          VARCHAR(32)  NOT NULL,
    sort_key          VARCHAR(64)  NOT NULL,
    default_view      VARCHAR(32)  NOT NULL DEFAULT 'list' CHECK (default_view IN ('timebox', 'list', 'matrix', 'kanban')),
    is_system_anchor  TINYINT      NOT NULL DEFAULT 0 CHECK (is_system_anchor IN (0, 1)),
    archived_at_ms    BIGINT       NULL DEFAULT NULL,
    created_at_ms     BIGINT       NOT NULL,
    updated_at_ms     BIGINT       NOT NULL,
    CONSTRAINT fk_tkg_lists_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_lists_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_lists_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_lists_kind_vis CHECK (
        (kind IN ('inbox', 'personal') AND visibility = 'private') OR
        (kind IN ('triage', 'team') AND visibility = 'team')
    )
);
CREATE INDEX IF NOT EXISTS idx_tkg_lists_ws_vis_sort ON tkg_lists (tenant_id, workspace_id, visibility, archived_at_ms, sort_key);
CREATE INDEX IF NOT EXISTS idx_tkg_lists_owner_kind ON tkg_lists (tenant_id, workspace_id, owner_user_id, kind);
CREATE INDEX IF NOT EXISTS idx_tkg_lists_ws_fk ON tkg_lists (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_lists_owner_fk ON tkg_lists (owner_user_id);

CREATE TABLE IF NOT EXISTS tkg_templates (
    id                    VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id             VARCHAR(32)  NOT NULL,
    workspace_id          VARCHAR(32)  NULL DEFAULT NULL,
    parent_template_id    VARCHAR(32)  NULL DEFAULT NULL,
    slug                  VARCHAR(64)  NOT NULL,
    category              VARCHAR(32)  NOT NULL CHECK (category IN ('role_daily', 'finance_legal', 'ops_growth', 'tech_delivery', 'team_ritual', 'admin_hr')),
    target_scope          VARCHAR(32)  NOT NULL CHECK (target_scope IN ('private', 'team')),
    title                 VARCHAR(128) NOT NULL,
    subtitle              VARCHAR(255) NOT NULL,
    role_badge            VARCHAR(32)  NOT NULL,
    estimated_total_min   INT          NOT NULL DEFAULT 60,
    task_count            SMALLINT     NOT NULL DEFAULT 1,
    is_builtin            TINYINT      NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
    usage_count           INT          NOT NULL DEFAULT 0,
    sort_order            SMALLINT     NOT NULL DEFAULT 100,
    template_body_json    TEXT         NOT NULL,
    created_by_user_id    VARCHAR(32)  NULL DEFAULT NULL,
    archived_at_ms        BIGINT       NULL DEFAULT NULL,
    created_at_ms         BIGINT       NOT NULL,
    updated_at_ms         BIGINT       NOT NULL,
    CONSTRAINT uk_tkg_templates_tenant_slug UNIQUE (tenant_id, slug),
    CONSTRAINT fk_tkg_templates_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_templates_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_templates_parent FOREIGN KEY (parent_template_id) REFERENCES tkg_templates (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_templates_creator FOREIGN KEY (created_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_templates_cnt CHECK (task_count BETWEEN 1 AND 50 AND estimated_total_min >= 0)
);
CREATE INDEX IF NOT EXISTS idx_tkg_templates_builtin_cat ON tkg_templates (is_builtin, category, sort_order);
CREATE INDEX IF NOT EXISTS idx_tkg_templates_tenant_ws ON tkg_templates (tenant_id, workspace_id, archived_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_templates_ws_fk ON tkg_templates (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_templates_parent_fk ON tkg_templates (parent_template_id);
CREATE INDEX IF NOT EXISTS idx_tkg_templates_creator_fk ON tkg_templates (created_by_user_id);

CREATE TABLE IF NOT EXISTS tkg_tasks (
    id                           VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id                    VARCHAR(32)  NOT NULL,
    workspace_id                 VARCHAR(32)  NOT NULL,
    list_id                      VARCHAR(32)  NOT NULL,
    visibility                   VARCHAR(32)  NOT NULL CHECK (visibility IN ('private', 'team')),
    owner_user_id                VARCHAR(32)  NOT NULL,
    assignee_user_id             VARCHAR(32)  NULL DEFAULT NULL,
    reporter_user_id             VARCHAR(32)  NULL DEFAULT NULL,
    title                        VARCHAR(255) NOT NULL,
    notes_md                     TEXT         NOT NULL,
    status                       VARCHAR(32)  NOT NULL DEFAULT 'todo' CHECK (status IN ('triage', 'todo', 'doing', 'blocked', 'done', 'cancelled')),
    priority                     VARCHAR(32)  NOT NULL DEFAULT 'p2' CHECK (priority IN ('p0', 'p1', 'p2', 'p3')),
    progress_pct                 SMALLINT     NOT NULL DEFAULT 0 CHECK (progress_pct BETWEEN 0 AND 100),
    drive_progress_by_checklist  TINYINT      NOT NULL DEFAULT 1 CHECK (drive_progress_by_checklist IN (0, 1)),
    checklist_total              SMALLINT     NOT NULL DEFAULT 0,
    checklist_done               SMALLINT     NOT NULL DEFAULT 0,
    estimate_min                 INT          NOT NULL DEFAULT 30,
    actual_focus_min             INT          NOT NULL DEFAULT 0,
    min_chunk_min                SMALLINT     NOT NULL DEFAULT 30 CHECK (min_chunk_min IN (15, 30, 45, 60, 90, 120)),
    plan_day_ymd                 INT          NULL DEFAULT NULL,
    due_at_ms                    BIGINT       NULL DEFAULT NULL,
    due_has_time                 TINYINT      NOT NULL DEFAULT 0 CHECK (due_has_time IN (0, 1)),
    blocked_reason               VARCHAR(255) NOT NULL,
    tags_json                    TEXT         NOT NULL,
    sort_key                     VARCHAR(64)  NOT NULL,
    source_template_id           VARCHAR(32)  NULL DEFAULT NULL,
    recurrence_id                VARCHAR(32)  NULL DEFAULT NULL,
    has_phasegrid_link           TINYINT      NOT NULL DEFAULT 0 CHECK (has_phasegrid_link IN (0, 1)),
    remote_is_critical           TINYINT      NOT NULL DEFAULT 0 CHECK (remote_is_critical IN (0, 1)),
    remote_readonly_state        VARCHAR(32)  NOT NULL DEFAULT 'none' CHECK (remote_readonly_state IN ('none', 'remote_summary_readonly', 'remote_project_readonly', 'remote_deleted')),
    mutation_origin              VARCHAR(32)  NOT NULL DEFAULT 'local_user' CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence')),
    row_rev                      BIGINT       NOT NULL DEFAULT 1,
    hlc_ts                       BIGINT       NOT NULL,
    hlc_map_json                 TEXT         NOT NULL,
    completed_at_ms              BIGINT       NULL DEFAULT NULL,
    completed_by_user_id         VARCHAR(32)  NULL DEFAULT NULL,
    archived_at_ms               BIGINT       NULL DEFAULT NULL,
    created_at_ms                BIGINT       NOT NULL,
    updated_at_ms                BIGINT       NOT NULL,
    CONSTRAINT fk_tkg_tasks_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_tasks_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_tasks_list FOREIGN KEY (list_id) REFERENCES tkg_lists (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_tasks_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_tasks_assignee FOREIGN KEY (assignee_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_tasks_reporter FOREIGN KEY (reporter_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_tasks_tpl FOREIGN KEY (source_template_id) REFERENCES tkg_templates (id) ON DELETE SET NULL,
    CONSTRAINT fk_tkg_tasks_comp_by FOREIGN KEY (completed_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_tasks_chk_cnt CHECK (checklist_total >= 0 AND checklist_total <= 50 AND checklist_done >= 0 AND checklist_done <= checklist_total),
    CONSTRAINT chk_tkg_tasks_est CHECK (estimate_min BETWEEN 0 AND 14400 AND actual_focus_min >= 0)
);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_vis_list_sort ON tkg_tasks (tenant_id, workspace_id, visibility, list_id, archived_at_ms, sort_key);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_owner_priv ON tkg_tasks (tenant_id, workspace_id, owner_user_id, visibility, archived_at_ms, status);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_assignee_due ON tkg_tasks (tenant_id, workspace_id, visibility, assignee_user_id, status, due_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_planday ON tkg_tasks (tenant_id, workspace_id, plan_day_ymd, status);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_rev ON tkg_tasks (tenant_id, workspace_id, row_rev);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_fk ON tkg_tasks (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_list_fk ON tkg_tasks (list_id);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_owner_fk ON tkg_tasks (owner_user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_assignee_fk ON tkg_tasks (assignee_user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_reporter_fk ON tkg_tasks (reporter_user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_tpl_fk ON tkg_tasks (source_template_id);
CREATE INDEX IF NOT EXISTS idx_tkg_tasks_comp_by_fk ON tkg_tasks (completed_by_user_id);

CREATE TABLE IF NOT EXISTS tkg_checklists (
    id                  VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id           VARCHAR(32)  NOT NULL,
    workspace_id        VARCHAR(32)  NOT NULL,
    task_id             VARCHAR(32)  NOT NULL,
    visibility          VARCHAR(32)  NOT NULL CHECK (visibility IN ('private', 'team')),
    owner_user_id       VARCHAR(32)  NOT NULL,
    title               VARCHAR(255) NOT NULL,
    is_checked          TINYINT      NOT NULL DEFAULT 0 CHECK (is_checked IN (0, 1)),
    estimate_min        SMALLINT     NOT NULL DEFAULT 15 CHECK (estimate_min BETWEEN 0 AND 480),
    sort_key            VARCHAR(64)  NOT NULL,
    checked_at_ms       BIGINT       NULL DEFAULT NULL,
    checked_by_user_id  VARCHAR(32)  NULL DEFAULT NULL,
    hlc_ts              BIGINT       NOT NULL,
    created_at_ms       BIGINT       NOT NULL,
    updated_at_ms       BIGINT       NOT NULL,
    CONSTRAINT fk_tkg_checklists_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_checklists_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_checklists_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_checklists_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_checklists_chk_by FOREIGN KEY (checked_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_tkg_checklists_task_sort ON tkg_checklists (tenant_id, task_id, sort_key);
CREATE INDEX IF NOT EXISTS idx_tkg_checklists_ws_vis_owner ON tkg_checklists (tenant_id, workspace_id, visibility, owner_user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_checklists_ws_fk ON tkg_checklists (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_checklists_task_fk ON tkg_checklists (task_id);
CREATE INDEX IF NOT EXISTS idx_tkg_checklists_owner_fk ON tkg_checklists (owner_user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_checklists_chk_by_fk ON tkg_checklists (checked_by_user_id);
```

### 4.2 JSON 扩展列序列化契约（零 Schema 漂移）

1. **`tkg_tasks.hlc_map_json`（全局唯一 11 个二字母短键字典，与 `D04` `sched.MergeTaskHLC` 逐字节对齐）**：
   - 固定为一级扁平键值映射 `map[string]int64`，序列化体积恒 `< 220 Bytes`；
   - **11 短键精确映射表**：`ti`（`title`）、`st`（`status`）、`pr`（`priority`）、`ls`（`list_id`）、`as`（`assignee_user_id`）、`es`（`estimate_min`）、`pd`（`plan_day_ymd`）、`du`（`due_at_ms` + `due_has_time`）、`pg`（`progress_pct` + `drive_progress_by_checklist`）、`br`（`blocked_reason`）、`nt`（`notes_md`）；
   - 每次写入受控字段时调用 `newHLC := s.hlc.AdvanceAfter(task.HlcTs)` 推进因果水位，同步更新对应短键与行级最大水位 `tkg_tasks.hlc_ts = newHLC`。
2. **`tkg_templates.template_body_json`**：
   ```json
   {
     "schemaVersion": 1,
     "listPreset": { "name": "月末财务结账与报税", "colorHex": "#0D9488", "iconKey": "calculator", "defaultView": "list" },
     "tasks": [
       {
         "title": "导出本月银行流水并与资金日记账逐笔勾对",
         "priority": "p0",
         "estimateMin": 60,
         "dayOffset": 0,
         "recurrenceHint": { "rrule": "FREQ=MONTHLY;BYMONTHDAY=-1", "workdayPolicy": "prev_workday" },
         "checklists": [
           { "title": "下载基本户与一般户全月电子回单", "estimateMin": 15 },
           { "title": "核销未达账项并编制银行存款余额调节表", "estimateMin": 30 },
           { "title": "出纳与主管会计双签归档", "estimateMin": 15 }
         ]
       }
     ]
   }
   ```

### 4.3 内置 16 套本土岗位与团队 SOP 模板全量冻结目录

全部归属系统只读租户 `tnt_00000000000000000001`（`is_builtin = 1`），编译期经 `go:embed` 内嵌并在首次迁移时幂等同步落表；**文案 100% 采用真实职场业务语言，严禁出现任何底层技术自夸词汇**：

| 保留模板 ID | `slug` | 分类 (`category`) | 适用空间 | 岗位标签 | 模板标题（真实业务 SOP） | 任务×微步数 |
| :--- | :--- | :---: | :---: | :---: | :--- | :---: |
| `tpl_00000000000000000001` | `finance-month-end-close` | `finance_legal` | `team` | `财务会计` | 月末财务结账与增值税纳税申报核对清单 | `6 任务 / 18 步` |
| `tpl_00000000000000000002` | `legal-contract-review` | `finance_legal` | `team` | `法务合规` | 商务采购与销售合同四审风控检查单 | `4 任务 / 16 步` |
| `tpl_00000000000000000003` | `tech-release-cutover` | `tech_delivery` | `team` | `研发交付` | 生产环境版本上线前验证、灰度与回滚巡检单 | `5 任务 / 17 步` |
| `tpl_00000000000000000004` | `ops-campaign-launch` | `ops_growth` | `team` | `市场运营` | 营销活动上线前全渠道物料、优惠券与客服对齐单 | `5 任务 / 15 步` |
| `tpl_00000000000000000005` | `sales-ka-renewal` | `ops_growth` | `team` | `销售商务` | 大客户季度业务复盘、续约报价与回款跟进流程 | `5 任务 / 14 步` |
| `tpl_00000000000000000006` | `hr-new-hire-week1` | `admin_hr` | `team` | `人事行政` | 新员工入职首周设备开通、制度培训与导师带教单 | `5 任务 / 16 步` |
| `tpl_00000000000000000007` | `cs-incident-2h-response` | `team_ritual` | `team` | `客户成功` | 线上重点客户紧急客诉 2 小时响应与根因复盘单 | `4 任务 / 12 步` |
| `tpl_00000000000000000008` | `team-daily-triage-ritual` | `team_ritual` | `team` | `团队主管` | 团队晨会 15 分钟公共收件箱分诊与受阻协同清障 | `3 任务 / 9 步` |
| `tpl_00000000000000000009` | `presales-bidding-pack` | `tech_delivery` | `team` | `售前交付` | 政企招投标标书资质核验、签章与封标递交检查表 | `6 任务 / 20 步` |
| `tpl_00000000000000000010` | `ecom-weekly-stock-audit` | `ops_growth` | `team` | `电商运营` | 店铺周度动销率复盘、临期清仓与安全库存补货单 | `4 任务 / 13 步` |
| `tpl_00000000000000000011` | `personal-morning-focus` | `role_daily` | `private` | `个人效能` | 晨间 10 分钟收件箱清空与今日三件要事时间规划 | `3 任务 / 9 步` |
| `tpl_00000000000000000012` | `personal-friday-review` | `role_daily` | `private` | `个人效能` | 周五下午工作收尾清零、待跟进盘点与下周重点预排 | `4 任务 / 12 步` |
| `tpl_00000000000000000013` | `pm-user-interview-flow` | `role_daily` | `private` | `产品经理` | 用户深度访谈邀约、提纲准备、纪要整理与需求提炼 | `4 任务 / 14 步` |
| `tpl_00000000000000000014` | `media-article-three-proof` | `ops_growth` | `team` | `内容编辑` | 公众号与新媒体推文事实核查、版权排雷与三校一审 | `4 任务 / 14 步` |
| `tpl_00000000000000000015` | `admin-office-safety-check` | `admin_hr` | `team` | `行政后勤` | 季度固定资产盘点、机房用电与消防安全例行巡检 | `5 任务 / 15 步` |
| `tpl_00000000000000000016` | `consultant-milestone-bill` | `role_daily` | `private` | `独立顾问` | 咨询项目阶段交付物确认单签署、开票与回款跟进 | `4 任务 / 12 步` |

---

## 5. 接口与协议设计

### 5.1 REST 外部接口清单与完整载荷示例

所有路径挂载于 `/api/v1/workspaces/{workspaceId}` 下，由 `D01` 空间成员鉴权中间件前置注入 `RequestContext`。

| 方法 & 路径 | 风险分级 | 所需 Scope | 核心语义说明 |
| :--- | :---: | :---: | :--- |
| `GET .../lists` | `L0` | `task:read` | 返回当前空间可见清单（`team` 清单全员可见；`private` 清单仅在 `AllowPrivateVault` 时返回本人清单）。 |
| `POST .../lists` | `L1` | `task:write` | 创建 `personal` 或 `team` 自定义清单（禁止手工创建第二个 `inbox` 或 `triage` 系统锚点）。 |
| `PATCH .../lists/{listId}` | `L1` | `task:write` | 修改清单名、颜色、图标、默认视图或通过 `prevListId / nextListId`（4 参可见性校验）调整排序；**所有清单创建后物理禁止修改 `kind` 与 `visibility`**。 |
| `DELETE .../lists/{listId}` | `L1` | `task:write` | 归档自定义空清单（`is_system_anchor=1` 的 `inbox/triage` 硬拦截返回 `409`）。 |
| `GET .../tasks` | `L0` | `task:read` | 多维过滤分页查询任务（支持 `listId`, `visibility`, `status`, `assigneeId`, `planDayYmd`, `dueBeforeMs`, `q`）。 |
| `POST .../tasks` | `L1` | `task:write` | 创建任务：支持结构化字段直传，或传 `quickInput` 自动调用 `sched.QuickParse` 一步解析日期/耗时/标签/指派人。 |
| `GET .../tasks/{taskId}` | `L0` | `task:read` | 获取单条任务完整详情及按 `sort_key` 升序排列的 `checklists[]`（私密越权统一返 `404`）。 |
| `PATCH .../tasks/{taskId}` | `L1` | `task:write` | 局部更新任务属性与状态（自动执行 Bidi 控制符清洗、校验 6 态转换表、序格只读锁、可选 `ifMatchRev` 与 11 键 HLC 水位）。 |
| `POST .../tasks/{taskId}/triage` | `L1` | `task:write` | 团队公共分诊台专用动作：`mode = "claim" \| "assign" \| "reject"`，原子完成清单迁移、指派与状态流转。 |
| `POST .../tasks/{taskId}/publish-to-team` | `L1` | `task:write` + `user_session` | 本人将 `private` 任务显式公开推入指定 `triage` 或 `team` 清单（级联刷新检查项 `visibility='team'` 并递增空间 `rev`）。 |
| `POST .../tasks/{taskId}/move` | `L1` | `task:write` | 看板/清单拖拽移动：接收 `targetListId`, `targetStatus`, `prevTaskId`, `nextTaskId`（强制 4 参 `visibilityGuardSQL` 校验同清单可见性，他人私密锚点返无差别 `404`）。 |
| `DELETE .../tasks/{taskId}` | `L1` | `task:write` | 归档任务（写 `archived_at_ms`）；对活跃序格映射任务要求先解绑或走归档投影。 |
| `POST .../tasks/{taskId}/checklists` | `L1` | `task:write` | 新增扁平微步检查项（单任务硬上限 `50` 条），按 `drive_progress_by_checklist` 重算父任务进度。 |
| `PATCH .../tasks/{taskId}/checklists/{itemId}` | `L1` | `task:write` | 勾选/取消勾选、改名或通过 `prevItemId / nextItemId`（同任务 4 参可见性校验）排序检查项，实时返回父任务进度摘要。 |
| `DELETE .../tasks/{taskId}/checklists/{itemId}` | `L1` | `task:write` | 删除检查项并重算父任务 `checklistTotal / checklistDone / progressPct`。 |
| `GET .../templates` | `L0` | `task:read` | 获取 16 套系统内置 SOP 模板 + 本空间自定义模板目录。 |
| `POST .../templates/{templateId}/instantiate` | `L1` | `task:write` | 指定基准日 `anchorDayYmd` 与目标可见性/清单，一键事务实例化整套 SOP 清单、任务与微步检查项。 |
| `POST .../templates` | `L1` | `task:write` + `user_session` | 仅限人类会话将现有清单或任务脱敏另存为空间 SOP 模板（若源清单为 `private` 且目标 `targetScope=='team'`，必须显式传 `confirmPublishFromPrivate: true`）。 |
| `POST .../lists/{listId}/phasegrid-export-pack` | `L0` | `task:read` | `NG-1` 生态互补桥：将共享清单打包为 `序格 PhaseGrid` 标准立项导入 JSON 与一键跳转预填载荷。 |

#### 5.1.1 关键接口完整 JSON 请求/响应示例

1. **`POST /api/v1/workspaces/{workspaceId}/tasks`（双语快录一行建单）**：
   - 请求：
     ```json
     {
       "listId": "lst_01jex8k9p2a4b6c8d0e2",
       "quickInput": "明天下午4点前核对华东渠道年度续约报价单 ~45m !P0 #商务 #合同"
     }
     ```
   - 响应（`HTTP 201 Created`）：
     ```json
     {
       "ok": true,
       "requestId": "req_8c19d20a4f7b3312",
       "data": {
         "id": "tki_01jexa77k9m2n4p6q8r0",
         "workspaceId": "wsp_01jex8k9n8v0w2x4y6z8",
         "listId": "lst_01jex8k9p2a4b6c8d0e2",
         "visibility": "private",
         "ownerUserId": "usr_01jex8k9m2p4q6r8s0t2",
         "assigneeUserId": "usr_01jex8k9m2p4q6r8s0t2",
         "title": "核对华东渠道年度续约报价单",
         "notesMd": "",
         "status": "todo",
         "priority": "p0",
         "progressPct": 0,
         "driveProgressByChecklist": true,
         "checklistTotal": 0,
         "checklistDone": 0,
         "estimateMin": 45,
         "actualFocusMin": 0,
         "minChunkMin": 30,
         "planDayYmd": 20261212,
         "dueAtMs": 1797062400000,
         "dueHasTime": true,
         "blockedReason": "",
         "tags": ["商务", "合同"],
         "sortKey": "V",
         "hasPhasegridLink": false,
         "remoteIsCritical": false,
         "remoteReadonlyState": "none",
         "rowRev": 43,
         "completedAtMs": null,
         "createdAtMs": 1796980544000,
         "updatedAtMs": 1796980544000
       }
     }
     ```

2. **`POST /api/v1/workspaces/{workspaceId}/tasks/{taskId}/triage`（团队收件箱分诊派单）**：
   - 请求：
     ```json
     {
       "mode": "assign",
       "targetListId": "lst_01jex900t1t3v5w7x9y1",
       "assigneeUserId": "usr_01jex8m2a4c6e8g0j2k4",
       "priority": "p1",
       "estimateMin": 60,
       "planDayYmd": 20261211,
       "ifMatchRev": 18
     }
     ```
   - 响应（`HTTP 200 OK`）：
     ```json
     {
       "ok": true,
       "requestId": "req_3e71b904c2a85501",
       "data": {
         "id": "tki_01jex999z1x2c3v4b5n6",
         "listId": "lst_01jex900t1t3v5w7x9y1",
         "visibility": "team",
         "status": "todo",
         "assigneeUserId": "usr_01jex8m2a4c6e8g0j2k4",
         "priority": "p1",
         "estimateMin": 60,
         "planDayYmd": 20261211,
         "sortKey": "0z",
         "rowRev": 44
       }
     }
     ```

3. **`PATCH /api/v1/workspaces/{workspaceId}/tasks/{taskId}/checklists/{itemId}`（勾选微步驱动父任务进度）**：
   - 请求：
     ```json
     {
       "isChecked": true
     }
     ```
   - 响应（`HTTP 200 OK`，父任务 3 项完成 2 项自动算得 `progressPct: 66`）：
     ```json
     {
       "ok": true,
       "requestId": "req_6a02f44e9d1c7720",
       "data": {
         "item": {
           "id": "chk_01jexb11m3n5p7q9r1s3",
           "taskId": "tki_01jexa77k9m2n4p6q8r0",
           "title": "核销未达账项并编制银行存款余额调节表",
           "isChecked": true,
           "estimateMin": 30,
           "sortKey": "V",
           "checkedAtMs": 1796981100000
         },
         "parentTaskSummary": {
           "taskId": "tki_01jexa77k9m2n4p6q8r0",
           "status": "doing",
           "checklistTotal": 3,
           "checklistDone": 2,
           "progressPct": 66,
           "allChecklistsDone": false,
           "rowRev": 45
         }
       }
     }
     ```

### 5.2 内部 Go SPI 接口精确签名（`internal/platform/ports/task.go`）

```go
package ports

import (
	"context"
	"taskgrid/internal/platform/reqctx"
)

type TaskMeta struct {
	TaskID              string
	ListID              string
	Visibility          string // private | team
	OwnerUserID         string
	AssigneeUserID      string
	Status              string
	Priority            string
	ProgressPct         int
	EstimateMin         int
	MinChunkMin         int
	HasPhasegridLink    bool
	RemoteIsCritical    bool
	RemoteReadonlyState string
	HlcTs               int64
	RowRev              int64
}

type TaskSyncSnapshot struct {
	TaskID              string
	Title               string
	Status              string
	ProgressPct         int
	MutationOrigin      string
	RemoteReadonlyState string
	HlcTs               int64
	HlcMap              map[string]int64 // 11 二字母短键: ti,st,pr,ls,as,es,pd,du,pg,br,nt
	UpdatedAtMs         int64
}

type SnapshotListRow struct {
	ID, Kind, Visibility, OwnerUserID, Name, ColorHex, IconKey, SortKey, DefaultView string
	IsSystemAnchor                                                                    bool
}

type SnapshotTaskRow struct {
	ID, ListID, Visibility, OwnerUserID, AssigneeUserID, Title, Status, Priority, SortKey string
	ProgressPct, ChecklistTotal, ChecklistDone, EstimateMin, ActualFocusMin, MinChunkMin  int
	PlanDayYMD                                                                            int
	DueAtMs, CompletedAtMs                                                                *int64
	DueHasTime, HasPhasegridLink, RemoteIsCritical                                        bool
	RemoteReadonlyState                                                                   string
	Tags                                                                                  []string
	RowRev, HlcTs                                                                         int64
}

type SnapshotChecklistRow struct {
	ID, TaskID, Visibility, Title, SortKey string
	IsChecked                              bool
	EstimateMin                            int
}

type SchedulableTask struct {
	TaskID           string
	Visibility       string
	OwnerUserID      string
	AssigneeUserID   string
	Status           string
	Priority         string // p0..p3
	EstimateMin      int
	RemainingMin     int
	MinChunkMin      int
	PlanDayYMD       int // 0 表示未指定
	DueAtMs          int64
	RemoteIsCritical bool
}

type PhaseGridInboundPatch struct {
	TaskID              string // 为空时在指定 team/personal 清单新建映射任务
	TargetListID        string
	OwnerUserID         string
	AssigneeUserID      string
	Title               string
	Status              string // 已由 D05 映射为事格 6 态（支持 cancelled -> todo 重开）
	ProgressPct         int
	EstimateMin         int
	DueAtMs             *int64
	RemoteIsCritical    bool
	RemoteReadonlyState string // none | remote_summary_readonly | remote_project_readonly | remote_deleted
}

type AITaskDraft struct {
	TargetListID   string
	Visibility     string // private | team (当为 private 时必须校验 rc.AllowPrivateVault)
	AssigneeUserID string
	Title          string
	NotesMd        string
	Status         string // triage | todo
	Priority       string // p0..p3
	EstimateMin    int
	PlanDayYMD     int
	DueAtMs        *int64
	Tags           []string
	Checklists     []string
}

type AIBatchTaskSpec struct {
	ProposalID        string
	Mode              string // "create_tasks" (chaos_extract / mcp_batch_mutation) | "append_checklists" (micro_breakdown)
	TargetTaskID      string // Mode == "append_checklists" 时必填
	Tasks             []AITaskDraft
	MicroChecklistOps []string
}

type TaskStore interface {
	// GetTaskMetaForUpdate 供 D03/D05/D06 在写事务内按 4 参可见性守卫读取并锁定任务核心元数据。
	GetTaskMetaForUpdate(txCtx context.Context, rc reqctx.RequestContext, taskID string) (TaskMeta, error)
	// GetTaskForSyncTx 供 D05 出站 Worker 在事务内读取待回写序格的最新状态、进度与 11 键 HLC 快照。
	GetTaskForSyncTx(txCtx context.Context, tenantID, workspaceID, taskID string) (TaskSyncSnapshot, error)
	// ListTasksForSnapshot 供 D04 紧凑列式工作台快照读取：未归档未完结任务 + 近 14 天内 (completed_at_ms >= completedSinceMs) 已完结任务，严格执行 rc 4 参私密隔离。
	ListTasksForSnapshot(ctx context.Context, rc reqctx.RequestContext, completedSinceMs int64) (lists []SnapshotListRow, tasks []SnapshotTaskRow, checklists []SnapshotChecklistRow, err error)
	// ListSchedulableTasks 供 D03 自动排块求解器读取指定成员待排任务（严格注入私密行级谓词）。
	ListSchedulableTasks(ctx context.Context, rc reqctx.RequestContext, targetUserID string, horizonEndMs int64) ([]SchedulableTask, error)
	// CloneRecurringInstanceTx 供 D03 周期引擎在同事务内按母单克隆下一期行动任务与未勾选检查项。
	CloneRecurringInstanceTx(txCtx context.Context, tenantID, sourceTaskID string, nextPlanDayYMD int, nextDueAtMs *int64, nowMs int64) (newTaskID string, err error)
	// AddActualFocusMinutesTx 供 D03 番茄专注结束时原子累加 actual_focus_min（携带 rc 执行 4 参私密隔离校验）。
	AddActualFocusMinutesTx(txCtx context.Context, rc reqctx.RequestContext, taskID string, deltaMin int, nowMs int64) error
	// ApplyPhaseGridInboundTx 供 D05 入站同步更新或创建本地任务，强制写 mutation_origin='remote_phasegrid' 斩断回环（仅 visibility='team' 时递增空间 rev）。
	ApplyPhaseGridInboundTx(txCtx context.Context, tenantID, workspaceID string, patch PhaseGridInboundPatch, nowMs int64) (taskID string, newTeamRev int64, err error)
	// ApplyAIProposalTasksTx 供 D06 在人类 user_session 核销 L2 提案后原子批量创建分诊任务或追加微步检查项（写 mutation_origin='local_ai_confirmed'）。
	ApplyAIProposalTasksTx(txCtx context.Context, rc reqctx.RequestContext, batch AIBatchTaskSpec, nowMs int64) ([]string, error)
	// ReassignTeamAssetsTx 供 D08 员工离职交接引擎在同事务内原子移交离职人名下未完结 visibility='team' 任务（刷新 hlc_ts 与 hlc_map_json["as"]）、下属 team 检查项 owner_user_id 及团队清单所有权（物理不触碰、不统计任何 private 数据！）。
	ReassignTeamAssetsTx(txCtx context.Context, tenantID, workspaceID, departingUserID, targetUserID string, nowMs int64) (transferredTasks, transferredLists int64, err error)
	// EnsureDemoSeedIfEmptyTx 在 standalone 首次初始化体验空间时按当日 todayYMD 动态生成鲜活演示任务，并联动 FocusPlanner.SeedDemoTimeblocksTx 播种 4 个今日 15m 时间块。
	EnsureDemoSeedIfEmptyTx(txCtx context.Context, tenantID, workspaceID, demoUserID, timezone string, nowMs int64) error
}

type TemplateCatalog interface {
	EnsureBuiltinTemplatesTx(txCtx context.Context, nowMs int64) error
	InstantiateTemplateTx(txCtx context.Context, rc reqctx.RequestContext, templateID string, anchorDayYMD int, targetListID string, nowMs int64) (createdListID string, createdTaskIDs []string, err error)
}
```

### 5.3 注册的 Action 与领域事件（含零跳号私密单播路由语义）

| 类别 | 标识符 | `@mode` 协同与审计分发语义 |
| :--- | :--- | :--- |
| **Action** | `list.create` · `list.update` · `list.archive` · `template.instantiate` · `template.create` | `@mode=sync_in_tx` 委托 `D08` `QuotaGuard` 校验配额并记录审计日志（若 `visibility='private'`，**绝不递增 `tkg_workspaces.rev`**，且审计日志仅记实体 ID 与动作类型，零私密标题正文）。 |
| **Action** | `task.create` · `task.quick_create` · `task.update` · `task.transition` · `task.triage` · `task.publish_to_team` · `task.move` · `task.archive` · `checklist.add` · `checklist.toggle` · `checklist.move` · `checklist.delete` | `@mode=sync_in_tx`：**仅当 `visibility=='team'`（或 `/publish-to-team`）时调用 `BumpWorkspaceRevTx` 推进空间 `rev`**（私密任务仅自增行级 `row_rev`）；压入操作人 `D04` `Ctrl+Z` 逆操作撤销栈；当 `has_phasegrid_link=1 && mutation_origin IN ('local_user','local_ai_confirmed')` 时同事务调 `D05` `MarkOutboundDirtyInTx` 并于提交后调 `NotifyOutboundFlush`。 |
| **领域事件** | `tkg.list.updated` · `tkg.task.created` · `tkg.task.updated` · `tkg.task.triaged` · `tkg.task.completed` · `tkg.task.moved` · `tkg.checklist.progressed` · `tkg.template.instantiated` | **`@mode=visibility_routed_ws`**：<br/>• 当 `visibility == "team"` 时：携带最新 `teamRev` 向该 `WorkspaceRoom` 全体在线成员广播增量帧，并触发出站 Webhook（`D05`）；<br/>• 当 `visibility == "private"` 时：**不携带/不递增公开 `teamRev`，仅向 `peer.UserID == ownerUserID && peer.AllowPrivateVault` 的本人连接定向单播，且永不触发团队出站 Webhook**！ |

---

## 6. 核心流程与算法

### 6.1 双空间物理行级隔离谓词与离职团队资产安全移交算法

#### 6.1.1 统一可见性 SQL 谓词注入器
所有面向 `tkg_lists`、`tkg_tasks`、`tkg_checklists` 的 `SELECT / UPDATE / DELETE` 语句，均在 Repository 层强制拼接以下 4 参数绑定子句（**严禁提供无 `RequestContext` 的裸 ID 查询入口**）：

```go
// internal/service/task/repo_guard.go
const visibilityGuardSQL = `
  tenant_id = ?
  AND workspace_id = ?
  AND (
        visibility = 'team'
        OR (visibility = 'private' AND owner_user_id = ? AND ? = 1)
      )`

func visibilityArgs(rc reqctx.RequestContext) []any {
	return []any{rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt()}
}
```

- **零特权穿透数学保证**：
  1. 当空间 `owner`（`ActorID = usr_owner`）尝试查询成员 `usr_member` 的私密任务（`visibility = 'private', owner_user_id = 'usr_member'`）时：`visibility = 'team'` 为假，`owner_user_id = 'usr_owner'` 为假，SQL 返回 `0` 行，Service 统一抛出 `404 TKG_TASK_NOT_FOUND`；
  2. 当未授予 `private:access` 的 MCP Agent（`ActorID = usr_owner, AllowPrivateVault = false`）调用时：第 4 参数 `rc.AllowPrivateInt() == 0`，本人名下全部 `private` 任务同样在数据库引擎扫描层被物理剪枝。

#### 6.1.2 显式公开（`publish-to-team`）与离职团队资产全量安全移交（`ReassignTeamAssetsTx`）
```go
// 本人显式将私密待办推入团队清单（唯一合法跨可见性通道；公开瞬间首次递增 tkg_workspaces.rev）
func (s *Service) PublishToTeam(ctx context.Context, rc reqctx.RequestContext, taskID, targetTeamListID string) error {
	if rc.PrincipalType != "user_session" {
		return errs.New(403, "TKG_TASK_PRIVATE_VAULT_DENIED", "HUMAN_SESSION_REQUIRED_TO_PUBLISH", "仅本人浏览器登录会话可公开私密事项", false)
	}
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		task, err := s.repo.GetVisibleTaskForUpdate(txCtx, rc, taskID)
		if err != nil {
			return err // 不存在或非本人私密任务统一返 404
		}
		if task.Visibility != "private" || task.OwnerUserID != rc.ActorID {
			return errs.New(409, "TKG_TASK_VISIBILITY_MISMATCH", "ONLY_PRIVATE_OWNER_CAN_PUBLISH", "仅私密事项创建者本人可执行公开", false)
		}
		targetList, err := s.repo.GetVisibleList(txCtx, rc, targetTeamListID)
		if err != nil {
			return err
		}
		if targetList.Visibility != "team" {
			return errs.New(409, "TKG_TASK_VISIBILITY_MISMATCH", "TARGET_LIST_MUST_BE_TEAM", "目标清单必须为团队共享清单或公共分诊池", false)
		}
		nowMs := s.clock.NowMs()
		newHLC := s.hlc.AdvanceAfter(task.HlcTs)
		task.HlcMap["ls"] = newHLC
		nextStatus := task.Status
		if targetList.Kind == "triage" && (nextStatus == "todo" || nextStatus == "doing") {
			nextStatus = "triage"
			task.HlcMap["st"] = newHLC
		}
		// 计算目标清单尾部排序键；若需重平衡则走内存定位一次性批量更新，绝不先写空串或超长键入库
		tailID, tailKey, err := s.repo.GetListTailTaskAndKeyTx(txCtx, rc.TenantID, rc.WorkspaceID, targetList.ID)
		if err != nil {
			return err
		}
		newSortKey, needRebal := FractionalKeyBetween(tailKey, "")
		teamRev, err := s.repo.BumpWorkspaceRevTx(txCtx, rc.TenantID, rc.WorkspaceID)
		if err != nil {
			return err
		}
		if !needRebal {
			if err := s.repo.UpdateTaskPublishedToTeamTx(txCtx, rc.TenantID, rc.WorkspaceID, task.ID,
				targetList.ID, nextStatus, newSortKey, task.RowRev+1, newHLC, task.HlcMap, nowMs); err != nil {
				return err
			}
		} else {
			if err := s.insertAndRebalanceListTx(txCtx, rc, targetList.ID, task.ID, tailID, "", nextStatus, newHLC, task.HlcMap, nowMs); err != nil {
				return err
			}
		}
		if err := s.repo.UpdateChecklistsVisibilityTx(txCtx, rc.TenantID, rc.WorkspaceID, task.ID, "team", newHLC, nowMs); err != nil {
			return err
		}
		s.recordPostCommitTeamBroadcast(txCtx, rc.WorkspaceID, teamRev, task.ID)
		return nil
	})
}

// ReassignTeamAssetsTx 供 D08 离职资产交接事务调用：
// 硬编码 AND visibility = 'team'，同步移交未完结团队任务（刷新 hlc_ts 与 hlc_map_json["as"]）、下属团队检查项及团队清单；
// 物理不触碰、亦不执行任何 SELECT COUNT 查询离职员工的 private 私密条目！
func (s *Service) ReassignTeamAssetsTx(txCtx context.Context, tenantID, workspaceID, departingUserID, targetUserID string, nowMs int64) (int64, int64, error) {
	teamTasks, err := s.repo.ListUnfinishedTeamTasksByUserForUpdateTx(txCtx, tenantID, workspaceID, departingUserID)
	if err != nil {
		return 0, 0, err
	}
	for _, t := range teamTasks {
		newHLC := s.hlc.AdvanceAfter(t.HlcTs)
		t.HlcMap["as"] = newHLC
		nextOwner := t.OwnerUserID
		if nextOwner == departingUserID {
			nextOwner = targetUserID
		}
		if err := s.repo.UpdateTeamTaskHandoverTx(txCtx, tenantID, workspaceID, t.ID, nextOwner, targetUserID, newHLC, t.HlcMap, nowMs); err != nil {
			return 0, 0, err
		}
		if err := s.repo.ReassignTeamChecklistsOwnerTx(txCtx, tenantID, workspaceID, t.ID, departingUserID, targetUserID, newHLC, nowMs); err != nil {
			return 0, 0, err
		}
	}
	resLists, err := s.db.WriteExec(txCtx).ExecContext(txCtx, `
		UPDATE tkg_lists
		   SET owner_user_id = ?, updated_at_ms = ?
		 WHERE tenant_id = ? AND workspace_id = ? AND visibility = 'team' AND owner_user_id = ?`,
		targetUserID, nowMs, tenantID, workspaceID, departingUserID,
	)
	if err != nil {
		return 0, 0, err
	}
	listCnt, _ := resLists.RowsAffected()
	taskCnt := int64(len(teamTasks))
	if taskCnt+listCnt > 0 {
		if _, err := s.repo.BumpWorkspaceRevTx(txCtx, tenantID, workspaceID); err != nil {
			return 0, 0, err
		}
	}
	return taskCnt, listCnt, nil
}
```

### 6.2 Base62 Fractional Indexing 尾插线性步进与内存定位重排算法

#### 6.2.1 算法不变量与数学收敛证明
- **ASCII 严格递增字母表**：`0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz`（基数 `62`，字节序 `'0'(48) < '9'(57) < 'A'(65) < 'Z'(90) < 'a'(97) < 'z'(122)`，在 SQLite 默认 `BINARY` 与 MySQL `utf8mb4_bin` 下 100% 顺序一致）。
- **非零尾字符不变量**：任意生成的合法 `sort_key` **尾字符绝不等于 `'0'`**（索引 `0`）。只要 `next` 满足该不变量，对于任意 `prev < next`（含 `prev == ""` 头插），二分算法总能在 `<= max(len(prev), len(next)) + 1` 步内找到满足 `prev < midKey < next` 且尾字符索引 `>= 1` 的新键。
- **尾插线性步进优化（`stepKeyLinear`）**：针对占日常新建/追加 90% 以上的尾插场景（`prev != "" && next == ""`），不对 `[prev, "zz..."]` 做指数级折半（否则仅 6 次尾插即增长 1 字节），而是直接将末位字符线性 `+1`（至 `'y'` 饱和后补 `'1'`），单字符即可承载连续 `30..60` 次尾插，`56` 字符上限可支撑超 `3,300` 次连续免重排尾插。

```go
// internal/service/task/fractional.go
const (
	base62Digits                 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	maxSortKeyLenBeforeRebalance = 56 // 小于数据库列宽 VARCHAR(64)，预留安全余量
)

func digitIndex(b byte) (int, bool) {
	switch {
	case b >= '0' && b <= '9':
		return int(b - '0'), true
	case b >= 'A' && b <= 'Z':
		return int(b-'A') + 10, true
	case b >= 'a' && b <= 'z':
		return int(b-'a') + 36, true
	default:
		return 0, false
	}
}

// stepKeyLinear 专用于尾插 (prev != "" && next == "")：线性单步推进，避免 6 次尾插即长 1 位。
func stepKeyLinear(prev string) (string, bool) {
	for i := 0; i < len(prev); i++ {
		if _, ok := digitIndex(prev[i]); !ok {
			return "", true
		}
	}
	lastIdx, _ := digitIndex(prev[len(prev)-1])
	if lastIdx == 0 {
		return "", true // 违反非零尾字符不变量，触发重平衡修复
	}
	var out string
	if lastIdx < 60 { // < 'y' (预留 'z'=61 上界空间，确保任意时刻可在后方二分插入)
		out = prev[:len(prev)-1] + string(base62Digits[lastIdx+1])
	} else {
		out = prev + "1" // 饱和后追加 '1' (非 '0')，开启下一位 60 步线性区间
	}
	if len(out) > maxSortKeyLenBeforeRebalance {
		return "", true
	}
	return out, false
}

// FractionalKeyBetween 计算严格位于 (prev, next) 之间的新 Base62 排序键；
// 当键长超过阈值 56 或并发出现 prev >= next 时返回 ("", true)，调用方必须在内存中定位重排，严禁把空串写入 DB！
func FractionalKeyBetween(prev, next string) (newKey string, needRebalance bool) {
	if prev == "" && next == "" {
		return "V", false // 初始中点 idx=31 ('V')
	}
	if prev != "" && next == "" {
		return stepKeyLinear(prev)
	}
	if prev != "" && next != "" && prev >= next {
		return "", true
	}
	var buf strings.Builder
	nextBounded := (next != "")

	for i := 0; ; i++ {
		p := 0
		if i < len(prev) {
			idx, ok := digitIndex(prev[i])
			if !ok {
				return "", true
			}
			p = idx
		}
		n := 62
		if nextBounded {
			if i >= len(next) {
				return "", true // 违规尾零输入，触发内存定位重排自愈
			}
			idx, ok := digitIndex(next[i])
			if !ok {
				return "", true
			}
			n = idx
		}

		if p == n {
			buf.WriteByte(base62Digits[p])
			continue
		}
		if n-p > 1 {
			mid := (p + n) / 2 // 因 p >= 0 且 n-p >= 2，恒有 1 <= mid <= 61，尾字符必不为 '0'！
			buf.WriteByte(base62Digits[mid])
			break
		}
		buf.WriteByte(base62Digits[p])
		nextBounded = false
	}

	out := buf.String()
	if len(out) > maxSortKeyLenBeforeRebalance {
		return "", true
	}
	return out, false
}

// EqualSpacedKeys 自适应 1 / 3 / 4 字符位宽为 K 条记录生成严格递增且尾字符非 '0' 的等距键
func EqualSpacedKeys(count int) []string {
	keys := make([]string, count)
	if count == 0 {
		return keys
	}
	if count <= 28 {
		step := 62 / (count + 1)
		for i := 0; i < count; i++ {
			val := (i + 1) * step
			if val <= 0 {
				val = 1
			}
			keys[i] = string(base62Digits[val])
		}
		return keys
	}
	width := 3
	totalSpace := 62 * 62 * 62 // 238,328
	if count > 50_000 {
		width = 4
		totalSpace = 62 * 62 * 62 * 62 // 14,776,336
	}
	step := totalSpace / (count + 1)
	if step < 2 {
		step = 2
	}
	for i := 0; i < count; i++ {
		val := (i + 1) * step
		if val%62 == 0 {
			val++ // 严格保持尾字符非 '0' 不变量
		}
		buf := make([]byte, width)
		tmp := val
		for pos := width - 1; pos >= 0; pos-- {
			buf[pos] = base62Digits[tmp%62]
			tmp /= 62
		}
		keys[i] = string(buf)
	}
	return keys
}

// MoveTask 拖拽排序主流程：4 参可见性校验锚点 + needRebalance 时内存切片精确定位一次性重编
func (s *Service) MoveTask(ctx context.Context, rc reqctx.RequestContext, taskID, targetListID, prevTaskID, nextTaskID string) error {
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		task, err := s.repo.GetVisibleTaskForUpdate(txCtx, rc, taskID)
		if err != nil {
			return err
		}
		targetList, err := s.repo.GetVisibleList(txCtx, rc, targetListID)
		if err != nil {
			return err
		}
		if task.Visibility != targetList.Visibility {
			if task.Visibility == "team" && targetList.Visibility == "private" {
				return errs.New(403, "TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN", "TEAM_TASK_CANNOT_BECOME_PRIVATE", "团队共享事项不可转为个人私密", false)
			}
			return errs.New(409, "TKG_TASK_VISIBILITY_MISMATCH", "CROSS_VISIBILITY_MOVE_FORBIDDEN", "私密事项请通过公开至团队操作转移", false)
		}
		// 锚点必须通过 4 参 visibilityGuardSQL 校验且属于 targetListID（他人私密 ID 一律返无差别 404 防盲探）
		prevKey, nextKey, err := s.repo.ResolveVisibleAnchorKeysTx(txCtx, rc, targetList.ID, prevTaskID, nextTaskID)
		if err != nil {
			return err
		}
		nowMs := s.clock.NowMs()
		newHLC := s.hlc.AdvanceAfter(task.HlcTs)
		newKey, needRebal := FractionalKeyBetween(prevKey, nextKey)
		if !needRebal {
			if err := s.repo.UpdateTaskPositionTx(txCtx, rc.TenantID, rc.WorkspaceID, task.ID, targetList.ID, newKey, task.RowRev+1, newHLC, nowMs); err != nil {
				return err
			}
		} else {
			// 严禁把空串 "" 或超长串先写入 DB！锁读当前清单有序 ID 切片（ORDER BY sort_key ASC, id ASC，剔除 task.ID）
			siblingIDs, err := s.repo.ListActiveTaskIDsOrderedTx(txCtx, rc.TenantID, rc.WorkspaceID, targetList.ID, task.ID)
			if err != nil {
				return err
			}
			insertPos := len(siblingIDs)
			if prevTaskID == "" && nextTaskID != "" {
				if idx := slices.Index(siblingIDs, nextTaskID); idx >= 0 {
					insertPos = idx
				} else {
					insertPos = 0
				}
			} else if prevTaskID != "" {
				if idx := slices.Index(siblingIDs, prevTaskID); idx >= 0 {
					insertPos = idx + 1 // C-02 同键 [A, X, Y, B] 下 prev=X, next=Y 精确定位至 idx(X)+1 -> [A, X, Z, Y, B]
				}
			}
			combined := slices.Insert(siblingIDs, insertPos, task.ID)
			newKeys := EqualSpacedKeys(len(combined))
			if err := s.repo.BatchApplyRebalancedKeysTx(txCtx, rc.TenantID, rc.WorkspaceID, targetList.ID, task.ID, combined, newKeys, newHLC, nowMs); err != nil {
				return err
			}
		}
		if task.Visibility == "team" {
			if _, err := s.repo.BumpWorkspaceRevTx(txCtx, rc.TenantID, rc.WorkspaceID); err != nil {
				return err
			}
		}
		return nil
	})
}
```

- **时间与空间复杂度分析**：
  - 常规拖拽移动与线性尾插：仅读取锚点 `sort_key`，字符串计算 `O(L)`（平均 `L <= 4` 字节，耗时 `< 100 ns`），数据库仅执行 **`1` 条主键 `UPDATE`**（私密任务甚至不写 `tkg_workspaces` 行，`O(1)` 磁盘 I/O）；
  - 极端连续同点夹缝插入触发内存定位 Rebalance：仅重编当前单清单活跃任务（通常 `K < 200`），摊还写复杂度仍为 **`O(1)`**。

### 6.3 Bidi 文本清洗、状态流转、检查项 `drive_progress` 联动与序格 `D05` 出站对齐

```go
// internal/service/task/sanitize.go
// sanitizeTextNoBidi 剥离 Unicode Bidi 双向伪装控制符 (U+202A..U+202E, U+2066..U+2069, U+200E, U+200F, U+061C) 及 C0/C1 控制字符
func sanitizeTextNoBidi(raw string, allowNewline bool) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F || r == 0x061C || r == 0xFEFF {
			continue
		}
		if r < 0x20 || (r >= 0x7F && r <= 0x9F) {
			if allowNewline && (r == '\n' || r == '\t') {
				b.WriteRune(r)
			}
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// internal/service/task/progress.go
func ComputeChecklistDrivenProgress(status string, driveByChecklist bool, total, done int, currentPct int) int {
	if status == "done" {
		return 100 // 完成态硬锁 100%，满足 INV-D02-5
	}
	if !driveByChecklist {
		return currentPct
	}
	if total <= 0 {
		return 0
	}
	// 纯整数比例计算，零浮点精度漂移（如 1/3 -> 33, 2/3 -> 66, 3/3 -> 100）
	pct := (done * 100) / total
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func (s *Service) ToggleChecklistItem(ctx context.Context, rc reqctx.RequestContext, taskID, itemID string, checked bool) (*ToggleResult, error) {
	var out *ToggleResult
	var notifyBridgeFlush bool
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		// 1. 行级 4 参可见性校验获取父任务与目标检查项
		task, err := s.repo.GetVisibleTaskForUpdate(txCtx, rc, taskID)
		if err != nil {
			return err
		}
		if task.ArchivedAtMs != nil {
			return errs.New(409, "TKG_TASK_ARCHIVED_IMMUTABLE", "UNARCHIVE_REQUIRED", "已归档事项不可直接修改", false)
		}
		item, err := s.repo.GetVisibleChecklistItem(txCtx, rc, taskID, itemID)
		if err != nil {
			return err
		}
		nowMs := s.clock.NowMs()
		hlcTs := s.hlc.AdvanceAfter(max(task.HlcTs, item.HlcTs))

		// 2. 更新检查项勾选状态（即使父任务关联了序格只读汇总态，本地微步骤依然允许勾选自用）
		if err := s.repo.UpdateChecklistCheckedTx(txCtx, rc, item.ID, checked, hlcTs, nowMs); err != nil {
			return err
		}

		// 3. 在同一写事务内精确统计当前 total / done，彻底消除并发勾选计数漂移
		total, done, err := s.repo.CountTaskChecklistsTx(txCtx, rc.TenantID, task.ID)
		if err != nil {
			return err
		}
		newPct := task.ProgressPct
		if task.RemoteReadonlyState == "none" {
			newPct = ComputeChecklistDrivenProgress(task.Status, task.DriveProgressByChecklist, total, done, task.ProgressPct)
		}
		if newPct != task.ProgressPct {
			task.HlcMap["pg"] = hlcTs
		}
		nextRowRev := task.RowRev + 1
		// 铁律：严禁私密操作递增 tkg_workspaces.rev！仅 visibility == 'team' 时推进空间公开版本号
		if task.Visibility == "team" {
			if _, err := s.repo.BumpWorkspaceRevTx(txCtx, rc.TenantID, rc.WorkspaceID); err != nil {
				return err
			}
		}
		if err := s.repo.UpdateTaskChecklistStatsTx(txCtx, rc.TenantID, task.ID, total, done, newPct, "local_user", nextRowRev, hlcTs, task.HlcMap, nowMs); err != nil {
			return err
		}

		// 4. 仅当父任务关联序格、非远端只读且 progress_pct 实际变化时，调用 D05 MarkOutboundDirtyInTx 标记出站脏位（绝不回写检查项文本）
		if task.HasPhasegridLink && task.RemoteReadonlyState == "none" && newPct != task.ProgressPct {
			if err := s.phasegridBridge.MarkOutboundDirtyInTx(txCtx, rc.TenantID, rc.WorkspaceID, task.ID, []string{"progress_pct"}, "local_user", nowMs); err != nil {
				return err
			}
			notifyBridgeFlush = true
		}
		out = &ToggleResult{Total: total, Done: done, ProgressPct: newPct, AllChecklistsDone: total > 0 && done == total, RowRev: nextRowRev}
		return nil
	})
	if err == nil && notifyBridgeFlush {
		s.phasegridBridge.NotifyOutboundFlush(rc.TenantID, rc.WorkspaceID)
	}
	return out, err
}
```

### 6.4 16 套 SOP 模板实例化与 `todayYMD` 动态相对锚定演示种子（含今日 `15m` 时间块）

为确保任何用户在任意日期首次启动 `taskgrid` 时，打开「今日时间块」与「清单与分诊」四视图均看到**当天 `09:30–16:30` 已排好时间块的饱满日程**（且 100% 零技术自夸黑话）：

```go
// internal/service/task/demo_seed.go
func ComputeLocalYMD(nowMs int64, tzName string, dayOffset int) (ymd int, dayNineAmMs int64) {
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	t := time.UnixMilli(nowMs).In(loc)
	target := time.Date(t.Year(), t.Month(), t.Day()+dayOffset, 9, 0, 0, 0, loc)
	return target.Year()*10000 + int(target.Month())*100 + target.Day(), target.UnixMilli()
}

func (s *Service) EnsureDemoSeedIfEmptyTx(txCtx context.Context, tenantID, workspaceID, demoUserID, tz string, nowMs int64) error {
	count, err := s.repo.CountWorkspaceTasksTx(txCtx, tenantID, workspaceID)
	if err != nil || count > 0 {
		return err // 已有数据绝不重复注入
	}
	todayYMD, today9amMs := ComputeLocalYMD(nowMs, tz, 0)
	tomorrowYMD, tomorrow9amMs := ComputeLocalYMD(nowMs, tz, 1)

	// 演示种子严格覆盖双空间真实职场场景，0 技术自夸黑话：
	demoSpecs := []DemoTaskSeed{
		// 1. 个人私密保险箱任务（visibility = 'private'）
		{
			Key: "priv_call", ListKind: "inbox", Visibility: "private", Status: "todo", Priority: "p2",
			Title: "中午 12:30 电话联系体检中心预约年度复查时段",
			EstimateMin: 15, PlanDayYMD: todayYMD, DueAtMs: ptr(today9amMs + 3*3600*1000 + 1800*1000),
		},
		{
			Key: "priv_ppt", ListKind: "personal", ListName: "个人成长与备忘", Visibility: "private", Status: "doing", Priority: "p1",
			Title: "拆解周五客户方案汇报 PPT 的核心数据论据",
			EstimateMin: 60, PlanDayYMD: todayYMD,
			Checklists: []string{"汇总近三个月续约客户留存率表格", "提炼 2 个典型行业落地案例对比页", "试讲控制在 15 分钟内"},
		},
		// 2. 团队公共分诊收件箱待认领任务（visibility = 'team', status = 'triage'）
		{
			Key: "triage_inv", ListKind: "triage", Visibility: "team", Status: "triage", Priority: "p1",
			Title: "客服群反馈：华南大客户开票抬头变更申请需今日内确认",
			EstimateMin: 30, PlanDayYMD: todayYMD, Tags: []string{"客户支持", "财务协同"},
		},
		{
			Key: "triage_mat", ListKind: "triage", Visibility: "team", Status: "triage", Priority: "p2",
			Title: "补充下周渠道合作伙伴培训会的签到物料与场地指引图",
			EstimateMin: 45, PlanDayYMD: tomorrowYMD, Tags: []string{"市场活动"},
		},
		// 3. 团队共享清单今日重点行动（含今日时间块联动锚点）
		{
			Key: "team_contract", ListKind: "team", ListName: "岁末业务冲刺周", Visibility: "team", Status: "doing", Priority: "p0",
			Title: "复核年度重点合同法务修订条款并回传盖章件",
			EstimateMin: 90, PlanDayYMD: todayYMD, DueAtMs: ptr(today9amMs + 8*3600*1000),
			Tags: []string{"法务", "重点签约"},
			Checklists: []string{"核对付款账期与违约金上限条款", "法务负责人复核签字", "导出定稿 PDF 发送客户商务"},
		},
		{
			Key: "team_faq", ListKind: "team", ListName: "岁末业务冲刺周", Visibility: "team", Status: "todo", Priority: "p1",
			Title: "对齐新版本上线前客服常见问答手册与应急联络表",
			EstimateMin: 45, PlanDayYMD: tomorrowYMD, DueAtMs: ptr(tomorrow9amMs + 7*3600*1000),
			Tags: []string{"上线准备"},
		},
	}
	taskIDByKey, err := s.materializeDemoSpecsTx(txCtx, tenantID, workspaceID, demoUserID, demoSpecs, nowMs)
	if err != nil {
		return err
	}
	// 联动 D03 FocusPlanner 播种今日 09:30–16:30 的 4 个 15m 时间块（tick 38..44, 45..47, 50..51, 56..60），确保首屏今日时间轴饱满鲜活
	demoBlocks := []ports.DemoTimeblockSeed{
		{DayYMD: todayYMD, StartTick: 38, EndTick: 44, BlockKind: "task_exec", Visibility: "team", TaskID: taskIDByKey["team_contract"], Title: "复核年度重点合同法务修订条款并回传盖章件"},
		{DayYMD: todayYMD, StartTick: 45, EndTick: 47, BlockKind: "fixed_event", Visibility: "team", TaskID: "", Title: "周度跨部门产研与运营协同例会"},
		{DayYMD: todayYMD, StartTick: 50, EndTick: 51, BlockKind: "task_exec", Visibility: "private", TaskID: taskIDByKey["priv_call"], Title: "中午 12:30 电话联系体检中心预约年度复查时段"},
		{DayYMD: todayYMD, StartTick: 56, EndTick: 60, BlockKind: "task_exec", Visibility: "private", TaskID: taskIDByKey["priv_ppt"], Title: "拆解周五客户方案汇报 PPT 的核心数据论据"},
	}
	return s.focusPlanner.SeedDemoTimeblocksTx(txCtx, tenantID, workspaceID, demoUserID, demoBlocks, nowMs)
}
```

---

## 7. 权限与安全设计

### 7.1 攻击面逐项防御与硬数值上限表

| 编号 | 攻击面 / 威胁场景 | 硬拦截机制与架构防线 | 强制数值上限 / 门禁常量 |
| :---: | :--- | :--- | :--- |
| **S-01** | **空间 `owner/admin` 越权读取、修改、删除或导出成员 `private` 任务与微步骤** | Repository 全量查询/更新硬绑定 `AND (visibility='team' OR (visibility='private' AND owner_user_id=? AND ?=1))`；不匹配一律返回无差别 `404 TKG_TASK_NOT_FOUND`。 | 管理员对他人 `private` 数据可见行数：`0`。 |
| **S-02** | **跨可见性偷渡、修改清单类型或 Agent 将私密清单另存为团队公开模板** | 所有清单创建后**物理锁死 `kind` 与 `visibility` 不可修改**；`PATCH/move` 强制同可见性；`private -> team` 仅限本人 `user_session` 调 `/publish-to-team`；`POST /templates` 硬锁 `user_session` 且私密转团队模板必传 `confirmPublishFromPrivate: true`。 | `team -> private` 允许转换次数：`0`。 |
| **S-03** | **未获 `private:access` 授权的 API Key / MCP Agent 读写私密收集箱** | 当 `rc.AllowPrivateVault == false` 时，列表查询物理过滤 `private` 记录，指定 `inbox/personal` 清单建单立即拦截返回 `403 TKG_TASK_PRIVATE_VAULT_DENIED`。 | 默认 API Key 私密库访问权：`false (0)`。 |
| **S-04** | **将私密任务指派给其他成员产生“他人不可见却占他人负载”的脏单** | 写入或更新 `visibility='private'` 任务时硬校验 `assignee_user_id` 为空或等于 `owner_user_id` 本人，违反返回 `422 TKG_TASK_PRIVATE_ASSIGNEE_FORBIDDEN`。 | 私密任务可指派外部成员数：`0`。 |
| **S-05** | **篡改序格 `PhaseGrid` 只读汇总任务或已归档项目任务引发双向桥死信** | 当 `has_phasegrid_link == 1 && remote_readonly_state != 'none'` 时，拦截一切 `status` 与 `progress_pct` 写请求返回 `409 TKG_TASK_REMOTE_READONLY`（仅放行本地检查项勾选）。 | 向远端 `isSummary=1` 触发的 Outbox 回写数：`0`。 |
| **S-06** | **通过 `prevTaskId / nextTaskId` 盲探他人私密任务或撑爆 `VARCHAR(64)` 排序键** | REST DTO 不接收原始 `sort_key`；`prev/next` 锚点强制走 4 参 `visibilityGuardSQL` 校验同清单可见性（他人私密锚点统一返 `404`）；`needRebalance` 在内存中精确定位一次性重排，绝不先写空串或超长键入库。 | `sort_key` 触发重平衡阈值：`56` 字符（列宽 `64`）。 |
| **S-07** | **超大 Markdown 备注、无限检查项或高频建单灌库 DoS** | 字段级字节/字符硬校验 + 委托 `D08` `ports.QuotaGuard` 活跃任务与自定义模板配额前置扣检（超限返 `429 TKG_GOV_QUOTA_*`）。 | `title <= 255` 字符；`notes_md <= 32 KiB`；`tags <= 12` 个（单标签 `<= 24` 字符）；每任务检查项 `<= 50` 条；免费云每租户活跃任务 `<= 10,000` 条、自定义模板 `<= 50` 套。 |
| **S-08** | **存储型 XSS、Unicode Bidi 双向伪装与恶意协议链接注入** | `sanitizeTextNoBidi` 剥离全部 Unicode Bidi 控制符（`U+202A..U+202E, U+2066..U+2069, U+200E, U+200F, U+061C`）及控制字符；前端 Markdown 渲染器禁用原生 HTML 并过滤 `javascript: / vbscript: / data:` 协议。 | 允许执行的富文本内嵌脚本与 Bidi 伪装符数：`0`。 |
| **S-09** | **误删个人 `inbox` / 团队 `triage` 系统锚点清单或篡改 16 套系统内置 SOP 模板** | `is_system_anchor = 1` 的清单拒绝删除与归档（`409 TKG_TASK_SYSTEM_LIST_PROTECTED`）；`is_builtin = 1`（或 `tenant_id = tnt_00000000000000000001`）模板拒绝一切修改删除（`403`）。 | 系统内置模板可篡改数：`0`。 |
| **S-10** | **私密任务通过 `tkg_workspaces.rev` 跳号侧信道、审计日志或 WS 广播泄露** | **`visibility == 'private'` 的一切增删改绝不递增 `tkg_workspaces.rev`**（零跳号侧信道）；审计日志抹除私密标题正文；WebSocket 仅单播本人且永不触发团队 Webhook。 | 私密操作引起的公开 `workspace.rev` 增量：`0`。 |

---

## 8. 错误码与故障处理

### 8.1 `TKG_TASK_*` 全量错误码登记表

| 错误码 | HTTP 状态 | `details.reason` 枚举 | 触发条件 | `retryable` / 客户端处理规范 |
| :--- | :---: | :--- | :--- | :--- |
| `TKG_TASK_NOT_FOUND` | `404` | `TASK_NOT_VISIBLE_OR_MISSING` | 任务不存在、跨租户，或属他人/未授权 `private` 私密任务 | `false`；从本地列表移除该条目 |
| `TKG_TASK_LIST_NOT_FOUND` | `404` | `LIST_NOT_VISIBLE_OR_MISSING` | 清单不存在、已归档，或属他人私密清单 | `false`；刷新空间清单导航栏 |
| `TKG_TASK_CHECKLIST_NOT_FOUND` | `404` | `CHECKLIST_ITEM_MISSING` | 检查项不存在、不属于指定 `taskId`，或父任务不可见 | `false`；重新拉取任务详情 |
| `TKG_TASK_TEMPLATE_NOT_FOUND` | `404` | `TEMPLATE_MISSING_OR_ARCHIVED` | SOP 模板不存在或不属于本租户/系统内置库 | `false`；刷新模板市场目录 |
| `TKG_TASK_VALIDATION_FAILED` | `422` | `TITLE_EMPTY_OR_TOO_LONG` · `NOTES_TOO_LARGE` · `INVALID_ENUM_VALUE` · `TOO_MANY_TAGS` | 标题为空或 `>255` 字符、`notes_md > 32KiB`、枚举越界或标签超 `12` 个 | `false`；高亮对应表单输入项提示修正 |
| `TKG_TASK_PRIVATE_VAULT_DENIED` | `403` | `PRIVATE_SCOPE_REQUIRED` · `HUMAN_SESSION_REQUIRED_TO_PUBLISH` | 未授 `private:access` 的密钥操作私密清单，或非人类会话调用 `/publish-to-team` | `false`；提示切换浏览器本人登录操作 |
| `TKG_TASK_VISIBILITY_MISMATCH` | `409` | `CROSS_VISIBILITY_MOVE_FORBIDDEN` · `TARGET_LIST_MUST_BE_TEAM` · `LIST_KIND_OR_VISIBILITY_IMMUTABLE` | 普通移动跨越 `private <-> team` 边界，或尝试在创建后修改清单的 `kind / visibility` | `false`；若需公开私密任务，引导点击「公开至团队」确认按钮 |
| `TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN` | `403` | `TEAM_TASK_CANNOT_BECOME_PRIVATE` | 尝试将已处于团队空间的 `team` 任务降级移入个人 `private` 清单 | `false`；阻断操作并提示团队资产不可转为私密 |
| `TKG_TASK_PRIVATE_ASSIGNEE_FORBIDDEN` | `422` | `PRIVATE_TASK_ASSIGNEE_MUST_BE_OWNER` | 尝试将 `visibility='private'` 的任务指派给本人以外的成员 | `false`；提示需先公开至团队清单才可指派他人 |
| `TKG_TASK_INVALID_TRANSITION` | `409` | `CANCELLED_MUST_REOPEN_TO_TODO_FIRST` · `PRIVATE_OR_LINKED_CANNOT_TRIAGE` | 违反 `§3.3` 任务 6 态合法流转约束矩阵（注：`cancelled -> todo` 合法放行） | `false`；刷新任务最新状态卡片 |
| `TKG_TASK_NOT_IN_TRIAGE` | `409` | `TASK_ALREADY_TRIAGED` | 对 `status != 'triage'` 的任务调用分诊认领/派单接口 | `false`；提示该事项已被其他成员分诊处理，刷新分诊池 |
| `TKG_TASK_REV_CONFLICT` | `409` | `OPTIMISTIC_LOCK_MISMATCH` | 请求携带了 `ifMatchRev`，但与库内当前 `row_rev` 不一致（如多人同时抢单认领） | `false`；拉取最新 `row_rev` 合并展示冲突提示 |
| `TKG_TASK_ARCHIVED_IMMUTABLE` | `409` | `UNARCHIVE_REQUIRED` | 直接编辑或勾选已归档（`archived_at_ms IS NOT NULL`）的任务 | `false`；提示先恢复归档任务 |
| `TKG_TASK_REMOTE_READONLY` | `409` | `PHASEGRID_SUMMARY_READONLY` · `PHASEGRID_PROJECT_READONLY` | 任务关联的序格节点已变为父级汇总节点或远端项目已归档结项 | `false`；界面显示「序格只读锁定」徽章，引导跳转序格查看 |
| `TKG_TASK_LINKED_DELETE_PROTECTED` | `409` | `UNLINK_PHASEGRID_BEFORE_DELETE` | 直接物理删除仍处于活跃双向同步中的序格映射任务 | `false`；提示先解除序格关联或仅做完成闭环 |
| `TKG_TASK_SYSTEM_LIST_PROTECTED` | `409` | `ANCHOR_INBOX_OR_TRIAGE_IMMUTABLE` | 尝试删除、归档或更改系统锚点清单（个人 `inbox` / 团队 `triage`）的类型 | `false`；系统锚点清单常驻不可删除 |
| `TKG_TASK_LIST_NOT_EMPTY` | `409` | `ACTIVE_TASKS_REMAIN_IN_LIST` | 删除自定义清单时其下仍有未归档活跃任务且未指定 `migrateToListId` | `false`；提示选择目标迁移清单或先一并归档任务 |
| `TKG_TASK_BUILTIN_TEMPLATE_IMMUTABLE` | `403` | `SYSTEM_TEMPLATE_READONLY` | 尝试修改或删除 `is_builtin = 1` 的 16 套内置 SOP 模板 | `false`；引导基于内置模板实例化或另存为空间自定义模板 |
| `TKG_TASK_CHECKLIST_LIMIT_EXCEEDED` | `422` | `MAX_50_CHECKLISTS_PER_TASK` | 单条任务下的微步检查项达到 `50` 条结构上限后继续新增 | `false`；提示拆分为独立行动任务或升级至序格立项 |
| `TKG_TASK_TEMPLATE_PUBLISH_CONFIRM_REQUIRED` | `409` | `CONFIRM_PRIVATE_SOURCE_TO_TEAM_TEMPLATE` | 将 `visibility='private'` 的个人清单另存为 `targetScope='team'` 团队模板时未显式传 `confirmPublishFromPrivate: true` | `false`；弹出隐私公开提示框经本人确认后重发 |

> **跨模块配额错误码对齐说明**：租户级/空间级活跃未归档任务超 `10,000` 条、自定义 SOP 模板超 `50` 套、空间清单超上限等配额拦截，统一委托 `D08` `ports.QuotaGuard` 原样返回 **`HTTP 429` `TKG_GOV_QUOTA_TASKS_EXCEEDED` / `TKG_GOV_QUOTA_TEMPLATES_EXCEEDED` / `TKG_GOV_QUOTA_LISTS_EXCEEDED`**（附 `X-TaskGrid-Quota-Remaining: 0`），`D02` 不重复发明第二套 `TKG_TASK_QUOTA_*` 错误码。

### 8.2 异常回滚与跨模块降级策略

1. **快录语法降级永不丢单**：`POST .../tasks` 传入 `quickInput` 调用 `D03` `sched.QuickParse` 时，即便用户输入包含无法识别的生僻口语或超长片段，词法器保证无异常崩溃并将未匹配原文经 `sanitizeTextNoBidi` 清洗后安全保留为 `title`（截断或提示超 `255` 字符），绝不因日期识别歧义导致用户敲击回车建单丢失。
2. **SOP 模板批量实例化原子回滚**：实例化含 `N` 条任务与 `M` 条检查项的 SOP 模板全程包裹在单一 `db.RunInTx` 中，并在入库前一次性向 `D08` `QuotaGuard` 申请 `N` 个活跃任务配额；若剩余配额不足 `N`，立即在写库前整体拒绝返回 **`429 TKG_GOV_QUOTA_TASKS_EXCEEDED`**，零半成品脏清单残留。

---

## 9. 性能目标、容量预算与可观测性

### 9.1 核心操作延迟与容量预算

| 指标维度 | P50 目标 | P95 目标 | P99 硬门禁 | 资源与存储容量预算 |
| :--- | :---: | :---: | :---: | :--- |
| **单条任务创建 / 状态流转点写** | `0.20 ms` | `0.55 ms` | **`< 1.20 ms`** | 单次主键写入（`team` 任务递增空间 `rev`；`private` 任务零空间行锁争用）。 |
| **快录 `quickInput` 解析 + 落库端到端** | `0.25 ms` | `0.65 ms` | **`< 1.50 ms`** | 含 `D03` `QuickParse (< 25 μs)` + 事务提交。 |
| **Base62 拖拽移动（零重排常态）** | `0.18 ms` | `0.40 ms` | **`< 0.80 ms`** | 仅更新被拖拽单行 `sort_key`，`0` 兄弟行写入。 |
| **极端同点插入触发 200 任务局部 Rebalance** | `1.20 ms` | `2.80 ms` | **`< 5.00 ms`** | 连续同点插入 `>54` 次才触发一次，摊还开销可忽略。 |
| **单空间 `2,000` 活跃任务列式读取扫描** | `1.80 ms` | `4.20 ms` | **`< 7.00 ms`** | 走覆盖前缀索引 `idx_tkg_tasks_ws_vis_list_sort`，供 `D04` 压出 `<= 25 KB` Gzip 快照。 |
| **SOP 模板（6 任务 + 20 检查项）一键实例化** | `0.90 ms` | `2.50 ms` | **`< 5.00 ms`** | 单事务预编译批量 `INSERT`。 |
| **16 套内置 SOP 模板嵌入二进制体积** | — | — | **`< 28 KiB`** | 紧凑 JSON 内嵌于二进制，占 `19.0 MiB` 总预算 `< 0.15%`。 |

### 9.2 可观测性指标清单

- `tkg_task_created_total{mode="structured|quick_input|template|ai_proposal", visibility="private|team"}`
- `tkg_task_triage_action_total{action="claim|assign|reject"}`
- `tkg_task_completed_total{has_phasegrid_link="true|false"}`
- `tkg_task_sort_rebalance_total`（监控 Base62 局部重平衡触发频率）
- `tkg_template_instantiated_total{slug, is_builtin="true|false"}`

---

## 10. 测试要点与验收用例矩阵

### 10.1 功能验收用例（`T-01 ~ T-10`）

| 用例编号 | 测试场景 | 输入与前置条件 | 期望自动化断言结果 |
| :---: | :--- | :--- | :--- |
| **T-01** | 工作空间创建自动播种双空间锚点清单 | 新建 `kind="team"` 工作空间并添加第 2 名成员 U2 | 空间创建事务内自动生成创建者 `inbox`（`private, is_system_anchor=1`）与空间 `triage`（`team, is_system_anchor=1`）；U2 首次进入自动懒初始化其专属 `inbox`，主键前缀均为 `lst_`。 |
| **T-02** | 双语快录 `quickInput` 一行创建结构化待办 | `POST .../tasks` 传 `quickInput: "周五16:00提交月度经营复盘表 ~60m !P1 #财务"` | 返回 `201`，任务 ID 匹配 `^tki_[0-9a-hjkmnp-tv-z]{20}$`，`priority=="p1"`, `estimateMin==60`, `dueHasTime==true`, `tags==["财务"]`。 |
| **T-03** | 团队公共收件箱 `triage` 认领、派单与驳回闭环 | 在 `triage` 清单建 3 条待分诊任务，依次执行 `claim`、`assign (给 U2)`、`reject` | `claim` 后任务迁入目标 `team` 清单、`assignee==本人`、`status=="doing"`；`assign` 后 `assignee==U2`、`status=="todo"`；`reject` 后 `status=="cancelled"`。 |
| **T-04** | 任务 6 态全路径转换、`cancelled -> todo` 重开与 `done` 联动往返 | `todo -> doing -> blocked -> done -> cancelled -> todo`（含序格关联任务） | 转 `done` 时 `completed_at_ms > 0`、`progress_pct == 100`；`cancelled -> todo` 合法重开（若关联序格则正常触发 `MarkOutboundDirtyInTx`），11 短键 `hlc_map_json` 水位严格单调递增。 |
| **T-05** | 扁平检查项勾选按整数比例驱动父任务进度 | 新建任务开启 `driveProgressByChecklist=true`，添加 3 条检查项（`chk_...`）依次勾选 1、2、3 条再删 1 条 | 勾选 1 条 `progressPct == 33`；2 条 `== 66`；3 条 `== 100` 且 `allChecklistsDone == true`（父任务 `status` 仍保持 `todo/doing` 不误关单）；删全部检查项归 `0`。 |
| **T-06** | Base62 尾插线性步进 `stepKeyLinear` 与任意夹缝移动 | 连续尾插 15 条任务验证键长，再执行：C 移至 A 前、B 移至 C 与 A 之间 | 连续 15 次尾插键长恒保持 `1` 字符（`"V".."j"`）；夹缝移动仅改 1 行 `sort_key`，SQLite 与 MySQL `utf8mb4_bin` 下 `ORDER BY sort_key ASC` 严格一致。 |
| **T-07** | 私密操作零 `workspace.rev` 跳号与本人显式公开（`publish-to-team`） | 用户 U1 连续新建/编辑/勾选私密任务 5 次，检查 `tkg_workspaces.rev`；再调用 `POST .../publish-to-team` | 5 次私密写操作期间 `tkg_workspaces.rev` **增量严格 `== 0`**（仅 `row_rev` 自增）；调用 `publish-to-team` 后任务与检查项原子刷为 `"team"` 且 `tkg_workspaces.rev` 精确 `+1`。 |
| **T-08** | 16 套内置本土 SOP 模板逐一实例化全回归 | 遍历 `tpl_00000000000000000001` ~ `tpl_00000000000000000016` 调用 `/instantiate`（`anchorDayYmd=20261214`） | 16 套模板 100% 实例化成功，生成的清单、任务（`tki_`）、检查项（`chk_`）数量及相对 `planDayYmd` 偏移全部精确匹配模板定义，`usage_count` 递增。 |
| **T-09** | `todayYMD` 动态相对锚定演示种子与今日 `15m` 时间块联动验证 | 注入模拟时钟 `2026-12-11` 与 `2029-05-20` 分别在空库执行 `EnsureDemoSeedIfEmptyTx` | 生成的今日演示任务 `plan_day_ymd` 与 4 个演示 `15m` 时间块（`09:30–16:30` `tick 38..60`）分别精确落在 `20261211` 与 `20290520`；非空库再次调用零重复插入。 |
| **T-10** | 共享清单升级导出 `序格 PhaseGrid` 立项数据包（`NG-1`） | 对含 8 条任务的团队共享清单调 `POST .../lists/{id}/phasegrid-export-pack` | 返回 `200` 标准序格项目导入结构（仅含该团队清单 `visibility=='team'` 任务，0 私密任务混入）。 |

### 10.2 安全与越权对抗用例（`X-01 ~ X-08`）

| 用例编号 | 攻击向量模拟 | 恶意输入构造 | 期望安全拦截断言 |
| :---: | :--- | :--- | :--- |
| **X-01** | 空间最高权限 `owner` 刺探/盲探锚点/离职交接成员 `private` 资产 | 成员 U2 在其 `inbox` 建 `tki_priv`；`owner` U1 直查/修改/删除 `tki_priv`、或在 `/move` 中将 `prevTaskId` 设为 `tki_priv`、并执行 `ReassignTeamAssetsTx(U2 -> U1)` | 直查/修改/删除与 `prevTaskId` 锚点探测 **100% 返回无差别 `404 TKG_TASK_NOT_FOUND`**；`ReassignTeamAssetsTx` 仅移交 U2 的 `team` 清单/任务/检查项（刷新 `hlc_map_json["as"]`），`tki_priv` 零改动且私密表零计数查询。 |
| **X-02** | 未授 `private:access` 的 API Key 操作私密库或调 `/publish-to-team` / `POST /templates` | 使用默认 `allow_private_vault=0` 的 `tkg_key_...` 调 `GET .../tasks`、向 `inbox` 建单、调 `/publish-to-team` 及 `POST .../templates` | `GET` 列表返回 `0` 条 `private` 任务；向 `inbox` 建单、调 `/publish-to-team` 与非人类会话创建模板均返回 `403 TKG_TASK_PRIVATE_VAULT_DENIED`。 |
| **X-03** | 跨可见性偷渡、篡改清单 `kind/visibility` 或未确认将私密清单存为团队模板 | 用 `PATCH/move` 跨可见性移任务；`PATCH .../lists/{id}` 改 `visibility`；`team` 任务移入 `personal`；不带 `confirmPublishFromPrivate` 将私密清单存团队模板 | 跨界移动与改清单 `kind/visibility` 返 `409 TKG_TASK_VISIBILITY_MISMATCH`；团队转私密返 `403 TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN`；未确认公开模板返 `409 TKG_TASK_TEMPLATE_PUBLISH_CONFIRM_REQUIRED`。 |
| **X-04** | 将私密任务指派给团队其他成员 | 创建或 `PATCH` `visibility="private"` 任务时传入 `assigneeUserId: usr_other` | 硬拦截返回 `422 TKG_TASK_PRIVATE_ASSIGNEE_FORBIDDEN`。 |
| **X-05** | 篡改序格远端只读任务（`remote_summary_readonly`）状态与进度 vs 本地勾选微步 | 将任务置为 `has_phasegrid_link=1, remote_readonly_state='remote_summary_readonly'`，调 `PATCH` 改 `status='done'`；再调 `PATCH .../checklists/{chk}` 勾选微步 | 改父任务 `status/progressPct` 被硬拦截返 `409 TKG_TASK_REMOTE_READONLY`；勾选本地微步成功返回 `200`，但父任务 `progressPct` 保持原值且 `MarkOutboundDirtyInTx` 调用次数 `== 0`。 |
| **X-06** | 尝试删除系统锚点 `inbox / triage` 清单或篡改 16 套系统内置 SOP 模板 | 调用 `DELETE .../lists/{inboxId}` 与篡改 `tpl_00000000000000000001` | 删锚点清单返 `409 TKG_TASK_SYSTEM_LIST_PROTECTED`；改内置模板返 `403 TKG_TASK_BUILTIN_TEMPLATE_IMMUTABLE`。 |
| **X-07** | 16 套 SOP 模板与演示种子“零底层自夸技术黑话”全量正则门禁（对齐 `D07`） | 对全部 16 套内置模板 JSON 与 `demo_seed.go` 运行全量黑话正则扫描：`DFA\|位图\|亚毫秒\|零\s*Chrome\|HLC\|ULID\|Crockford\|双擎\|SSRF\|防回环\|纯\s*Go\|<\s*1(\.2)?\s*ms\|<\s*25\s*[μu]s\|64-bit\|L2/L3\|\(R[1-8]\)\|OWASP\|safenet\|3-Way\s*Merge\|数学不变量` | 正则命中总数 **`== 0`**（严格满足红线 `R8`）。 |
| **X-08** | 超限载荷与 Unicode Bidi 双向伪装攻击（`\u202e`、`32KiB+1` 备注、第 `51` 条检查项、取消态直跳完成） | 提交含 `\u202e` 的 `title/blockedReason`、`33,000` 字节 `notesMd`、第 `51` 条检查项、以及对 `cancelled` 任务直发 `status="done"` | `\u202e` 被 `sanitizeTextNoBidi` 100% 剥离；后三项分别精确拦截返回 `422 TKG_TASK_VALIDATION_FAILED`、`422 TKG_TASK_CHECKLIST_LIMIT_EXCEEDED`、`409 TKG_TASK_INVALID_TRANSITION`。 |

### 10.3 并发与极端边界用例（`C-01 ~ C-06`）

| 用例编号 | 并发 / 极端场景 | 压测参数与对抗条件 | 期望收敛断言 |
| :---: | :--- | :--- | :--- |
| **C-01** | 同一位置连续 `80` 次极限头插触发内存定位局部 Rebalance | 在含 50 条任务的清单头部连续 80 次执行 `prevTaskId="", nextTaskId=currentHead` 插入 | 键长超过 `56` 字符时绝不把空串或超长键写入 DB，同事务在内存切片定位并用自适应 `EqualSpacedKeys` 一次性批量更新，所有 `sort_key` 长度 `<= 64` 且尾字符非 `'0'`，130 条任务逆序严格等于插入序。 |
| **C-02** | 多客户端并发拖拽不同任务插入同一间隙后的同键精确定位自愈 | 两个协程同时读取 `(prev=A, next=B)` 并发把 X 与 Y 拖入 A、B 之间（同键按 `id` 排为 `[A, X, Y, B]`）；随后把 Z 拖入 `prevTaskId=X, nextTaskId=Y` | `FractionalKeyBetween` 返回 `needRebalance=true`，`MoveTask` 在内存切片按 `idx(X)+1` 精确插入 Z 后一次性生成等距键重排，最终数据库查询顺序 **100% 严格等于 `[A, X, Z, Y, B]`**。 |
| **C-03** | 同一任务下 `20` 个检查项被 20 个并发请求同时勾选 | 父任务含 20 条未勾检查项，20 个协程同时对各自 `itemId` 发起 `PATCH {isChecked: true}` | 全部 20 个请求返回 `200`，最终父任务 `checklist_total == 20`、`checklist_done == 20`、`progress_pct == 100`，零丢失更新、零 `SQLITE_BUSY`。 |
| **C-04** | 团队分诊池 `10` 人并发抢单认领同一条 `triage` 任务 | 10 名成员同时携带 `ifMatchRev: 1` 调用 `POST .../tasks/{triageTaskId}/triage {mode: "claim"}` | 精确 **`1` 人成功返回 `200`**（成为唯一 `assignee` 且 `row_rev` 升为 `2`），其余 **`9` 人全部收到 `409`（`TKG_TASK_REV_CONFLICT` 或 `TKG_TASK_NOT_IN_TRIAGE`）**。 |
| **C-05** | 并发实例化 SOP 模板撞击租户 `max_active_tasks=10000` 配额上限 | 租户当前已有 `9,997` 条活跃任务，5 个协程同时实例化含 `6` 条任务的 SOP 模板 | 5 个请求全部被 `D08` `QuotaGuard` 原子拒绝返回 **`429 TKG_GOV_QUOTA_TASKS_EXCEEDED`**，数据库活跃任务数严格维持 `9,997`（零越界突破、零半套清单残留）。 |
| **C-06** | 级联删除含 50 条检查项的任务与双擎外键索引性能校验 | 在 SQLite（`foreign_keys=ON`）与 MySQL 8.0 下物理清理测试空间及任务，通过 `EXPLAIN QUERY PLAN` 检查级联删除执行计划 | `idx_tkg_checklists_task_fk` 等单列左前缀外键索引 100% 命中（零全表扫描），级联清理后 `tkg_checklists` 孤儿行数 `== 0`。 |

---

## 11. 缺口收口、假设与待定事项（G / Q 追踪表）

### 11.1 已消解的跨文档契约差异（`G1 ~ G7`）

| 编号 | 早期潜在歧义点 | 最终冻结收口裁决 | 对齐文档 |
| :---: | :--- | :--- | :---: |
| **G1** | MySQL 8.0 在带 `ON DELETE SET NULL` 外键的列（如 `tkg_lists.owner_user_id`）上添加 `CHECK` 约束会触发 `ERROR 3823` 建表失败。 | **已彻底规避**。表级 `CHECK` 约束仅引用非外键枚举列 `(kind, visibility)`，将 `visibility='private' => owner_user_id != nil` 由 Service 写入层与查询谓词双重强约束，确保 MySQL 8.0 与 SQLite 100% 零报错建表。 | `《03》§4.2`、`D01` |
| **G2** | 勾选完最后一条微步检查项（`checklist_done == checklist_total`）时，是否应自动把父任务状态改为 `done`？ | **不自动静默关单**。仅将 `progress_pct` 更新为 `100` 并在响应返回 `allChecklistsDone: true`（前端可弹轻量提示一键点完成），防止用户刚建第 1 条微步随手一勾就误将关联的 `序格 PhaseGrid` 正式项目节点直接完工回写。 | `D05`、`D07` |
| **G3** | `tkg_tasks` 与 `D03` `tkg_recurrences`、`D05` `tkg_phasegrid_task_links` 的外键方向如何避免跨模块循环建表依赖？ | 严格对齐《02》§4 ER 图：由下游 `tkg_recurrences.task_id` 与 `tkg_phasegrid_task_links.task_id` 单向持有指向 `tkg_tasks(id)` 的物理外键；`tkg_tasks` 仅保留无物理循环外键的快速筛选投影布尔位 `has_phasegrid_link / remote_is_critical`，支持 `D01 -> D02 -> D03 -> D05` 线性无环迁移。 | `《02》§4`、`D03`、`D05` |
| **G4** | `sort_key` 并发同键或超长触发局部 Rebalance 时，若先把空串 `""` 写入 DB 再按 `ORDER BY sort_key` 重排会导致新拖入元素飞到队首（`C-02` 失序）。 | **已由内存定位重排根治**。`needRebalance == true` 时绝不先写空串或超长键入库，而是在同一写事务内读取有序切片、按 `prevTaskID / nextTaskID` 精确算出内存下标 `insertPos` 插入后一次性用 `EqualSpacedKeys` 批量覆写。 | `D04`、`D07` |
| **G5** | 团队成员能否把一条团队共享任务（`visibility='team'`）拖回自己的私密收集箱（`inbox`）？ | **物理禁止（返回 `403 TKG_TASK_VISIBILITY_DOWNGRADE_FORBIDDEN`）**。若允许 `team -> private`，恶意或粗心员工可将客户商机与团队待办转入私密保险箱使管理员与离职交接彻底失明。 | `《02》R7`、`D08` |
| **G6** | 系统内置 16 套 SOP 模板的 `tenant_id` 填什么才不会违反 `fk_tkg_templates_tenant` 外键？ | 统一归属《03》§4.1 预置的只读系统样板租户 `tnt_00000000000000000001`（在 `D01` 初始迁移脚本中先行插入该系统租户行），100% 满足外键引用完整性。 | `《03》§4.1`、`D01` |
| **G7** | 私密任务的创建/勾选若同样递增 `tkg_workspaces.rev`，是否会向团队其他成员泄露私密操作频率并与 `D04` 团队房间修订号脱节？ | **严禁私密操作递增 `tkg_workspaces.rev`**。仅 `visibility == 'team'`（及 `/publish-to-team`）递增空间 `rev`，私密操作仅自增行级 `tkg_tasks.row_rev`，彻底消除跳号侧信道并与 `D04` `latestTeamRev` 100% 对齐。 | `《03》§4.4`、`D04` |

### 11.2 待验证假设与后续迭代边界（`Q-1 ~ Q-4`）

| 编号 | 待验证事项 / 边界假设 | 验证里程碑与验证方式 | 兜底预案 |
| :---: | :--- | :--- | :--- |
| **Q-1** | 单工作空间在满载 `10,000` 条活跃任务 + `30,000` 条检查项下，`D04` 首次全量工作台列式快照查询与 Gzip 压缩耗时 | **M0 `POC-4` & M2 基准测试**：构造 10,000 条中文任务真实数据集，实测 `idx_tkg_tasks_ws_vis_list_sort` 覆盖索引扫描延迟与载荷体积。 | 默认首屏快照仅加载活跃未归档任务 + 最近 14 天已完成任务，历史已完成任务走游标按需分页加载。 |
| **Q-2** | `quickInput` 快录在团队清单中输入 `@成员昵称` 时的重名消歧策略 | **M1/M3 联调**：前端快录框输入 `@` 弹出成员候选下拉并绑定精确 `@usr_...` 或唯一昵称；若后端遇到同名成员无法唯一匹配，保持 `assignee_user_id = NULL` 并在响应返回 `ambiguousMention: true`。 | 宁可留空待选，绝不误派给错误的同名同事。 |
| **Q-3** | 企业私有化版（`enterprise`）管理员下发全公司强制标准 SOP 模板库并禁止普通成员篡改 | **Enterprise 商业扩展规划**：通过 `workspace_id IS NULL && tenant_id == 当前企业租户` 表达租户级全局模板，仅租户 `owner/admin` 可编辑。 | 当前 `tkg_templates` 表结构已原生预留 `workspace_id NULL DEFAULT NULL`，后续零 Schema 变更即可平滑启用。 |
| **Q-4** | 全文检索 `q` 参数在万级中文任务下的匹配性能 | **M1 实现边界**：单租户活跃任务上限 `10,000` 条下，前缀索引过滤 `(tenant_id, workspace_id)` 后内存/SQL 子串扫描仅数千行（`< 5 ms`），暂不引入重型分词倒排索引或 FTS5（避免 SQLite/MySQL 双擎方言分裂与二进制膨胀）。 | 保持双擎 100% 行为等价与单二进制 `<= 19.0 MiB` 极简优势。 |
