# 05 · 事格 TaskGrid — SaaS 商业模式、Tokeny 积分闭环与多租户架构方案

| 文档属性 | 内容 |
| :--- | :--- |
| **文档编号** | `TKG-DOC-05` |
| **版本号** | `v1.1.0` |
| **状态** | R-P2 五路红队评审收口定稿 |
| **线上目标域名** | `https://taskgrid.tokeny-ai.com`（SSO `clientId`: `taskgrid`，MySQL 逻辑库：`tokeny_taskgrid`） |
| **关联上游** | [01-市场调研](./01-个人与团队任务管理市场调研报告.md) · [02-系统设计](./02-系统设计.md) · [03-技术方案](./03-技术方案.md) · `TOKENY_ECOSYSTEM_WHITEPAPER.md` · `docs/sso-integration.md` |
| **关联下游** | `detail/D01`（SSO 与身份） · `detail/D05`（序格双向桥） · `detail/D06`（AI 积分网关） · `detail/D07`（Tokeny 同构壳层） · `detail/D08`（配额与审计） |

---

## 1. 商业定位：为什么「事格 TaskGrid」是 Tokeny 矩阵的「高频日活留存中枢」？

在 Tokeny 20 个轻服务生态矩阵中，不同产品承担差异化的漏斗角色：
- **简格 VitaGrid / 光格 LumaGrid** 是脉冲式低 CAC 拉新入口；
- **墨格 InkGrid / 绘界 DiagramForge / 序格 PhaseGrid** 是项目期与专业产出期的核心生产力底座；
- **事格 TaskGrid** 则是**让用户每天早 9:00、午 14:00、晚 18:00 必开 5–10 次的全员日活粘合剂（Daily Habit Anchor）**——把原本只在项目立项时登录 `序格 PhaseGrid` 的项目经理，扩展到全团队每一位研发、运营、商务、法务与行政成员的每日桌面常驻标签页，并通过 **4 大日频省时 80% 的 AI 动作** 持续产生高毛利 Tokeny 积分复购，同时与 `序格 PhaseGrid` 形成高客单价企业内网联售方案。

### 1.1 三层商业化价值与收费边界切分

| 层级 | 包含的核心能力 | 边际算力/运维成本 | 定价与变现机制 | 商业闭环角色 |
| :--- | :--- | :---: | :--- | :--- |
| **第一层：永久免费基座**<br/>（击穿滴答 ¥139 / Akiflow \$228 付费墙） | `< 25 μs` 双语自然语言快录、`15m` 日/周时间块排程、`< 1.2 ms` 位图确定性自动排块、国务院法定调休 `RRULE` 循环任务、番茄专注计时、个人私密保险箱 + `≤ 20` 人团队分诊池、**与序格 PhaseGrid 双向数据桥**、**100% 无水印矢量每日手账/周报 PDF & 只读 `.ics` 订阅** | 接近 **¥0**（全确定性算法与纯 Go 矢量直出，零 Chrome） | **¥0 永久免费**（官方云强制登录 `Tokeny 统一账号 SSO`） | 极速拉新 + 沉淀每日高留存活跃会话 + 与序格交叉互导 |
| **第二层：高频 Tokeny AI 积分层**<br/>（破除“纯打字待办 0 耗积分”陷阱） | ① **微信/飞书群聊文本 & 会议白板截图多模态一键榨汁分诊**（自动拆多单、识截止期、配负责人、语义关联序格 WBS 任务）；<br/>② **AI 晨间精力排程 & 突发插单多米诺智能重排**（兼顾认知负荷、序格关键路径与延期委派话术生成）；<br/>③ **防拖延微步破冰拆解（Micro-Stepper）**（将序格粗粒度任务拆为 25m 私密执行步）；<br/>④ **AI 下班日报/站会摘要 + 序格 `D09` 工时草稿自动对账** | 按实际 Token 经 `go-server` 网关线性扣减 | **按次透明消耗 Tokeny 积分**（无强制包月门槛，积分全生态 20 应用通用）：<br/>• 群聊文本提单 / 微步拆解：`~3–8 积分/次`（¥0.05–¥0.15）<br/>• 聊天/白板截图 VLM 提单：`~10–20 积分/次`（¥0.20–¥0.40）<br/>• 晨间重排 / 下班日报+工时对账：`~5–12 积分/次`（¥0.10–¥0.25） | 用户每日触发 2–5 次，月均自然消耗 ¥15–¥45 积分，综合毛利率 **≥ 40%** |
| **第三层：Enterprise 企业私有化版**<br/>（直击企业涉密与离职丢单刚需） | 单二进制内网离线部署、对接企业内网私有大模型（数据不出域）、LDAP/AD/私有企微飞书 SSO、**员工离职团队任务与周期 SOP 一键原子交接（物理剥离私密项）**、跨部门督办饱和度大盘、完全 OEM 白标与 SIEM 实时审计流 | 零官方云成本 | **企业私有化 License：单购 ¥1.98万–¥4.8万/年；「序格 + 事格」双核联售 ¥3.8万–¥8.8万/年** | 高客单价、高续费率 B 端现金牛 |

---

## 2. 单位经济模型与基础设施成本核算（Unit Economics）

### 2.1 承载 10 万累计注册（~1 万 DAU / 峰值 ~1,000 并发）月度新增边际 BOM

严格遵守 `TOKENY_ECOSYSTEM_WHITEPAPER.md` §3.3 “五零”工程铁律（零 Headless Chrome、零异构数据库采购、零独立 CLB、零源站静态带宽浪费、零有状态本地磁盘绑定）：

| 资源项 | 传统开源套件部署（如 Plane / DooTask 托管） | 事格 TaskGrid（Tokeny 五零纯 Go 架构） | 成本压缩依据 |
| :--- | :--- | :--- | :--- |
| **计算节点（ACK ECS）** | 4–6 台 `4C8G` 跑 Node/Python/PHP/Worker（~¥3,200–¥5,000/月） | 2 副本无状态 Go Pod（单 Pod 常驻 `~22–64 MiB`，峰值 `< 256 MiB`），混部于现网 `tokeny-prod` 节点，**边际分摊 ~¥120–¥200/月** | 纯 Go 位图求解 `< 1.2 ms`，无 JVM/Python/Chrome 内存开销 |
| **关系数据库（RDS MySQL 8.0）** | 独立 PostgreSQL/MariaDB + Redis 队列（~¥1,200–¥1,800/月） | 复用现网阿里云 RDS MySQL 8.0 独立逻辑库 `tokeny_taskgrid` + 独立受限账号，**新增实例采购 ¥0** | 30 张精简定长索引表 + 列式紧凑查询 |
| **入口负载均衡（ALB）** | 独立公网 CLB（~¥200–¥350/月） | 复用现网单套共享 ALB + `*.tokeny-ai.com` 泛域名证书，**新增成本 ¥0** | 零独立 LB 浪费 |
| **CDN 与 API 出网带宽** | 富文本/重前端无拆包（~¥600–¥1,200/月） | 静态包走 OSS+CDN 强缓存；工作台 2,000 任务快照 Gzip `≤ 25 KB`、矢量手账 PDF 典型 `~55–80 KB`（门禁 `< 100 KB`），**~¥150–¥280/月** | 零大二进制托管，重排程交互浏览器端实时反馈 |
| **月度总新增固定成本** | **¥5,200 – ¥8,350 / 月** | **¥270 – ¥480 / 月（单 DAU 月基础设施成本 `< ¥0.05`！）** | **基础设施成本降低 94%+** |

### 2.2 盈亏平衡与防黑产刷赠额防线
- **极低盈亏平衡点**：以单服务月新增边际固定成本中位数 **¥380 / 月**、积分综合毛利率 **40%** 测算，仅需全站每月产生 **¥950 积分消费（约 25–30 位活跃付费用户，占 1 万 DAU 的 `0.25%`）** 即可完全覆盖服务器固定成本！
- **反羊毛党防线**：完全委托 `go-server` 现役 `giftBudget`（全局日赠额熔断）与 `signupRisk` 风控，子应用 `taskgrid` 自身绝不额外发放离线无账本算力；所有无需大模型的确定性能力（`< 25 μs` 双语快录、`< 1.2 ms` 位图排块、调休循环、零 Chrome PDF 导出）零算力永久免费，多模态识图提单与 LLM 推理 100% 走用户本人 `tk_...` 密钥实时扣费。

---

## 3. Tokeny 统一账号 SSO、网关密钥托管与 HTTP `402` 充值闭环

严格遵照工作区现行强制规范 `docs/sso-integration.md`（2026-12-08 安全审核版）实现，无需修改 `go-server` 或 `website` 任何代码（仅在 `go-server` `AUTH_SSO_CLIENTS_JSON` 注册 `clientId: "taskgrid"`）：

```mermaid
sequenceDiagram
    participant B as 用户浏览器 (taskgrid.tokeny-ai.com)
    participant TG as 事格后端 (taskgrid RP)
    participant IDP as Tokeny 官网 & go-server (api.tokeny-ai.com)
    participant RDS as RDS MySQL 8.0 (tokeny_taskgrid)

    B->>TG: 1. GET /api/v1/auth/sso/login?next=/workspace
    Note over TG: 生成 32B 随机 state 与站内单斜杠 next，<br/>写入 __Host-tkg_sso_state (HttpOnly; Secure; SameSite=Lax; Max-Age=300)
    TG-->>B: 2. 302 -> https://tokeny-ai.com/auth/sso?client_id=taskgrid&redirect_uri=...&state=...
    B->>IDP: 3. 会员确认点击「授权」 -> POST /api/v1/auth/sso/authorize
    IDP-->>B: 4. 302 -> https://taskgrid.tokeny-ai.com/api/v1/auth/sso/callback?code=<60s单次码>&state=...
    B->>TG: 5. 回调请求（常量时间校验 state，通过后方清除 state Cookie）
    TG->>IDP: 6. [后端背靠背 15s 超时/禁重定向/限 256KiB] POST /api/v1/auth/sso/exchange
    IDP-->>TG: 7. { member: {id, nickname, avatar, mobileMasked}, gateway: {apiKey: "tk_...", keyLast4, gatewayBaseUrl, rechargeUrl} }
    Note over TG: 校验 member.id > 0；校验 gatewayBaseUrl 与 TKG_SSO_SERVER_URL 精确同源（含端口/无 userinfo）；<br/>用 HKDF(TKG_MASTER_KEY, "tkg:tokeny-gw-key:v1") + AES-256-GCM 加密覆盖保存新 tk_...
    TG->>RDS: 8. Upsert tkg_tenants / tkg_users / tkg_workspaces + 创建 tkg_sessions
    TG-->>B: 9. Set-Cookie: __Host-tkg_session -> 302 跳转安全站内 next (/workspace)
```

### 3.1 安全与计费闭环五条硬约束
1. **零主账号 Token 下放 & 每次登录强制覆盖轮换密钥**：`go-server` 每次 `exchange` 都会按 `(member_id, sso_app:taskgrid)` 撤销旧密钥并签发新 `tk_...`；事格后端必须在每次登录事务中**覆盖更新** `tkg_users.tokeny_api_key_enc`，严禁内存旧缓存跨次滞留，且 `tk_...` 永不出现在任何前端响应、日志或错误信息中。
2. **`gatewayBaseUrl` 同源白名单校验**：仅当兑换返回的 `gatewayBaseUrl` 与配置的 `TKG_SSO_SERVER_URL` `scheme + host` 完全一致时才采用，否则强制回退至 `<TKG_SSO_SERVER_URL>/v1`，防止凭据被诱导发往不可信端点。
3. **合成占位邮箱双重脱敏**：针对无邮箱用户生成的 `tokeny-<id>@sso.tokeny.local` 内部合成标识，后端用户 DTO 序列化与前端 `formatDisplayEmail()` 双重拦截并统一展示为 **`Tokeny 统一账号`**。
4. **HTTP `402` 零吞没原样透传**：调用 `POST /v1/chat/completions` 遇到 `402` / `INSUFFICIENT_BALANCE` 时，事格后端原样返回 HTTP `402`（错误码 `TKG_AI_INSUFFICIENT_CREDITS`，携带 `rechargeUrl: "https://tokeny-ai.com/membership"`），前端顶栏 `<TokenyCreditsPill />` 与右侧 `380px` `.tk-ai-panel` 紧贴模型栏下方立即展开琥珀色充值引导卡（支持一键打开充值页与「已充值，刷新积分」即时恢复），**严禁在云模式下静默退化为本地离线假回答**。
5. **云端同 Tokeny SSO 账号极速联通「序格 PhaseGrid」（零侵入序格代码）**：当同一 Tokeny 会员同时使用 `phasegrid.tokeny-ai.com` 与 `taskgrid.tokeny-ai.com` 时，事格「序格数据联通」向导默认预填官方序格云域名并提供一键跳转序格 API 密钥页快捷入口；用户粘贴最小权限 `phg_key_...`（PM 推荐 `project:read + project:write + task:read + task:write + timesheet:write`，普通成员无需 `project:write`）后，事格自动调用序格 `GET /api/v1/auth/me` 免手抄拉取全部工作空间并在绑定具体项目时按需动态注册项目级 Webhook（无 `project:write` 自动无缝降级 ETag `304` 轮询），加密存入 `tkg_phasegrid_connections`！

---

## 4. 三模运行时开关与 SaaS 去本地残留隔离矩阵

| 控制维度 | `standalone`（开源单机默认） | `cloud`（官方云 `taskgrid.tokeny-ai.com`） | `enterprise`（企业内网私有化） |
| :--- | :--- | :--- | :--- |
| 启动环境变量特征 | `TKG_MODE=standalone` (`SSO_ENABLED=false`) | `TKG_MODE=cloud` (`SSO_ENABLED=true`, `MANAGED_AI_ONLY=true`, `DB_DRIVER=mysql`) | `TKG_MODE=enterprise` |
| 本地密码注册 / 登录接口 | ✅ 开放（或单机免登 `体验用户`） | ❌ **物理关闭（`POST /auth/login|register` 硬返回 `403 TKG_AUTH_LOCAL_DISABLED`）** | 按需开启或走企业内网 LDAP/SSO |
| BYOK 自定义 API Key / BaseURL | ✅ 设置弹窗可配（经 `safenet` 校验） | ❌ **前端 UI 彻底不渲染，后端读写接口硬返回 `403 TKG_AI_BYOK_DISABLED`** | ✅ 仅空间管理员可配企业内网模型网关 |
| 本地 SQLite 路径 / 热备按钮 / `127.0.0.1` 探测 | ✅ 自托管运维可见 | ❌ **前端彻底隐藏，严禁发起任何 `127.0.0.1` 探测请求** | 仅系统运维接口受控开放 |
| 宣传页页脚与 `402` 引导弹窗 | 开源仓库说明 | 严格渲染 Tokeny 深色 4 列矩阵页脚，**严禁出现 `Apache-2.0 (No-SaaS)` 冲突角标，严禁在 402 卡片出现“部署开源自托管版”导流** | 支持企业白标页脚 |
| 序格连接器目标地址策略 | 封禁云元数据 IP，支持 `--allow-phasegrid-hosts` 放行本机 `:8092` | **强制 `https://` + `[443, 8443]` 公网单播校验**（默认直连 `https://phasegrid.tokeny-ai.com`） | 封禁云元数据 IP，支持白名单放行企业内网序格域名 |
| 浏览器 `localStorage` 命名空间 | `tkg:u:${user.id}:*` | 强制 `tkg:u:${user.id}:*` 隔离草稿、视图偏好与折叠态，退出登录不串号 | 同 `cloud` |

---

## 5. 多租户隔离、配额防刷与统一 UI 壳层合规声明

1. **多租户 + 私密保险箱双层防 IDOR**：
   - 第一层（租户边界）：除 `tkg_job_leases` 进程级租约表外，全量业务表强制含 `tenant_id VARCHAR(32) NOT NULL` 及复合前缀索引 `(tenant_id, ...)`；所有 SQL 必带 `tenant_id = ?`（取自鉴权会话 `rc.TenantID`）。
   - 第二层（私密保险箱边界）：同一团队租户内，`visibility = 'private'` 的个人收件箱、个人清单、私密微步骤与个人时间块强制附加 `owner_user_id = ?` 行级过滤；空间 `owner/admin` 管理视图、团队导出与离职交接仅能操作 `visibility = 'team'` 的业务资产。
2. **官方免费云合理配额基线（防恶意脚本灌库）**：
   - 免费云单租户默认支持：最多 `3` 个工作空间、单团队空间最多 `20` 名协作成员、活跃未归档任务 `10,000` 条、每任务检查项 `50` 条、序格项目绑定连接 `10` 个、出站 Webhook `5` 个、只读 `.ics` 订阅源 `5` 个、AI 多模态识图上传单张截图 `≤ 4 MiB`（内存流式转递网关后立即释放，零持久化存储膨胀）、PDF 导出限频 `30 次/分钟`。
3. **Tokeny SaaS 统一 UI 壳层强制对齐**：
   - 前端界面严格执行 `tokeny-saas-ui-design-system.md` 与 `detail/D07` 契约，原样引入 `tokeny-shell.css`，锁定 `/`（`64px` 顶栏 + 4 列深色页脚）→ `/workspace`（`240px` 左栏 + `56px` 顶栏 + `40px` 底栏）→ `/editor`（`48px` 顶栏 + 单一 `← 工作台` + 右侧停靠 `380px` `Tokeny AI 助手` + `28px` 底栏）及反冗余、去底层黑话十条铁律。
