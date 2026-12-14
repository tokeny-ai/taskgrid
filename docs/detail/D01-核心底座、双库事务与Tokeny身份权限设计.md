# D01 · 事格 TaskGrid — 核心底座、双库事务与 Tokeny 身份权限详细设计

| 文档属性 | 内容 |
| :--- | :--- |
| **文档编号** | `TKG-DETAIL-D01` |
| **版本号** | `v1.1.0` |
| **状态** | Phase 2 R-P2 红队收口冻结基线（可直接按图编码与编写单测） |
| **所属模块短名** | `AUTH`（含底层基础设施平台层 `platform` 与身份权限服务 `service/auth`） |
| **代码包路径** | `internal/platform/{config,db,errs,hlc,id,reqctx,safenet,crypto,ports,ext}` · `internal/service/auth` |
| **唯一归属物理表** | `tkg_schema_migrations`, `tkg_tenants`, `tkg_users`, `tkg_sessions`, `tkg_workspaces`, `tkg_workspace_members`, `tkg_api_keys`, `tkg_confirm_tokens`, `tkg_idempotency_keys`（共 **9 张**） |
| **错误码命名空间** | `TKG_AUTH_*` |
| **暴露内部接口** | `ports.Authenticator`, `ports.ConfirmVerifier`, `ext.IdentityProvider` 及底座原语（`db.DB`, `db.Dialect`, `safenet.Client`, `reqctx.RequestContext`, `crypto.KeyRing`, `id.New`, `hlc.Clock`） |
| **上游依据** | [02-系统设计.md](../02-系统设计.md) `§1 (R1/R4/R7/R8), §3.1–§3.2, §4, §5, §6 (D1/D8/D10)` · [03-技术方案.md](../03-技术方案.md) `§1–§5` · [05-SaaS商业模式与多租户架构方案.md](../05-SaaS商业模式与多租户架构方案.md) `§3–§5` · `docs/sso-integration.md`（2026-12-08 安全审核版） |
| **关联同级文档** | `D02`（双空间任务与私密保险箱消费方） · `D04`（WebSocket 协同房间踢线联动） · `D05`（序格连接器复用 `safenet` 与 `KeyRing`） · `D06`（AI 网关解密读取 `tk_...` 与 `L2` 门禁） · `D07`（前端三模会话与脱敏展示） · `D08`（配额守卫、离职交接与不可变审计链） |

### 版本修订记录

| 版本 | 日期 | 作者 | 修订摘要 |
| :--- | :--- | :--- | :--- |
| `v1.0.0` | 2026-12-11 | 架构组（主笔 1） | 初版冻结：完整定义三模配置 Fail-Closed 校验、SQLite WAL 单写多读池与 MySQL 8.0 `utf8mb4_bin` 双擎 `ContextWithTx` 事务底座、`safenet` 双模防 SSRF 客户端、Tokeny SSO 背靠背兑换与 `tk_...` 轮换加密存储、`__Host-` 前缀 Cookie、Scoped API Key 私密保险箱默认屏蔽、`L3` `ConfirmToken` 原子核销与幂等防泄密缓存。 |
| `v1.1.0` | 2026-12-11 | 架构组（主笔 1） | R-P2 五路红队评审外科手术收口：`tkg_workspaces` 新增 `acl_rev` 支持多副本跨 Pod 250ms 巡检踢线与角色缓存失效；含 `mcp:invoke` 的 API Key 强制绑定单空间；SSO Cookie 前缀启动期静态锁定、`access_denied` 先验 `state` 后清 Cookie、`next` 放行白名单查询参数、补全同源网关/充值 URL 校验代码及登出 `Clear-Site-Data`；升级无状态确定性 HMAC-CSRF；`tkg_idempotency_keys` 主键改为 `(tenant_id, actor_user_id, idempotency_key)` + 120s 僵尸锁 CAS 接管 + `no-store`/凭据正则双物理熔断；补齐 `ComputeConfirmParamsHash` 4 类动作、`purge-private-vault` `L3` 端点及强制事务内核销；`safenet` 补齐 IPv6 保留段与 `RoundTripper` 重验限流；`db.Dialect` 补齐 `LockParentRow` 与防死锁 `LockAndReadAuditHead`；统一 `errs.New` 与 `RevokePrincipal` 签名。 |

### 本文归属的跨文档契约声明（全体 `D02–D08` 强制遵循）

1. **连接池与事务上下文唯一入口**：全仓任何 `internal/service/*` 严禁自行 `sql.Open`；写事务统一通过 `db.DB.RunInTx(ctx, fn)` 自动注入 `db.ContextWithTx(ctx, tx)`，被调子服务（如 `D08` 审计落盘、`D05` Outbox 入队）统一通过 `db.WriteExec(txCtx)` / `db.ReadExec(txCtx)` 无缝复用同一 `*sql.Tx`，严禁混用第二套事务包装签名，严禁在活跃写事务内绕过 `ReadExec` 直调底层只读池以防 SQLite 单写多读锁死。
2. **不可变身份与私密保险箱守卫唯一来源**：`TenantID`、`ActorID`、`Role`、`AllowedScopes` 与 `AllowPrivateVault` 仅由 `D01` 鉴权中间件构造不可变 `reqctx.RequestContext` 注入 `ctx`；任何下游 Handler / Service 严禁信任请求 Query / JSON Body 中的 `tenantId` 或 `ownerUserId` 覆盖鉴权上下文。
3. **出站 HTTP 请求唯一通道**：`D05`（序格双向桥、出站 Webhook、外部只读 ICS 拉取）与 `D06`（`standalone` BYOK 模型网关探测）必须使用 `D01` `safenet.NewClient(cfg)` 构造的受控 `*http.Client`，严禁直接使用 `http.DefaultClient` 或裸 `net.Dialer`；其中 `AllowedHostPorts`（`TKG_PHASEGRID_ALLOW_HOSTS`）**仅允许注入 `D05` 序格双向桥专用客户端实例**，出站 Webhook / ICS / BYOK 客户端强制 `AllowedHostPorts: nil`。
4. **Tokeny 网关密钥服务端封闭边界**：`tkg_users.tokeny_api_key_enc` 仅允许经 `ports.Authenticator.ResolveTokenyGatewayCredential(ctx, tenantID, userID)` 在服务端内存瞬态解密供 `D06` 发起模型网关与余额请求，绝不写入任何 DTO、审计载荷、幂等缓存或日志。

---

## 1. 范围与职责

### 1.1 分阶段交付能力矩阵

| 里程碑 | 核心能力子域 | 交付颗粒度与退出标准 |
| :---: | :--- | :--- |
| **M1（核心底座与身份闭环）** | 三模配置与加密/ID/HLC 原语 | `TKG_MODE=standalone\|cloud\|enterprise` 启动期 Fail-Closed 校验；22 类 24 字符 Crockford-Base32 单调 ULID 生成器；64-bit HLC 混合逻辑时钟；HKDF-SHA256 + AES-256-GCM 密钥环与 Argon2id 哈希器。 |
| **M1（核心底座与身份闭环）** | 双擎存储与迁移框架 | SQLite WAL（写池 `MaxOpenConns=1, _txlock=immediate` + 读池 `MaxOpenConns=4, query_only=1`）与 MySQL 8.0（`utf8mb4_bin`）双擎封装、`tkg_schema_migrations` 校验执行器、`db.Dialect` 最小差异适配接口及 `ContextWithTx` 嵌套复用。 |
| **M1（核心底座与身份闭环）** | `safenet` 双模防 SSRF 底座 | `DialContext` 单次解析 + `netip.Addr.Unmap()` + 直拨已校验字面量 IP + `Dialer.Control` 二次兜底 + 禁代理 + 禁 `3xx` 重定向；`cloud` 锁死 `https` `[443, 8443]`，`standalone` 硬封禁云元数据并支持 `TKG_PHASEGRID_ALLOW_HOSTS`。 |
| **M1（核心底座与身份闭环）** | Tokeny SSO 与本地认证双轨 | `standalone` 免登默认体验账号与本地 Argon2id 多账号；`cfg.Mode == "cloud" \|\| cfg.SSOEnabled` 时物理关闭本地登录注册，实现 `/api/v1/auth/sso/{login,callback}`、启动期静态锁定的 `__Host-` 前缀 Cookie、`gatewayBaseUrl` 同源校验、`tk_...` 每次登录覆盖轮换加密与合成邮箱脱敏。 |
| **M1（核心底座与身份闭环）** | 空间成员、Scoped API Key、L3 确认与幂等 | 工作空间与四角色（`owner\|admin\|member\|viewer`）管理；`tkg_key_...` 签发与吊销（默认 `AllowPrivateVault=false`，含 `mcp:invoke` 强制绑定非空单空间）；`L3` `ConfirmToken` 180s 同事务原子核销与本人私密库物理销毁；`X-Idempotency-Key` 幂等防重放（按 `actor_user_id` 隔离并配双层凭据熔断器）。 |
| **M2（协同联动与治理接缝）** | 实时踢线、配额与审计联动 | 会话注销、成员移出/降权、API Key 吊销时同事务递增 `tkg_workspaces.acl_rev`、本机 `< 5 ms` 调用 `D04` `ports.RoomBroadcaster.RevokePrincipal` 强断连接、跨 Pod 经 `250 ms` 巡检即时同步踢线；空间与成员变更接入 `D08` `ports.QuotaGuard` 与 `ports.AuditLogger`。 |
| **Enterprise（商业扩展）** | 企业内网统一身份接缝 | 通过 `ext.IdentityProvider` 挂载企业内网 OIDC / LDAP / Active Directory / 私有化企微与飞书扫码登录，核心开源仓零商业逻辑耦合。 |

### 1.2 明确的非目标与跨模块职责边界

| 排除能力项 | 排除原因与归属文档 |
| :--- | :--- |
| 默认个人收集箱（`inbox`）、团队分诊箱（`triage`）及 16 套 SOP 模板落表 | 归属 **[D02](./D02-双空间任务领域模型、分诊状态机与SOP模板引擎.md)**；`D01` 创建新空间时在同一事务内回调 `ports.WorkspaceBootstrapHook` 触发 `D02/D03` 初始化默认清单与工作日历。 |
| 法定调休日历（`tkg_calendars`）与 `15m` 时间块求解 | 归属 **D03**；`D01` 仅在 `tkg_workspaces` 存储空间级时区、每日专注容量 `daily_capacity_min` 与默认工作起止刻度 `workday_start_tick / workday_end_tick`。 |
| WebSocket `WorkspaceRoom` 帧路由与离线 HLC 合并器实现 | 归属 **D04**；`D01` 仅提供握手期鉴权函数与权限吊销事件回调。 |
| 序格 `PhaseGrid` 入站 Webhook HMAC 验签与 `phg_key_...` 连接表 | 归属 **D05**；复用 `D01` 提供的 `crypto.VerifyHMACSHA256`、`crypto.KeyRing` 与 `safenet.Client`。 |
| Tokeny 模型网关 `/v1/account/balance` 查询、`402` 透传与 `L2` `tkg_ai_proposals` | 归属 **D06**；`D01` 仅负责 SSO 兑换时安全加密保存 `tk_...` 并校验 `L2` 提案核销端点的 `rc.PrincipalType == "user_session"`。 |
| 多租户月度配额计数器、离职交接单、审计哈希链与后台任务租约锁表 | 归属 **D08**（`tkg_quota_usage`, `tkg_offboarding_transfers`, `tkg_audit_heads`, `tkg_audit_logs`, `tkg_job_leases`）；`D01` 在 `db.Dialect` 提供底层 SQL 方言原子锁原语。 |

---

## 2. 需求追踪（Traceability Matrix）

| 需求 / 契约来源 | 核心约束摘要 | 本文落点章节 |
| :--- | :--- | :--- |
| **《02》R1** | 纯 Go 零 CGO 单二进制 `<= 19.0 MiB`，冷启动完成双擎 schema 校验至 `/readyz` 返回 `200` `P95 < 50 ms`，空载 RSS `< 25 MiB`。 | `§4.1`, `§5.1`, `§6.1`, `§9.1` |
| **《02》R4 / D8** | `modernc.org/sqlite`（单写池 `MaxOpenConns=1, _txlock=immediate, WAL` + 读池 `MaxOpenConns=4, query_only=1`）+ MySQL 8.0（`utf8mb4_bin`）零方言漂移，50 并发 `SQLITE_BUSY == 0`。 | `§4.1`, `§4.2`, `§6.1`, `§10 (C-01)` |
| **《02》R7** | 全量 SQL 强制 `WHERE tenant_id = ?`；`visibility='private'` 强制 `owner_user_id = ?`（`owner/admin` 无豁免）；`safenet` 双模防 SSRF。 | `§4.3`, `§5.2`, `§6.2`, `§6.4`, `§7` |
| **《02》R8** | 0 `@sso.tokeny.local` 裸露；`cloud` 禁本地残留；`L2+` 动作强制 `user_session` 人类核销禁 Agent 自批。 | `§5.1`, `§6.3`, `§6.4`, `§7.2`, `§10 (T-04, X-06)` |
| **《02》§5 / D1 / D10** | `ext.IdentityProvider` 扩展点；22 类 3 字母前缀 ULID（`tnt_/usr_/ses_/wsp_/key_`）；64-bit HLC 混合逻辑时钟底座。 | `§3.1`, `§5.2`, `§6.5` |
| **《03》§2** | 仓内模块依赖硬红线：`internal/platform/*` 零依赖业务层；`internal/service/*` 严禁横向互引，仅经 `ports / ext` 交互。 | `§5.2` |
| **《03》§4.1–§4.5** | 冻结正则、系统保留常量、`__Host-` Cookie 双模命名、双擎列类型铁律、`RequestContext` 10 字段、统一 REST 信封、`L0–L3` 风险分级与幂等禁存明文密钥。 | `§3`, `§4.2`, `§5.1`, `§6.4`, `§7`, `§8` |
| **《03》§5** | `AUTH` 模块唯一归属 9 张物理表与 `TKG_AUTH_*` 错误码命名空间。 | `§3.1`, `§4.2`, `§8.1` |
| **《05》§3.1 & §4** | `cloud` 模式物理关闭本地注册/密码登录（`403 TKG_AUTH_LOCAL_DISABLED`）；每次 SSO 登录覆盖轮换加密存储 `tk_...`；`gatewayBaseUrl` 同源校验。 | `§5.1`, `§6.3`, `§7.1`, `§8.1`, `§10 (X-01..X-03)` |
| **`sso-integration.md` §2–§6** | 2026-12-08 安全规范：32B `state` 存 `__Host-tkg_sso_state`、常量时间校验通过后才清 Cookie、`next` 单斜杠站内校验、背靠背 15s 禁重定向限 256KiB 兑换、回调访问日志禁记查询串。 | `§5.1`, `§6.3`, `§7.2`, `§10 (T-03, X-02)` |

---

## 3. 领域模型与状态机

### 3.1 身份与空间领域模型（ER 图与实体职责）

```mermaid
erDiagram
    TKG_TENANTS ||--o{ TKG_USERS : "owns"
    TKG_TENANTS ||--o{ TKG_WORKSPACES : "owns"
    TKG_TENANTS ||--o{ TKG_SESSIONS : "scopes"
    TKG_TENANTS ||--o{ TKG_API_KEYS : "scopes"
    TKG_TENANTS ||--o{ TKG_CONFIRM_TOKENS : "scopes"
    TKG_TENANTS ||--o{ TKG_IDEMPOTENCY_KEYS : "scopes"

    TKG_USERS ||--o{ TKG_SESSIONS : "authenticates"
    TKG_USERS ||--o{ TKG_WORKSPACE_MEMBERS : "joins"
    TKG_USERS ||--o{ TKG_API_KEYS : "issues"
    TKG_USERS ||--o{ TKG_CONFIRM_TOKENS : "requests_confirm"
    TKG_USERS ||--o{ TKG_IDEMPOTENCY_KEYS : "executes"

    TKG_WORKSPACES ||--o{ TKG_WORKSPACE_MEMBERS : "grants_role"
    TKG_WORKSPACES ||--o{ TKG_API_KEYS : "optionally_restricts"
    TKG_WORKSPACES ||--o{ TKG_CONFIRM_TOKENS : "targets_scope"
```

| 物理表名 | 主键形态 / 前缀 | 聚合层级 | 核心职责与领域不变量 |
| :--- | :---: | :---: | :--- |
| `tkg_schema_migrations` | 自然主键 `version (INT)` | 进程级元数据 | 记录双擎结构迁移版本号、脚本 SHA-256 摘要与应用耗时；启动时若已应用版本的摘要被篡改，立即 Fail-Closed 拒绝启动。 |
| `tkg_tenants` | `tnt_<20位Base32>` | 顶层隔离根 | SaaS 配额、计费与审计链根实体。系统预置免登租户 `tnt_00000000000000000000`（仅 `standalone` 激活）与全局只读样板租户 `tnt_00000000000000000001`。 |
| `tkg_users` | `usr_<20位Base32>` | 租户内主体 | 承载本地 Argon2id 用户、Tokeny SSO 会员（`external_member_id > 0`）或企业 SSO 用户；托管 AES-256-GCM 加密的 `tokeny_api_key_enc`；无邮箱 SSO 用户使用 `email_is_synthetic=1` 标记并在序列化层强制脱敏。 |
| `tkg_sessions` | `ses_<20位Base32>` | 用户会话 | 浏览器 Cookie 会话持久化表；库内仅存 32 字节随机令牌的 SHA-256 `token_hash`；CSRF Token 由 `HMAC-SHA256(HKDF(MasterKey, "tkg:csrf:v1"), sessionID+":"+tokenHash)` 无状态确定性派生（多标签页刷新零写库），支持主动注销、禁用秒级吊销与滑动续期。 |
| `tkg_workspaces` | `wsp_<20位Base32>` | 协作空间容器 | 个人或团队工作空间，维护空间级时区、每日专注容量（`60..960` 分钟）、默认工作起止刻度（`0..96`）、团队业务协同版本号 `rev`（仅 `visibility='team'` 变更递增）及**权限纪元号 `acl_rev`**（成员移出/降权/API Key 吊销时原子 `+1`，驱动跨 Pod `250ms` 踢线与角色缓存失效）。 |
| `tkg_workspace_members` | 复合主键 `(workspace_id, user_id)` | 空间授权关系 | 绑定成员四级角色（`owner \| admin \| member \| viewer`）；**强不变量**：任一未归档工作空间至少保留 `1` 名 `status='active'` 的 `owner`（变更前先执行 `LockParentRow` 锁空间父行防并发写偏斜）。 |
| `tkg_api_keys` | `key_<20位Base32>` | 机器与 MCP 凭据 | 托管 `tkg_key_<32位Base62>` 的 SHA-256 `secret_hash`、可选限定 `workspace_id`（**凡含 `mcp:invoke` 必须绑定非空单一 `workspace_id`**）、权限集合 `scopes_csv` 及私密库开关 `allow_private_vault`（默认 `0`）。 |
| `tkg_confirm_tokens` | 自然主键 `token_hash (VARCHAR(64))` | 高危核销票据 | `L3` 不可逆操作二次确认票据，绑定 `(tenant_id, actor_user_id, workspace_id, action, target_id, params_hash)`，`TTL = 180s`，强制在目标业务同一写事务内单次原子核销防重放与 TOCTOU 调包。 |
| `tkg_idempotency_keys` | 复合主键 `(tenant_id, actor_user_id, idempotency_key)` | 传输防重底座 | `L1` 写接口 `24h` 幂等去重表，主键按 `actor_user_id` 隔离防同租户低权限成员恶意抢占键；内置 `no-store` 头与凭据前缀正则物理扫描双熔断器，杜绝任何一次性明文密钥落盘。 |

### 3.2 核心实体生命周期状态机

#### 3.2.1 Tokeny SSO / 本地浏览器会话状态机

```mermaid
stateDiagram-v2
    [*] --> Anonymous
    Anonymous --> SSOPending : "GET /auth/sso/login (写 __Host-tkg_sso_state)"
    SSOPending --> Anonymous : "state 校验失败 400 (保留原 Cookie) 或 error=access_denied"
    SSOPending --> Active : "callback 常量时间验 state + exchange 成功 + 覆盖加密 tk_ + 签发 __Host-tkg_session"
    Anonymous --> Active : "standalone 模式 POST /auth/login Argon2id 验证通过"
    Active --> Active : "有效请求滑动续期 (距过期 < 50% TTL 时顺延) 或再次 SSO 登录刷新 tk_"
    Active --> Revoked : "POST /auth/logout 或管理员禁用账号 / 密码重置"
    Active --> Expired : "now_ms >= expires_at_ms"
    Revoked --> [*]
    Expired --> [*]
```

#### 3.2.2 Scoped API Key、`L3 ConfirmToken` 与幂等键生命周期状态机

```mermaid
stateDiagram-v2
    state "API Key 生命周期 (tkg_api_keys)" as KeySM {
        [*] --> KeyActive : "POST /auth/api-keys (仅创建响应返回一次明文)"
        KeyActive --> KeyRevoked : "DELETE /auth/api-keys/{id} 或签发者移出空间/禁用"
        KeyActive --> KeyExpired : "expires_at_ms IS NOT NULL 且 now_ms >= expires_at_ms"
    }

    state "L3 确认票据生命周期 (tkg_confirm_tokens)" as CfmSM {
        [*] --> CfmIssued : "POST /auth/confirm-tokens (仅限 user_session, TTL=180s)"
        CfmIssued --> CfmConsumed : "目标 L3 接口单条 UPDATE consumed_at_ms 成功"
        CfmIssued --> CfmExpired : "now_ms > expires_at_ms"
    }

    state "幂等键生命周期 (tkg_idempotency_keys)" as IdempSM {
        [*] --> IdempInFlight : "首次请求原子插入 state=in_progress"
        IdempInFlight --> IdempCompleted : "业务 2xx/4xx 确定性完成且不含明文密钥"
        IdempInFlight --> [*] : "5xx 系统故障或含明文密钥响应 -> 物理删除行释放锁"
        IdempCompleted --> [*] : "now_ms > expires_at_ms 后台租约 GC 清理"
    }
```

### 3.3 状态转换约束矩阵

| 实体 | 当前状态 | 允许操作 / 事件 | 守卫条件（Guard） | 目标状态与副作用 | 违反时 HTTP / 错误码 / `details.reason` |
| :--- | :---: | :--- | :--- | :--- | :--- |
| **SSO 事务** | `SSOPending` | `GET /auth/sso/callback` | 先常量时间比对 `query.state == cookie.state`（通过后才清 Cookie）；若 `error=access_denied` 则安全跳回首页，否则 `exchange` 返回 `member.id > 0` | `Active`；清除 state Cookie；覆盖写入新 `tokeny_api_key_enc`；种 `__Host-tkg_session` | `400` / `TKG_AUTH_SSO_STATE_INVALID` / `STATE_MISMATCH_OR_MISSING`<br/>`401` / `TKG_AUTH_SSO_EXCHANGE_FAILED` / `UPSTREAM_CODE_INVALID` |
| **本地认证** | `Anonymous` | `POST /auth/register` 或 `/auth/login` | `cfg.Mode != "cloud" && !cfg.SSOEnabled` | `Active`；创建 `tkg_sessions` | `403` / `TKG_AUTH_LOCAL_DISABLED` / `CLOUD_OR_SSO_ONLY_MODE` |
| **会话 (`Session`)** | `Active` | 任意受保护 API 调用 | `revoked_at_ms IS NULL && now_ms < expires_at_ms && user.status == 'active'`；全模式校验 `Host` 头，写请求通过 `Origin + X-CSRF-Token` 确定性 HMAC 校验 | `Active`（必要时异步/节流刷新 `last_seen_at_ms`） | `401` / `TKG_AUTH_UNAUTHORIZED` / `SESSION_EXPIRED_OR_REVOKED`<br/>`403` / `TKG_AUTH_CSRF_REJECTED` / `ORIGIN_HOST_OR_TOKEN_MISMATCH` |
| **空间成员** | `active (owner)` | 降权或移出该成员 | 先 `LockParentRow("tkg_workspaces")`；同空间剩余其他 `active` `owner` 数量 `>= 1` | 角色变更或 `status='removed'`；`acl_rev + 1`；本机 `< 5ms` / 跨 Pod `250ms` 强断其 WS 连接 | `409` / `TKG_AUTH_LAST_OWNER_PROTECTED` / `WORKSPACE_REQUIRES_AT_LEAST_ONE_OWNER` |
| **API Key** | `KeyActive` | `POST /auth/api-keys` 签发与 `Bearer` 调用 | 签发时若含 `mcp:invoke` 必须传非空 `workspaceId`；调用时未吊销、未过期、签发人仍 `active`、`EffectivePerm` 含所需 Scope | 正常执行；吊销时若关联空间则 `acl_rev + 1` 并调 `RevokePrincipal` | 签发缺空间返 `422` / `TKG_AUTH_MCP_KEY_REQUIRES_WORKSPACE` / `MCP_SCOPE_MUST_BIND_SINGLE_WORKSPACE`<br/>`401` / `TKG_AUTH_API_KEY_INVALID` · `403` / `TKG_AUTH_INSUFFICIENT_SCOPE` |
| **ConfirmToken** | `CfmIssued` | 携带 `X-TaskGrid-Confirm-Token` 调 `L3` 接口 | 处于活跃写事务 `TxFromContext` 内；`consumed_at_ms IS NULL`、未过期、`(tenant_id, actor_user_id, COALESCE(workspace_id,''), action, target_id, params_hash)` 全匹配 | `CfmConsumed`（`RowsAffected == 1`）；同事务原子完成 `L3` 变更 | 缺头返 `428` / `TKG_AUTH_CONFIRM_REQUIRED` / `CONFIRM_TOKEN_MISSING`<br/>不匹配或重放返 `403` / `TKG_AUTH_CONFIRM_INVALID` / `TOKEN_EXPIRED_CONSUMED_OR_TAMPERED` |
| **幂等键** | `IdempInFlight` | 相同 `(tenant_id, actor_user_id, key)` 并发重入 | `now_ms - created_at_ms <= 120_000`（未超 `120s` 僵尸阈值）且 `request_hash` 一致 | 不重复执行业务，立即拒绝等待客户端退避重试（超 `120s` 则 CAS `DELETE WHERE created_at_ms=?` 接管） | `409` / `TKG_AUTH_IDEMPOTENCY_IN_FLIGHT` / `CONCURRENT_REQUEST_IN_PROGRESS` (`retryable: true`) |
| **幂等键** | `IdempCompleted` | 相同 `(tenant_id, actor_user_id, key)` 再次到达 | `http_method`、`route_pattern`、`request_hash` 全一致且未过期 | 原样回放已落盘 `http_status` 与 `response_body_json`（响应头带 `X-Idempotency-Replayed: true`） | 参数哈希或路由不一致返 `409` / `TKG_AUTH_IDEMPOTENCY_CONFLICT` / `PAYLOAD_OR_ROUTE_MISMATCH` |

---

## 4. 数据与存储设计

### 4.1 双擎连接池拓扑与启动期 PRAGMA / 会话契约

| 维度 | SQLite WAL 引擎（`standalone` / 单机 `enterprise`） | MySQL 8.0 引擎（`cloud` RDS `tokeny_taskgrid` / 集群 `enterprise`） |
| :--- | :--- | :--- |
| **Go 驱动（零 CGO）** | `modernc.org/sqlite`（BSD-3-Clause） | `github.com/go-sql-driver/mysql`（MPL-2.0 原样模块链接） |
| **写连接池 (`writeDB`)** | **`MaxOpenConns=1`, `MaxIdleConns=1`, `ConnMaxLifetime=0`**<br/>每次 `BeginTx` 经 DSN `_txlock=immediate` 立即获取 `RESERVED` 写锁，从根源消除读升级写导致的死锁型 `SQLITE_BUSY`。 | **`MaxOpenConns=32`, `MaxIdleConns=16`, `ConnMaxLifetime=15m`, `ConnMaxIdleTime=5m`** |
| **读连接池 (`readDB`)** | **`MaxOpenConns=4`, `MaxIdleConns=4`, `ConnMaxLifetime=0`**<br/>强制 `PRAGMA query_only = 1`，**严禁**携带 `_txlock=immediate`，允许 4 路快照读与 1 路写事务在 WAL 下完全并行无阻塞。 | 指向同一配置池（或只读副本 DSN），默认 `READ COMMITTED` / `REPEATABLE READ` + `utf8mb4_bin`。 |
| **强制连接初始化参数** | `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=ON`, `busy_timeout=5000`, `temp_store=MEMORY`, `cache_size=-16384`（16 MiB 页缓存） | `charset=utf8mb4&collation=utf8mb4_bin&parseTime=false&multiStatements=false&interpolateParams=false&loc=UTC&timeout=5s&readTimeout=15s&writeTimeout=15s` |
| **启动期自检门禁** | 校验 `PRAGMA foreign_keys` 返回 `1`、`PRAGMA journal_mode` 返回 `wal`（内存 `:memory:` 测试除外）。 | 校验 `SELECT @@character_set_database, @@collation_database` 为 `utf8mb4 / utf8mb4_bin`，且 `@@sql_mode` 含 `STRICT_TRANS_TABLES`。 |

### 4.2 归属 9 张物理表字段级约束总览

所有表严格遵守《03-技术方案》§4.2 双擎铁律：**0 无长度索引 `TEXT` 列、所有可选外键 `NULL DEFAULT NULL` + 表级 `FOREIGN KEY`、所有大文本/JSON 列在 DDL 不写文本默认值、所有布尔列 `TINYINT NOT NULL DEFAULT 0/1 CHECK (col IN (0,1))`、所有时刻列 `BIGINT` `_ms` 毫秒时间戳**。

#### 4.2.1 MySQL 8.0 生产标准 DDL（`ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`）

```sql
-- 1. 结构迁移台账表（技术自然主键例外表 1/8）
CREATE TABLE IF NOT EXISTS tkg_schema_migrations (
    version          INT          NOT NULL,
    name             VARCHAR(128) NOT NULL,
    checksum_sha256  VARCHAR(64)  NOT NULL,
    applied_at_ms    BIGINT       NOT NULL,
    execution_ms     INT          NOT NULL DEFAULT 0,
    PRIMARY KEY (version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 2. 租户顶层隔离表（前缀 tnt_）
CREATE TABLE IF NOT EXISTS tkg_tenants (
    id                  VARCHAR(32)  NOT NULL,
    slug                VARCHAR(64)  NOT NULL,
    display_name        VARCHAR(128) NOT NULL,
    plan_tier           VARCHAR(32)  NOT NULL DEFAULT 'free',
    status              VARCHAR(32)  NOT NULL DEFAULT 'active',
    owner_user_id       VARCHAR(32)  NULL DEFAULT NULL,
    max_workspaces      INT          NOT NULL DEFAULT 3,
    max_members_per_ws  INT          NOT NULL DEFAULT 20,
    max_active_tasks    INT          NOT NULL DEFAULT 10000,
    created_at_ms       BIGINT       NOT NULL,
    updated_at_ms       BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_tkg_tenants_slug (slug),
    KEY idx_tkg_tenants_status (status),
    CONSTRAINT chk_tkg_tenants_plan CHECK (plan_tier IN ('free', 'pro', 'enterprise', 'system')),
    CONSTRAINT chk_tkg_tenants_status CHECK (status IN ('active', 'suspended', 'deleted'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 3. 用户与 Tokeny 凭据托管表（前缀 usr_）
CREATE TABLE IF NOT EXISTS tkg_users (
    id                   VARCHAR(32)  NOT NULL,
    tenant_id            VARCHAR(32)  NOT NULL,
    email                VARCHAR(191) NOT NULL,
    email_is_synthetic   TINYINT      NOT NULL DEFAULT 0,
    display_name         VARCHAR(128) NOT NULL,
    avatar_url           VARCHAR(512) NOT NULL,
    mobile_masked        VARCHAR(32)  NOT NULL,
    password_hash        VARCHAR(255) NOT NULL,
    auth_source          VARCHAR(32)  NOT NULL DEFAULT 'local',
    external_member_id   BIGINT       NULL DEFAULT NULL,
    external_subject     VARCHAR(191) NULL DEFAULT NULL,
    tokeny_api_key_enc   VARCHAR(512) NOT NULL,
    tokeny_key_last4     VARCHAR(8)   NOT NULL,
    tokeny_gateway_url   VARCHAR(255) NOT NULL,
    tokeny_recharge_url  VARCHAR(255) NOT NULL,
    status               VARCHAR(32)  NOT NULL DEFAULT 'active',
    last_login_at_ms     BIGINT       NULL DEFAULT NULL,
    created_at_ms        BIGINT       NOT NULL,
    updated_at_ms        BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_tkg_users_tenant_email (tenant_id, email),
    UNIQUE KEY uk_tkg_users_ext_member (external_member_id),
    UNIQUE KEY uk_tkg_users_tenant_ext_sub (tenant_id, external_subject),
    KEY idx_tkg_users_tenant_status (tenant_id, status),
    CONSTRAINT fk_tkg_users_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT,
    CONSTRAINT chk_tkg_users_syn_email CHECK (email_is_synthetic IN (0, 1)),
    CONSTRAINT chk_tkg_users_source CHECK (auth_source IN ('local', 'tokeny_sso', 'enterprise_sso', 'demo')),
    CONSTRAINT chk_tkg_users_status CHECK (status IN ('active', 'disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 4. 浏览器登录会话表（前缀 ses_；CSRF 由 HKDF+HMAC 无状态确定性派生，零可变列写库）
CREATE TABLE IF NOT EXISTS tkg_sessions (
    id                VARCHAR(32)  NOT NULL,
    tenant_id         VARCHAR(32)  NOT NULL,
    user_id           VARCHAR(32)  NOT NULL,
    token_hash        VARCHAR(64)  NOT NULL,
    auth_method       VARCHAR(32)  NOT NULL,
    client_ip         VARCHAR(64)  NOT NULL,
    user_agent        VARCHAR(255) NOT NULL,
    expires_at_ms     BIGINT       NOT NULL,
    last_seen_at_ms   BIGINT       NOT NULL,
    revoked_at_ms     BIGINT       NULL DEFAULT NULL,
    created_at_ms     BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_tkg_sessions_token_hash (token_hash),
    KEY idx_tkg_sessions_tenant_user (tenant_id, user_id, revoked_at_ms),
    KEY idx_tkg_sessions_user_fk (user_id),
    KEY idx_tkg_sessions_expires (expires_at_ms),
    CONSTRAINT fk_tkg_sessions_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_sessions_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT chk_tkg_sessions_method CHECK (auth_method IN ('local_password', 'tokeny_sso', 'enterprise_sso', 'standalone_demo'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 5. 工作空间表（前缀 wsp_；rev 仅对团队共享变更递增，acl_rev 专供成员/密钥权限吊销跨 Pod 即时踢线）
CREATE TABLE IF NOT EXISTS tkg_workspaces (
    id                  VARCHAR(32)  NOT NULL,
    tenant_id           VARCHAR(32)  NOT NULL,
    slug                VARCHAR(64)  NOT NULL,
    name                VARCHAR(128) NOT NULL,
    kind                VARCHAR(32)  NOT NULL DEFAULT 'personal',
    timezone            VARCHAR(64)  NOT NULL DEFAULT 'Asia/Shanghai',
    daily_capacity_min  INT          NOT NULL DEFAULT 360,
    workday_start_tick  SMALLINT     NOT NULL DEFAULT 36,
    workday_end_tick    SMALLINT     NOT NULL DEFAULT 72,
    rev                 BIGINT       NOT NULL DEFAULT 1,
    acl_rev             BIGINT       NOT NULL DEFAULT 1,
    is_default          TINYINT      NOT NULL DEFAULT 0,
    archived_at_ms      BIGINT       NULL DEFAULT NULL,
    created_by_user_id  VARCHAR(32)  NOT NULL,
    created_at_ms       BIGINT       NOT NULL,
    updated_at_ms       BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_tkg_workspaces_tenant_slug (tenant_id, slug),
    KEY idx_tkg_workspaces_tenant_arch (tenant_id, archived_at_ms),
    KEY idx_tkg_workspaces_creator (created_by_user_id),
    CONSTRAINT fk_tkg_workspaces_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_workspaces_creator FOREIGN KEY (created_by_user_id) REFERENCES tkg_users (id) ON DELETE RESTRICT,
    CONSTRAINT chk_tkg_workspaces_kind CHECK (kind IN ('personal', 'team')),
    CONSTRAINT chk_tkg_workspaces_cap CHECK (daily_capacity_min BETWEEN 60 AND 960),
    CONSTRAINT chk_tkg_workspaces_ticks CHECK (workday_start_tick >= 0 AND workday_start_tick < 96 AND workday_end_tick > workday_start_tick AND workday_end_tick <= 96),
    CONSTRAINT chk_tkg_workspaces_def CHECK (is_default IN (0, 1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 6. 工作空间成员关系表（复合主键例外表 2/8）
CREATE TABLE IF NOT EXISTS tkg_workspace_members (
    workspace_id        VARCHAR(32) NOT NULL,
    user_id             VARCHAR(32) NOT NULL,
    tenant_id           VARCHAR(32) NOT NULL,
    role                VARCHAR(32) NOT NULL,
    status              VARCHAR(32) NOT NULL DEFAULT 'active',
    invited_by_user_id  VARCHAR(32) NULL DEFAULT NULL,
    joined_at_ms        BIGINT      NOT NULL,
    updated_at_ms       BIGINT      NOT NULL,
    PRIMARY KEY (workspace_id, user_id),
    KEY idx_tkg_ws_members_tenant_user (tenant_id, user_id, status),
    KEY idx_tkg_ws_members_tenant_ws_role (tenant_id, workspace_id, role, status),
    KEY idx_tkg_ws_members_inviter (invited_by_user_id),
    CONSTRAINT fk_tkg_ws_members_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_ws_members_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_ws_members_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_ws_members_inviter FOREIGN KEY (invited_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_ws_members_role CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
    CONSTRAINT chk_tkg_ws_members_status CHECK (status IN ('active', 'removed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 7. Scoped API / MCP 密钥表（前缀 key_）
CREATE TABLE IF NOT EXISTS tkg_api_keys (
    id                   VARCHAR(32)  NOT NULL,
    tenant_id            VARCHAR(32)  NOT NULL,
    user_id              VARCHAR(32)  NOT NULL,
    workspace_id         VARCHAR(32)  NULL DEFAULT NULL,
    name                 VARCHAR(128) NOT NULL,
    key_prefix           VARCHAR(16)  NOT NULL,
    secret_hash          VARCHAR(64)  NOT NULL,
    scopes_csv           VARCHAR(512) NOT NULL,
    allow_private_vault  TINYINT      NOT NULL DEFAULT 0,
    expires_at_ms        BIGINT       NULL DEFAULT NULL,
    last_used_at_ms      BIGINT       NULL DEFAULT NULL,
    last_used_ip         VARCHAR(64)  NOT NULL,
    revoked_at_ms        BIGINT       NULL DEFAULT NULL,
    created_at_ms        BIGINT       NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_tkg_api_keys_secret_hash (secret_hash),
    KEY idx_tkg_api_keys_tenant_user (tenant_id, user_id, revoked_at_ms),
    KEY idx_tkg_api_keys_ws (workspace_id),
    CONSTRAINT fk_tkg_api_keys_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_api_keys_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_api_keys_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT chk_tkg_api_keys_priv CHECK (allow_private_vault IN (0, 1))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 8. L3 高危操作二次确认票据表（技术自然主键例外表 3/8）
CREATE TABLE IF NOT EXISTS tkg_confirm_tokens (
    token_hash      VARCHAR(64) NOT NULL,
    tenant_id       VARCHAR(32) NOT NULL,
    actor_user_id   VARCHAR(32) NOT NULL,
    workspace_id    VARCHAR(32) NULL DEFAULT NULL,
    action          VARCHAR(64) NOT NULL,
    target_id       VARCHAR(32) NOT NULL,
    params_hash     VARCHAR(64) NOT NULL,
    expires_at_ms   BIGINT      NOT NULL,
    consumed_at_ms  BIGINT      NULL DEFAULT NULL,
    created_at_ms   BIGINT      NOT NULL,
    PRIMARY KEY (token_hash),
    KEY idx_tkg_confirm_tenant_actor (tenant_id, actor_user_id, expires_at_ms),
    KEY idx_tkg_confirm_ws (workspace_id),
    KEY idx_tkg_confirm_expires (expires_at_ms),
    CONSTRAINT fk_tkg_confirm_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_confirm_actor FOREIGN KEY (actor_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_confirm_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;

-- 9. 传输层幂等去重表（复合主键例外表 4/8：按 actor_user_id 物理隔离防跨用户抢占）
CREATE TABLE IF NOT EXISTS tkg_idempotency_keys (
    tenant_id           VARCHAR(32)  NOT NULL,
    actor_user_id       VARCHAR(32)  NOT NULL,
    idempotency_key     VARCHAR(64)  NOT NULL,
    workspace_id        VARCHAR(32)  NULL DEFAULT NULL,
    http_method         VARCHAR(16)  NOT NULL,
    route_pattern       VARCHAR(128) NOT NULL,
    request_hash        VARCHAR(64)  NOT NULL,
    state               VARCHAR(32)  NOT NULL,
    http_status         INT          NOT NULL DEFAULT 0,
    response_body_json  LONGTEXT     NOT NULL,
    created_at_ms       BIGINT       NOT NULL,
    expires_at_ms       BIGINT       NOT NULL,
    PRIMARY KEY (tenant_id, actor_user_id, idempotency_key),
    KEY idx_tkg_idemp_expires (expires_at_ms),
    KEY idx_tkg_idemp_actor (actor_user_id),
    KEY idx_tkg_idemp_ws (workspace_id),
    CONSTRAINT fk_tkg_idemp_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_idemp_actor FOREIGN KEY (actor_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_idemp_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE SET NULL,
    CONSTRAINT chk_tkg_idemp_state CHECK (state IN ('in_progress', 'completed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
```

#### 4.2.2 SQLite WAL 等价 DDL（100% 语义与约束同构）

```sql
CREATE TABLE IF NOT EXISTS tkg_schema_migrations (
    version          INT          NOT NULL PRIMARY KEY,
    name             VARCHAR(128) NOT NULL,
    checksum_sha256  VARCHAR(64)  NOT NULL,
    applied_at_ms    BIGINT       NOT NULL,
    execution_ms     INT          NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS tkg_tenants (
    id                  VARCHAR(32)  NOT NULL PRIMARY KEY,
    slug                VARCHAR(64)  NOT NULL,
    display_name        VARCHAR(128) NOT NULL,
    plan_tier           VARCHAR(32)  NOT NULL DEFAULT 'free' CHECK (plan_tier IN ('free', 'pro', 'enterprise', 'system')),
    status              VARCHAR(32)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended', 'deleted')),
    owner_user_id       VARCHAR(32)  NULL DEFAULT NULL,
    max_workspaces      INT          NOT NULL DEFAULT 3,
    max_members_per_ws  INT          NOT NULL DEFAULT 20,
    max_active_tasks    INT          NOT NULL DEFAULT 10000,
    created_at_ms       BIGINT       NOT NULL,
    updated_at_ms       BIGINT       NOT NULL,
    CONSTRAINT uk_tkg_tenants_slug UNIQUE (slug)
);
CREATE INDEX IF NOT EXISTS idx_tkg_tenants_status ON tkg_tenants (status);

CREATE TABLE IF NOT EXISTS tkg_users (
    id                   VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id            VARCHAR(32)  NOT NULL,
    email                VARCHAR(191) NOT NULL,
    email_is_synthetic   TINYINT      NOT NULL DEFAULT 0 CHECK (email_is_synthetic IN (0, 1)),
    display_name         VARCHAR(128) NOT NULL,
    avatar_url           VARCHAR(512) NOT NULL,
    mobile_masked        VARCHAR(32)  NOT NULL,
    password_hash        VARCHAR(255) NOT NULL,
    auth_source          VARCHAR(32)  NOT NULL DEFAULT 'local' CHECK (auth_source IN ('local', 'tokeny_sso', 'enterprise_sso', 'demo')),
    external_member_id   BIGINT       NULL DEFAULT NULL,
    external_subject     VARCHAR(191) NULL DEFAULT NULL,
    tokeny_api_key_enc   VARCHAR(512) NOT NULL,
    tokeny_key_last4     VARCHAR(8)   NOT NULL,
    tokeny_gateway_url   VARCHAR(255) NOT NULL,
    tokeny_recharge_url  VARCHAR(255) NOT NULL,
    status               VARCHAR(32)  NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    last_login_at_ms     BIGINT       NULL DEFAULT NULL,
    created_at_ms        BIGINT       NOT NULL,
    updated_at_ms        BIGINT       NOT NULL,
    CONSTRAINT uk_tkg_users_tenant_email UNIQUE (tenant_id, email),
    CONSTRAINT uk_tkg_users_ext_member UNIQUE (external_member_id),
    CONSTRAINT uk_tkg_users_tenant_ext_sub UNIQUE (tenant_id, external_subject),
    CONSTRAINT fk_tkg_users_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT
);
CREATE INDEX IF NOT EXISTS idx_tkg_users_tenant_status ON tkg_users (tenant_id, status);

CREATE TABLE IF NOT EXISTS tkg_sessions (
    id                VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id         VARCHAR(32)  NOT NULL,
    user_id           VARCHAR(32)  NOT NULL,
    token_hash        VARCHAR(64)  NOT NULL,
    auth_method       VARCHAR(32)  NOT NULL CHECK (auth_method IN ('local_password', 'tokeny_sso', 'enterprise_sso', 'standalone_demo')),
    client_ip         VARCHAR(64)  NOT NULL,
    user_agent        VARCHAR(255) NOT NULL,
    expires_at_ms     BIGINT       NOT NULL,
    last_seen_at_ms   BIGINT       NOT NULL,
    revoked_at_ms     BIGINT       NULL DEFAULT NULL,
    created_at_ms     BIGINT       NOT NULL,
    CONSTRAINT uk_tkg_sessions_token_hash UNIQUE (token_hash),
    CONSTRAINT fk_tkg_sessions_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_sessions_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_tkg_sessions_tenant_user ON tkg_sessions (tenant_id, user_id, revoked_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_sessions_user_fk ON tkg_sessions (user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_sessions_expires ON tkg_sessions (expires_at_ms);

CREATE TABLE IF NOT EXISTS tkg_workspaces (
    id                  VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id           VARCHAR(32)  NOT NULL,
    slug                VARCHAR(64)  NOT NULL,
    name                VARCHAR(128) NOT NULL,
    kind                VARCHAR(32)  NOT NULL DEFAULT 'personal' CHECK (kind IN ('personal', 'team')),
    timezone            VARCHAR(64)  NOT NULL DEFAULT 'Asia/Shanghai',
    daily_capacity_min  INT          NOT NULL DEFAULT 360 CHECK (daily_capacity_min BETWEEN 60 AND 960),
    workday_start_tick  SMALLINT     NOT NULL DEFAULT 36,
    workday_end_tick    SMALLINT     NOT NULL DEFAULT 72,
    rev                 BIGINT       NOT NULL DEFAULT 1,
    acl_rev             BIGINT       NOT NULL DEFAULT 1,
    is_default          TINYINT      NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
    archived_at_ms      BIGINT       NULL DEFAULT NULL,
    created_by_user_id  VARCHAR(32)  NOT NULL,
    created_at_ms       BIGINT       NOT NULL,
    updated_at_ms       BIGINT       NOT NULL,
    CONSTRAINT uk_tkg_workspaces_tenant_slug UNIQUE (tenant_id, slug),
    CONSTRAINT fk_tkg_workspaces_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT,
    CONSTRAINT fk_tkg_workspaces_creator FOREIGN KEY (created_by_user_id) REFERENCES tkg_users (id) ON DELETE RESTRICT,
    CONSTRAINT chk_tkg_workspaces_ticks CHECK (workday_start_tick >= 0 AND workday_start_tick < 96 AND workday_end_tick > workday_start_tick AND workday_end_tick <= 96)
);
CREATE INDEX IF NOT EXISTS idx_tkg_workspaces_tenant_arch ON tkg_workspaces (tenant_id, archived_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_workspaces_creator ON tkg_workspaces (created_by_user_id);

CREATE TABLE IF NOT EXISTS tkg_workspace_members (
    workspace_id        VARCHAR(32) NOT NULL,
    user_id             VARCHAR(32) NOT NULL,
    tenant_id           VARCHAR(32) NOT NULL,
    role                VARCHAR(32) NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
    status              VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'removed')),
    invited_by_user_id  VARCHAR(32) NULL DEFAULT NULL,
    joined_at_ms        BIGINT      NOT NULL,
    updated_at_ms       BIGINT      NOT NULL,
    PRIMARY KEY (workspace_id, user_id),
    CONSTRAINT fk_tkg_ws_members_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_ws_members_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_ws_members_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_ws_members_inviter FOREIGN KEY (invited_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_tkg_ws_members_tenant_user ON tkg_workspace_members (tenant_id, user_id, status);
CREATE INDEX IF NOT EXISTS idx_tkg_ws_members_tenant_ws_role ON tkg_workspace_members (tenant_id, workspace_id, role, status);
CREATE INDEX IF NOT EXISTS idx_tkg_ws_members_user_fk ON tkg_workspace_members (user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_ws_members_inviter ON tkg_workspace_members (invited_by_user_id);

CREATE TABLE IF NOT EXISTS tkg_api_keys (
    id                   VARCHAR(32)  NOT NULL PRIMARY KEY,
    tenant_id            VARCHAR(32)  NOT NULL,
    user_id              VARCHAR(32)  NOT NULL,
    workspace_id         VARCHAR(32)  NULL DEFAULT NULL,
    name                 VARCHAR(128) NOT NULL,
    key_prefix           VARCHAR(16)  NOT NULL,
    secret_hash          VARCHAR(64)  NOT NULL,
    scopes_csv           VARCHAR(512) NOT NULL,
    allow_private_vault  TINYINT      NOT NULL DEFAULT 0 CHECK (allow_private_vault IN (0, 1)),
    expires_at_ms        BIGINT       NULL DEFAULT NULL,
    last_used_at_ms      BIGINT       NULL DEFAULT NULL,
    last_used_ip         VARCHAR(64)  NOT NULL,
    revoked_at_ms        BIGINT       NULL DEFAULT NULL,
    created_at_ms        BIGINT       NOT NULL,
    CONSTRAINT uk_tkg_api_keys_secret_hash UNIQUE (secret_hash),
    CONSTRAINT fk_tkg_api_keys_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_api_keys_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_api_keys_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_tkg_api_keys_tenant_user ON tkg_api_keys (tenant_id, user_id, revoked_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_api_keys_user_fk ON tkg_api_keys (user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_api_keys_ws ON tkg_api_keys (workspace_id);

CREATE TABLE IF NOT EXISTS tkg_confirm_tokens (
    token_hash      VARCHAR(64) NOT NULL PRIMARY KEY,
    tenant_id       VARCHAR(32) NOT NULL,
    actor_user_id   VARCHAR(32) NOT NULL,
    workspace_id    VARCHAR(32) NULL DEFAULT NULL,
    action          VARCHAR(64) NOT NULL,
    target_id       VARCHAR(32) NOT NULL,
    params_hash     VARCHAR(64) NOT NULL,
    expires_at_ms   BIGINT      NOT NULL,
    consumed_at_ms  BIGINT      NULL DEFAULT NULL,
    created_at_ms   BIGINT      NOT NULL,
    CONSTRAINT fk_tkg_confirm_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_confirm_actor FOREIGN KEY (actor_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_confirm_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_tkg_confirm_tenant_actor ON tkg_confirm_tokens (tenant_id, actor_user_id, expires_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_confirm_actor_fk ON tkg_confirm_tokens (actor_user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_confirm_ws ON tkg_confirm_tokens (workspace_id);
CREATE INDEX IF NOT EXISTS idx_tkg_confirm_expires ON tkg_confirm_tokens (expires_at_ms);

CREATE TABLE IF NOT EXISTS tkg_idempotency_keys (
    tenant_id           VARCHAR(32)  NOT NULL,
    actor_user_id       VARCHAR(32)  NOT NULL,
    idempotency_key     VARCHAR(64)  NOT NULL,
    workspace_id        VARCHAR(32)  NULL DEFAULT NULL,
    http_method         VARCHAR(16)  NOT NULL,
    route_pattern       VARCHAR(128) NOT NULL,
    request_hash        VARCHAR(64)  NOT NULL,
    state               VARCHAR(32)  NOT NULL CHECK (state IN ('in_progress', 'completed')),
    http_status         INT          NOT NULL DEFAULT 0,
    response_body_json  TEXT         NOT NULL,
    created_at_ms       BIGINT       NOT NULL,
    expires_at_ms       BIGINT       NOT NULL,
    PRIMARY KEY (tenant_id, actor_user_id, idempotency_key),
    CONSTRAINT fk_tkg_idemp_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_idemp_actor FOREIGN KEY (actor_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
    CONSTRAINT fk_tkg_idemp_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_tkg_idemp_expires ON tkg_idempotency_keys (expires_at_ms);
CREATE INDEX IF NOT EXISTS idx_tkg_idemp_actor ON tkg_idempotency_keys (actor_user_id);
CREATE INDEX IF NOT EXISTS idx_tkg_idemp_ws ON tkg_idempotency_keys (workspace_id);
```

### 4.3 内存缓存、密钥静态加密格式与淘汰策略

1. **`tokeny_api_key_enc` 二进制信封序列化规范**：
   - 派生子密钥：`subKey = HKDF-SHA256(ikm = cfg.MasterKeyBytes, salt = []byte("taskgrid-salt-v1"), info = []byte("tkg:tokeny-gw-key:v1"), len = 32)`；
   - AAD（附加认证数据）：`[]byte(tenantID + ":" + userID + ":tokeny_gw")`（防止攻击者将 A 用户行的密文复制到 B 用户行借壳解密扣费！）；
   - 存储格式：`"v1:" + base64.RawURLEncoding.EncodeToString(nonce12 || gcmCiphertextAndTag)`；
   - **零旧密钥滞留铁律**：不设立跨请求的明文 `tk_...` 内存缓存；`ResolveTokenyGatewayCredential` 每次直接按主键读取 `tkg_users` 最新行并内存瞬态解密（主键点查 `< 0.15 ms`，AES-GCM 解密 `< 1 μs`），100% 保证多副本 K8s 下用户重新 SSO 登录后所有 Pod 立即使用新轮换密钥。
2. **会话与成员角色短周期缓存（绑定 `acl_rev` 跨 Pod 即时失效）**：
   - 采用 16 分片有界 LRU（总容量上限 `4,096` 条，单条约 `280 Bytes`，总内存 `< 1.2 MiB`，`TTL = 15s`），缓存项携带读取时的 `workspace.acl_rev`；
   - 本地写入注销、禁用、改密、角色变更或 API Key 吊销时，同事务递增 `tkg_workspaces.acl_rev` 并同步驱逐本机对应分片键；`cloud` 多副本场景下，`D04` `WorkspaceRoom` 的 `250 ms` `acl_rev` 巡检器一旦观测到空间 `acl_rev` 推进，立即广播本 Pod 角色缓存按 `workspace_id` 失效并复核在线连接（敏感写操作及 `L2/L3` 核销强制绕过缓存直查数据库）。
3. **过期票据增量回收策略**：
   - 由后台租约任务 **`auth.ttl_gc`**（经 `D08` `tkg_job_leases` 抢占，周期 `10 分钟`）执行分批小事务删除（每批 `LIMIT 500`，避免大范围间隙锁或阻塞 SQLite 单写池）：清理 `expires_at_ms < now_ms - 3600000` 的 `tkg_sessions`、`tkg_confirm_tokens` 与 `tkg_idempotency_keys`。

---

## 5. 接口与协议设计

### 5.1 REST 外部接口清单与完整载荷契约

| 方法 & 路径 | 风险分级 | 鉴权与前置要求 | 核心语义说明 |
| :--- | :---: | :--- | :--- |
| `GET /healthz` | `L0` | 公开免鉴权 | 进程存活探针，零 I/O 立即返回 `200`。 |
| `GET /readyz` | `L0` | 公开免鉴权 | 就绪探针：校验双擎读写连接池 `PingContext`（`1s` 超时）及 `tkg_schema_migrations` 已达最新编译期版本。 |
| `GET /api/v1/auth/bootstrap` | `L0` | 可选会话 Cookie | 前端首屏启动自举：返回运行模式、SSO 开关、脱敏当前用户、工作空间列表与无状态确定性 `csrfToken`（零写库）。 |
| `GET /api/v1/auth/sso/login` | `L0` | 公开（要求 `SSOEnabled`） | 生成 32B `state` 与白名单过滤 `next` 写入静态锁定的 `__Host-tkg_sso_state`，`302` 跳转 `https://tokeny-ai.com/auth/sso`。 |
| `GET /api/v1/auth/sso/callback` | `L1` | `__Host-tkg_sso_state` | 先常量时间验 `state`（通过后才清 Cookie） -> 处理 `access_denied` 或背靠背 `exchange` -> 覆盖加密 `tk_...` -> 种 `__Host-tkg_session` -> `302` 回站内 `next`。 |
| `POST /api/v1/auth/register` | `L1` | 仅 `!SSOEnabled && mode!="cloud"` | Argon2id 本地注册并自动初始化个人默认空间；**`cfg.Mode == "cloud" \|\| cfg.SSOEnabled` 时硬返 `403 TKG_AUTH_LOCAL_DISABLED`**。 |
| `POST /api/v1/auth/login` | `L1` | 仅 `!SSOEnabled && mode!="cloud"` | 本地账号密码登录；**`cfg.Mode == "cloud" \|\| cfg.SSOEnabled` 时硬返 `403 TKG_AUTH_LOCAL_DISABLED`**。 |
| `POST /api/v1/auth/logout` | `L1` | `user_session` + CSRF | 置 `revoked_at_ms`，下发 `Max-Age=0` 清除会话 Cookie，附 `Clear-Site-Data: "cache", "storage"` 响应头，踢出关联 WS 连接。 |
| `GET /api/v1/workspaces` | `L0` | 会话或 API Key | 列出当前 `ActorID` 在本租户下为 `active` 成员的全部未归档工作空间。 |
| `POST /api/v1/workspaces` | `L1` | `user_session` + CSRF | 新建个人或团队空间（校验租户 `max_workspaces` 配额，联动 `D02/D03` 播种锚点清单与日历）。 |
| `PATCH /api/v1/workspaces/{workspaceId}` | `L1` | `workspace:admin` (`owner/admin`) | 更新空间名称、时区、`dailyCapacityMin`、`workdayStartTick/EndTick`。 |
| `DELETE /api/v1/workspaces/{workspaceId}` | `L3` | `owner` + `user_session` + `ConfirmToken` | 归档/销毁非默认工作空间（同一写事务内原子核销 `action="workspace.delete"` 的 `X-TaskGrid-Confirm-Token`）。 |
| `POST /api/v1/workspaces/{workspaceId}/privacy/purge-private-vault` | `L3` | `user_session` + CSRF + `ConfirmToken` | 物理销毁当前登录用户本人在该空间下的全部 `visibility='private'` 清单、任务、检查项、时间块与专注记录（重播空锚点 `inbox`），绝不触碰任何 `team` 资产（核销 `action="auth.purge_private_vault"`）。 |
| `GET /api/v1/workspaces/{workspaceId}/members` | `L0` | 空间成员 (`viewer+`) | 查询空间成员列表（合成邮箱强制脱敏为 `"Tokeny 统一账号"`）。 |
| `POST /api/v1/workspaces/{workspaceId}/members` | `L1` | `workspace:admin` (`owner/admin`) | 添加同租户成员或邀请加入团队空间（校验 `max_members_per_ws` 配额）。 |
| `PATCH /api/v1/workspaces/{workspaceId}/members/{userId}` | `L1` | `owner`（或 `admin` 改 `member/viewer`） | `LockParentRow` 锁空间父行后调整成员角色，保留至少 1 位 `owner`，`acl_rev + 1` 并调用 `RevokePrincipal` 刷新权限。 |
| `DELETE /api/v1/workspaces/{workspaceId}/members/{userId}` | `L1` | `workspace:admin` 或本人退出 | `LockParentRow` 后将成员置为 `removed`（保留其 `team` 任务），`acl_rev + 1` 并在 `< 5 ms`（跨 Pod `<= 250 ms`）强断其 WS 连接。 |
| `GET /api/v1/auth/api-keys` | `L0` | `user_session` | 列出本人签发的 API Key（仅回显 `keyPrefix`，永不回显明文或哈希）。 |
| `POST /api/v1/auth/api-keys` | `L1` | `user_session` + CSRF（双熔断禁幂等落盘） | 签发 `tkg_key_<32Base62>`；**凡含 `mcp:invoke` 必须指定非空 `workspaceId`（否则返 `422`）**；未显式传 `"private:access"` 时 `allowPrivateVault=false`。 |
| `DELETE /api/v1/auth/api-keys/{keyId}` | `L1` | `user_session` + CSRF | 立即吊销指定密钥，递增关联空间 `acl_rev` 并调用 `RevokePrincipal` 中断活跃 `/mcp` 或 WS 会话。 |
| `POST /api/v1/auth/confirm-tokens` | `L1` | 仅限 `user_session` + CSRF（双熔断禁幂等落盘） | 按 `ComputeConfirmParamsHash` 计算参数哈希，签发 `180s` 一次性 `tkg_cfm_<32Base62>` 确认令牌。 |

#### 5.1.1 关键接口完整 JSON 请求/响应示例

1. **`GET /api/v1/auth/bootstrap`（`cloud` 已登录态，合成邮箱已脱敏，零 `tk_...` 泄露）**：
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
         "avatarUrl": "https://cdn.tokeny-ai.com/avatars/10086.webp",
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
           "aclRev": 3,
           "isDefault": true
         }
       ]
     }
   }
   ```

2. **`POST /api/v1/auth/api-keys`（签发 Scoped API Key，显式演示默认屏蔽私密保险箱）**：
   - 请求：
     ```json
     {
       "name": "Cursor MCP 桌面助手",
       "workspaceId": "wsp_01jex8k9n8v0w2x4y6z8",
       "scopes": ["task:read", "task:write", "sched:write", "mcp:invoke"],
       "expiresInDays": 90
     }
     ```
   - 响应（`HTTP 201 Created`，`Cache-Control: no-store`，中间件检测到 `NoIdempotencyCache` 标记跳过落盘）：
     ```json
     {
       "ok": true,
       "requestId": "req_4b22c19d8e7a0015",
       "data": {
         "id": "key_01jex9p1a3b5c7d9e1f3",
         "name": "Cursor MCP 桌面助手",
         "workspaceId": "wsp_01jex8k9n8v0w2x4y6z8",
         "keyPrefix": "tkg_key_7Kp9",
         "plainTextKey": "tkg_key_7Kp9mQx2vLz8nRw4tYb6cJf1hGd5sAe3",
         "scopes": ["mcp:invoke", "sched:write", "task:read", "task:write"],
         "allowPrivateVault": false,
         "expiresAtMs": 1804928144000,
         "createdAtMs": 1797152144000
       }
     }
     ```

3. **`POST /api/v1/auth/confirm-tokens`（人类会话申领 `L3` 二次确认票据）及 `POST /api/v1/workspaces/{workspaceId}/privacy/purge-private-vault`（物理销毁本人私密库）**：
   - 申领票据请求（支持 `workspace.delete`、`auth.purge_private_vault`、`bridge.delete_connection`、`gov.offboard_transfer` 四类 `L3` 动作）：
     ```json
     {
       "action": "workspace.delete",
       "targetId": "wsp_01jexb22k4m6n8p0q2r4",
       "workspaceId": "wsp_01jexb22k4m6n8p0q2r4",
       "params": {
         "workspaceSlugConfirm": "q4-campaign-team"
       }
     }
     ```
   - 申领票据响应（`HTTP 201 Created`，`Cache-Control: no-store`）：
     ```json
     {
       "ok": true,
       "requestId": "req_55d0a11f93c248ab",
       "data": {
         "confirmToken": "tkg_cfm_3Xm8pLw5qRt9vBn2cZx7kJh4fGd6sAe1",
         "action": "workspace.delete",
         "targetId": "wsp_01jexb22k4m6n8p0q2r4",
         "paramsHash": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
         "expiresAtMs": 1797152324000
       }
     }
     ```
   - 物理销毁本人私密数据请求（携带 `X-TaskGrid-Confirm-Token: tkg_cfm_...`）：
     ```json
     {
       "confirmPhrase": "PURGE-PRIVATE"
     }
     ```
   - 物理销毁本人私密数据响应（`HTTP 200 OK`）：
     ```json
     {
       "ok": true,
       "requestId": "req_7e12c88a04b931ef",
       "data": {
         "purgedPrivateTasks": 24,
         "purgedPrivateLists": 2,
         "purgedPrivateTimeblocks": 19,
         "recreatedInboxListId": "lst_01jexc44p6q8r0s2t4v6"
       }
     }
     ```

### 5.2 内部 Go SPI 与平台底座接口精确签名（`errs / crypto / db / safenet / reqctx / ports / ext`）

```go
// Package errs: internal/platform/errs/errors.go
package errs

type Error struct {
	HTTPStatus int
	Code       string // TKG_<MOD>_<REASON>
	Reason     string // details.reason
	Message    string
	Retryable  bool
	Extra      map[string]any
}

func (e *Error) Error() string
func New(httpStatus int, code, reason, message string, retryable bool) *Error

// Package crypto: internal/platform/crypto/confirm.go
package crypto

// ComputeConfirmParamsHash 为全仓 4 类 L3 高危动作计算防参数调包与防分隔符注入的长度前缀规范化 SHA-256：
// 1. "workspace.delete"         -> canonicalParams: {"workspaceSlugConfirm": slug}
// 2. "auth.purge_private_vault" -> canonicalParams: {"confirmPhrase": "PURGE-PRIVATE"}
// 3. "bridge.delete_connection" -> canonicalParams: {"cleanupMode": mode}
// 4. "gov.offboard_transfer"    -> canonicalParams: {"departingUserId": fromUID, "targetUserId": toUID}
func ComputeConfirmParamsHash(action, workspaceID, targetID string, canonicalParams map[string]string) string

// DeriveSessionCSRFToken 基于会话 ID 与 tokenHash 无状态确定性派生 CSRF 令牌（多标签页刷新零写库）。
func (kr *KeyRing) DeriveSessionCSRFToken(sessionID, tokenHash string) string

// Package reqctx: internal/platform/reqctx/context.go
package reqctx

type RequestContext struct {
	RequestID         string   // req_[0-9a-f]{16}
	TenantID          string   // tnt_... (唯一起源于已验证凭据)
	WorkspaceID       string   // wsp_... (空间路由中间件校验成员资格后注入)
	ActorID           string   // usr_...
	PrincipalType     string   // user_session | api_key | mcp_agent | public_ical | webhook_phasegrid
	Role              string   // owner | admin | member | viewer
	KeyID             string   // key_... (人类会话为空串)
	AllowedScopes     []string // 已与角色权限求交后的有效权限集
	AllowPrivateVault bool     // user_session 默认 true; api_key/mcp_agent 仅在签发含 private:access 时为 true
	ClientIP          string
}

// HasScope 校验当前上下文的有效权限交集是否包含目标 scope。
func (rc RequestContext) HasScope(scope string) bool

// AllowPrivateInt 返回 1 或 0，直接用于绑定 SQL 私密保险箱第四占位符。
func (rc RequestContext) AllowPrivateInt() int

// Package db: internal/platform/db/db.go
package db

import (
	"context"
	"database/sql"
)

type Executor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type Dialect interface {
	Name() string // "sqlite" | "mysql"
	// TryBeginIdempotency 原子抢占幂等键；若存量 in_progress 超过 staleTakeoverMs (120_000ms)，执行 CAS DELETE WHERE created_at_ms=? (RowsAffected==1) 安全接管。
	TryBeginIdempotency(ctx context.Context, exec Executor, rec IdempotencyRecord, staleTakeoverMs int64) (existing *IdempotencyRecord, inserted bool, err error)
	// LockParentRow 在写事务首句排他锁定父聚合根行（如 tkg_workspaces），消除双 Owner 并发互降 C-05 写偏斜（MySQL 执行 SELECT id ... FOR UPDATE，SQLite 依托 _txlock=immediate 校验存在性）。
	LockParentRow(txCtx context.Context, table, tenantID, id string) error
	// LockAndReadAuditHead 供 D08 在写事务末尾串行锁定租户审计链头：先 SELECT ... FOR UPDATE，仅在 sql.ErrNoRows 时用 INSERT ... ON DUPLICATE KEY UPDATE 直接拿 X 锁补创世行，彻底根绝 INSERT IGNORE S->X 锁升级死锁。
	LockAndReadAuditHead(txCtx context.Context, tenantID, genesisHash string, nowMs int64) (lastSeq int64, lastHash string, err error)
	// AcquireJobLease 供 D08 抢占多副本定时任务租约（如 auth.ttl_gc）。
	AcquireJobLease(ctx context.Context, exec Executor, jobName, holderID string, nowMs, leaseDurationMs int64) (acquired bool, err error)
}

type DB struct { /* 封装 writePool, readPool, dialect */ }

func ContextWithTx(ctx context.Context, tx *sql.Tx) context.Context
func TxFromContext(ctx context.Context) (*sql.Tx, bool)
// ReadExec 若 ctx 已处于活跃写事务中，自动切回该 *sql.Tx（防 SQLite 事务内跨池自读不一致/锁等待），否则走并发 readPool。
func (d *DB) ReadExec(ctx context.Context) Executor
// WriteExec 若 ctx 已含 *sql.Tx 则复用，否则返回单写/主库 writePool。
func (d *DB) WriteExec(ctx context.Context) Executor
// RunInTx 全仓唯一写事务入口，支持嵌套事务零死锁复用：若 ctx 已有 *sql.Tx 则直接在同一事务内执行 fn，仅最外层负责 Commit/Rollback。
func (d *DB) RunInTx(ctx context.Context, fn func(txCtx context.Context) error) error

// Package safenet: internal/platform/safenet/client.go
package safenet

import "net/http"

type Mode string // "standalone" | "cloud" | "enterprise"

type Config struct {
	Mode                Mode
	AllowedHostPorts    []string // 仅注入 PhaseGridBridge 专用实例且仅 standalone/enterprise 生效；Webhook/ICS/BYOK 强制传 nil；cloud 模式物理忽略
	TimeoutMs           int      // 默认 10000，SSO 兑换固定 15000
	MaxResponseBodyByte int64    // 默认 2<<20 (2 MiB)，SSO 兑换 256<<10 (256 KiB)
}

func NewClient(cfg Config) (*http.Client, error)
func ValidateAndNormalizeURL(rawURL string, cfg Config) (string, error)

// Package ports: internal/platform/ports/auth.go
package ports

import (
	"context"
	"taskgrid/internal/platform/reqctx"
)

type TokenyGatewayCred struct {
	APIKey         string // tk_... 仅驻留内存栈帧，严禁日志与 JSON 序列化 (json:"-")
	KeyLast4       string
	GatewayBaseURL string // 已通过同源校验的可信网关根路径（如 https://api.tokeny-ai.com/v1）
	RechargeURL    string
}

type Authenticator interface {
	AuthenticateHTTP(ctx context.Context, rawCookieToken, bearerKey, workspaceID, clientIP string, isMCP bool) (reqctx.RequestContext, error)
	VerifyWorkspaceMember(ctx context.Context, tenantID, workspaceID, userID string) (role string, err error)
	ResolveTokenyGatewayCredential(ctx context.Context, tenantID, userID string) (TokenyGatewayCred, error)
	// OffboardMemberTx 供 D08 离职交接事务调用：锁空间父行、校验非唯一 owner、将成员置为 removed、吊销其关联该空间的全部 API Key 并递增 acl_rev。
	OffboardMemberTx(txCtx context.Context, tenantID, workspaceID, departingUserID string, nowMs int64) error
}

type ConfirmVerifier interface {
	// VerifyAndConsumeL3 强制断言 txCtx 处于活跃写事务 (db.TxFromContext) 内，单次原子核销 L3 票据并返回被消费的 tokenHash 供审计链记录。
	VerifyAndConsumeL3(txCtx context.Context, rc reqctx.RequestContext, rawToken, action, targetID, canonicalParamsHash string) (tokenHash string, err error)
}

type WorkspaceBootstrapHook interface {
	// OnWorkspaceCreatedTx 由 D02 与 D03 实现并注册，在新建工作空间同一事务内创建默认 inbox/triage 清单与默认工作日历。
	OnWorkspaceCreatedTx(txCtx context.Context, tenantID, workspaceID, ownerUserID, wsKind, timezone string, nowMs int64) error
}

// Package ext: internal/platform/ext/identity.go (Open-Core 企业商业扩展接缝)
package ext

import "context"

type ExternalIdentity struct {
	ProviderName    string
	ExternalSubject string
	Email           string
	DisplayName     string
	AvatarURL       string
}

type IdentityProvider interface {
	ProviderID() string
	BuildAuthorizeURL(ctx context.Context, state, redirectURI string) (string, error)
	ExchangeCode(ctx context.Context, code, redirectURI string) (ExternalIdentity, error)
}
```

### 5.3 注册的 Action、领域事件与扩展点目录

| 类别 | 标识符 | 触发时机与 `@mode` 分发语义 |
| :--- | :--- | :--- |
| **Action** | `auth.sso_exchange` · `auth.login` · `auth.logout` · `auth.purge_private_vault` | 用户登录/登出与本人私密库 `L3` 物理销毁，`@mode=sync_in_tx` 写入 `D08` 审计链（零私密标题记录）。 |
| **Action** | `auth.api_key_create` · `auth.api_key_revoke` · `auth.confirm_issue` · `auth.confirm_consume` | 凭据生命周期变更，`@mode=sync_in_tx` 写入审计链（仅记录 `key_prefix` 或 `token_hash` 前 8 位，零明文）。 |
| **Action** | `workspace.create` · `workspace.update` · `workspace.delete` · `workspace.member_add` · `workspace.member_role_change` · `workspace.member_remove` | 空间与成员治理，`@mode=sync_in_tx` 校验配额、递增 `acl_rev` 并记录审计链。 |
| **领域事件** | `tkg.auth.user_logged_in` · `tkg.workspace.created` · `tkg.workspace.deleted` | `@mode=post_commit_async` 事务提交后广播给前端多标签页刷新空间列表。 |
| **领域事件** | `tkg.auth.session_revoked` · `tkg.auth.api_key_revoked` · `tkg.workspace.member_changed` | **`@mode=post_commit_immediate (< 5 ms) + acl_rev (250 ms 跨 Pod)`**：本机同步调用 `ports.RoomBroadcaster.RevokePrincipal` 立即切断连接，多副本兄弟 Pod 通过 `250 ms` `acl_rev` 巡检即时同步踢断（关闭码 `4401` / `4403`）。 |
| **扩展接缝** | `ext.IdentityProvider` | `enterprise` 模式下挂载内网 OIDC / LDAP / 企微飞书身份源，复用统一租户/会话签发管线。 |

---

## 6. 核心流程与算法

### 6.1 双擎 `ContextWithTx` 嵌套事务复用与防死锁底座

#### 6.1.1 核心防死锁不变量
1. **单写池立即锁（`_txlock=immediate`）**：默认 SQLite `DEFERRED` 事务若两个连接先执行 `SELECT` 再升级 `UPDATE`，极易触发无法通过 `busy_timeout` 恢复的死锁并立即抛出 `SQLITE_BUSY`。事格将 `writePool` 硬锁为 `MaxOpenConns=1` 且带 `_txlock=immediate`，任何写事务在 Go 连接池队列串行排队，单事务点写耗时 `< 0.3 ms`，数学上保证 **`SQLITE_BUSY == 0`**。
2. **活跃写事务内禁止切回 `readPool`**：`DB.ReadExec(ctx)` 优先检测 `TxFromContext(ctx)`；一旦当前 `ctx` 已处于 `RunInTx` 写事务内，所有子查询自动复用该 `*sql.Tx`，确保读己之写（Read-Your-Writes）一致性并避免跨池锁等待。
3. **写事务内零外部网络 I/O**：Tokeny SSO 背靠背 `exchange` HTTP 调用、序格远端 `PATCH` 与 Webhook 投递**严禁**包裹在 `RunInTx` 内部，必须在网络请求返回并完成内存校验后，再开启短平快本地事务落盘。

```go
// internal/platform/db/tx.go
type txKey struct{}

func ContextWithTx(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

func TxFromContext(ctx context.Context) (*sql.Tx, bool) {
	tx, ok := ctx.Value(txKey{}).(*sql.Tx)
	return tx, ok && tx != nil
}

func (d *DB) ReadExec(ctx context.Context) Executor {
	if tx, ok := TxFromContext(ctx); ok {
		return tx // 事务内自读强制走同一 *sql.Tx
	}
	return d.readPool
}

func (d *DB) WriteExec(ctx context.Context) Executor {
	if tx, ok := TxFromContext(ctx); ok {
		return tx
	}
	return d.writePool
}

func (d *DB) RunInTx(ctx context.Context, fn func(txCtx context.Context) error) (err error) {
	if _, ok := TxFromContext(ctx); ok {
		// 嵌套调用直接复用外层事务，不重复 BeginTx，由最外层统一提交或回滚
		return fn(ctx)
	}
	tx, err := d.writePool.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(ContextWithTx(ctx, tx)); err != nil {
		return err
	}
	return tx.Commit()
}
```

- **方言隔离与全局防死锁实现（仅存于 `internal/platform/db/dialect_*.go`，共享业务层零方言）**：
  - `TryBeginIdempotency`：主键为 `(tenant_id, actor_user_id, idempotency_key)`。当检测到已有行处于 `state = 'in_progress'` 且 `nowMs - created_at_ms > 120_000`（超过 `120s` 僵尸锁阈值）时，执行带原时间戳 CAS 条件的 `DELETE FROM tkg_idempotency_keys WHERE tenant_id = ? AND actor_user_id = ? AND idempotency_key = ? AND state = 'in_progress' AND created_at_ms = ?`，**严格断言 `RowsAffected() == 1`** 后方可重新插入新锁行（若 `RowsAffected() == 0` 说明已被并发协程接管，直接返回 `409 IN_FLIGHT`）。
  - `LockParentRow`：在成员角色变更/移出（如 `C-05` 双 Owner 并发互降）或空间级不变量校验事务首句调用；MySQL 执行 `SELECT id FROM tkg_workspaces WHERE tenant_id = ? AND id = ? FOR UPDATE` 排他锁住空间父行，SQLite 依托单写池 `_txlock=immediate` 校验存在性，彻底消灭快照隔离下的写偏斜（Write Skew）。
  - `LockAndReadAuditHead`（根绝 MySQL `ERROR 1213` 锁升级死锁）：MySQL 写审计链时**严禁每次先执行 `INSERT IGNORE`**（并发下多个连接拿 `S` 锁后再 `FOR UPDATE` 升 `X` 锁必死锁）；必须**第一步直接执行 `SELECT last_seq_no, last_entry_hash FROM tkg_audit_heads WHERE tenant_id = ? FOR UPDATE`**，仅当返回 `sql.ErrNoRows`（租户历史首笔审计）时才执行 `INSERT INTO tkg_audit_heads (tenant_id, last_seq_no, last_entry_hash, updated_at_ms) VALUES (?, 0, ?, ?) ON DUPLICATE KEY UPDATE tenant_id = tenant_id` 直接获取 `X` 锁后重读，且全仓强制锁定加锁顺序 `业务表 -> tkg_workspaces -> tkg_audit_heads`。
- **复杂度分析**：事务上下文寻址为 `O(1)` 指针读取，零堆分配开销。

### 6.2 `safenet` 双模防 SSRF（`ValidateAndNormalizeURL` + DNS Pinning + `RoundTripper` 限流）

为彻底防御 DNS Rebinding、`[::ffff:127.0.0.1]` / SIIT / `::/96` IPv6 混淆绕过、环境变量 `HTTP_PROXY` 穿透、`302` 重定向跳内网及超大响应体 OOM，`safenet` 在 URL 校验层、传输层 `RoundTripper` 与套接字层三重设防：

```go
// internal/platform/safenet/client.go
var alwaysBlockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),          // 本网络 / 未指定地址
	netip.MustParsePrefix("169.254.0.0/16"),     // AWS/GCP/Azure 云元数据与链路本地
	netip.MustParsePrefix("100.64.0.0/10"),      // CGNAT 及阿里云内网元数据 100.100.100.200/32
	netip.MustParsePrefix("224.0.0.0/4"),        // IPv4 组播与保留段 (224..255)
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("0000::/8"),           // 覆盖 ::/128 未指定及 ::/96 IPv4 兼容过渡地址
	netip.MustParsePrefix("::ffff:0:0:0/96"),    // SIIT IPv4 转换地址段
	netip.MustParsePrefix("100::/64"),           // RFC 6666 黑洞丢弃前缀
	netip.MustParsePrefix("fe80::/10"),          // IPv6 链路本地
	netip.MustParsePrefix("ff00::/8"),           // IPv6 组播
	netip.MustParsePrefix("64:ff9b::/96"),       // NAT64 公有转换前缀 (防嵌套私网 IPv4)
	netip.MustParsePrefix("64:ff9b:1::/48"),     // NAT64 本地转换前缀
	netip.MustParsePrefix("2002::/16"),          // 6to4 隧道
	netip.MustParsePrefix("2001::/32"),          // Teredo 隧道
	netip.MustParsePrefix("2001:db8::/32"),      // 文档示例段
}

var privateAndLoopbackPrefixes = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),           // IPv6 ULA 唯一本地地址
}

func ValidateAndNormalizeURL(rawURL string, cfg Config) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return "", errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "MALFORMED_OR_USERINFO_URL", "出站目标 URL 格式非法或包含凭据段", false)
	}
	scheme := strings.ToLower(u.Scheme)
	if cfg.Mode == "cloud" {
		if scheme != "https" {
			return "", errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "HTTPS_REQUIRED_IN_CLOUD", "云模式出站连接仅允许 HTTPS", false)
		}
	} else if scheme != "https" && scheme != "http" {
		return "", errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "UNSUPPORTED_URL_SCHEME", "仅支持 HTTP/HTTPS 协议", false)
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if cfg.Mode == "cloud" && port != "443" && port != "8443" {
		return "", errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "NON_PUBLIC_IP_OR_FORBIDDEN_PORT", "云模式仅允许目标端口 443 或 8443", false)
	}
	u.Scheme = scheme
	u.Host = net.JoinHostPort(host, port)
	return u.String(), nil
}

func isIPAllowed(rawAddr netip.Addr, hostPort string, cfg Config) bool {
	addr := rawAddr.Unmap() // 关键：将 ::ffff:127.0.0.1 还原为 4 字节 IPv4 127.0.0.1
	if !addr.IsValid() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return false
	}
	// 1. 任何模式（即便配置了白名单）一律硬封禁云元数据、CGNAT 100.64/10、0000::/8、SIIT 与隧道转换段！
	for _, p := range alwaysBlockedPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	// 2. cloud 模式零特权：封禁一切私网与回环地址
	if cfg.Mode == "cloud" {
		for _, p := range privateAndLoopbackPrefixes {
			if p.Contains(addr) {
				return false
			}
		}
		return addr.IsGlobalUnicast()
	}
	// 3. standalone / enterprise 模式：仅当 PhaseGridBridge 专用实例显式命中 AllowedHostPorts (host:port) 时放行
	for _, p := range privateAndLoopbackPrefixes {
		if p.Contains(addr) {
			return slices.Contains(cfg.AllowedHostPorts, strings.ToLower(hostPort))
		}
	}
	return addr.IsGlobalUnicast()
}

type safeRoundTripper struct {
	cfg  Config
	base http.RoundTripper
}

func (rt *safeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, err := ValidateAndNormalizeURL(req.URL.String(), rt.cfg); err != nil {
		return nil, err
	}
	resp, err := rt.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	maxBytes := rt.cfg.MaxResponseBodyByte
	if maxBytes <= 0 {
		maxBytes = 2 << 20 // 默认硬限 2 MiB
	}
	resp.Body = newBoundedReadCloser(resp.Body, maxBytes)
	return resp, nil
}

func NewClient(cfg Config) (*http.Client, error) {
	transport := &http.Transport{
		Proxy: nil, // 硬性置 nil，彻底屏蔽环境变量 HTTP_PROXY / HTTPS_PROXY 代理绕过
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, portStr, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "MALFORMED_HOST_PORT", "目标地址格式非法", false)
			}
			if cfg.Mode == "cloud" && portStr != "443" && portStr != "8443" {
				return nil, errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "NON_PUBLIC_IP_OR_FORBIDDEN_PORT", "端口不在白名单", false)
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "DNS_LOOKUP_FAILED", "目标域名解析失败", false)
			}
			normalizedHP := strings.ToLower(net.JoinHostPort(host, portStr))
			for _, ip := range ips {
				if !isIPAllowed(ip, normalizedHP, cfg) {
					return nil, errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "NON_PUBLIC_IP_OR_FORBIDDEN_PORT", "目标解析至受限内网或保留地址", false)
				}
			}
			// 第二道内核套接字级防线：连接建立瞬间复用完整 isIPAllowed 对底层 sockaddr 二次断言
			pinnedDialer := &net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
				Control: func(_, address string, _ syscall.RawConn) error {
					ap, err := netip.ParseAddrPort(address)
					if err != nil || !isIPAllowed(ap.Addr(), normalizedHP, cfg) {
						return errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "SOCKET_CONTROL_IP_BLOCKED", "套接字地址未通过安全复核", false)
					}
					return nil
				},
			}
			// DNS Pinning：直接拨打已通过校验的首个字面量 IP:Port（TLS SNI 仍由 http.Transport 使用原域名校验）
			pinnedTarget := net.JoinHostPort(ips[0].Unmap().String(), portStr)
			return pinnedDialer.DialContext(ctx, network, pinnedTarget)
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
	}

	return &http.Client{
		Transport: &safeRoundTripper{cfg: cfg, base: transport},
		Timeout:   time.Duration(cfg.TimeoutMs) * time.Millisecond,
		// 严禁跟随任何 3xx 重定向，斩断 公网 302 -> http://169.254.169.254 跳板攻击
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return errs.New(403, "TKG_AUTH_SSRF_BLOCKED", "REDIRECT_FORBIDDEN", "禁止跟随出站重定向", false)
		},
	}, nil
}
```

### 6.3 Tokeny SSO 背靠背 `code` 兑换、静态 Cookie 锁定与同源网关校验

严格遵循 `docs/sso-integration.md`（2026-12-08 安全规范）：

```go
// internal/service/auth/sso.go

// 启动期由静态配置唯一锁定 Cookie 前缀，运行时绝不按请求头 X-Forwarded-Proto 动态降级！
func NewService(cfg config.Config, ...) *Service {
	useHostPrefix := cfg.Mode == "cloud" || strings.HasPrefix(strings.ToLower(cfg.PublicOrigin), "https://")
	ssoCookie := "tkg_sso_state"
	sessCookie := "tkg_session"
	if useHostPrefix {
		ssoCookie = "__Host-tkg_sso_state"
		sessCookie = "__Host-tkg_session"
	}
	// ...
}

// readUniqueCookie 遍历 r.Cookies() 精确匹配目标名；若出现多个同名 Cookie（Cookie 走私/投毒）立即拒绝。
func readUniqueCookie(r *http.Request, targetName string) (string, bool) {
	var val string
	count := 0
	for _, c := range r.Cookies() {
		if c.Name == targetName {
			val = c.Value
			count++
		}
	}
	return val, count == 1 && val != ""
}

var allowedNextQueryKeys = map[string]bool{
	"tpl": true, "workspaceId": true, "proposalId": true, "view": true,
}

// sanitizeNextPath 仅允许单斜杠开头的站内路径，并放行白名单查询参数（保障宣传页模板与 MCP 核销深链登录后不丢参数）。
func sanitizeNextPath(raw string) string {
	if len(raw) == 0 || len(raw) > 256 || raw[0] != '/' {
		return "/workspace"
	}
	if len(raw) > 1 && (raw[1] == '/' || raw[1] == '\\') {
		return "/workspace"
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == '\\' || raw[i] == 0x7f {
			return "/workspace"
		}
	}
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "/workspace"
	}
	cleanPath := path.Clean(u.Path)
	if !strings.HasPrefix(cleanPath, "/") {
		cleanPath = "/" + cleanPath
	}
	safeQ := url.Values{}
	for k, vals := range u.Query() {
		if allowedNextQueryKeys[k] && len(vals) > 0 && len(vals[0]) <= 64 {
			safeQ.Set(k, vals[0])
		}
	}
	if enc := safeQ.Encode(); enc != "" {
		return cleanPath + "?" + enc
	}
	return cleanPath
}

func canonicalSchemeHostPort(u *url.URL) (scheme, hostPort string, isLoopback bool) {
	scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else if scheme == "http" {
			port = "80"
		}
	}
	isLoopback = host == "127.0.0.1" || host == "localhost" || host == "::1"
	return scheme, net.JoinHostPort(host, port), isLoopback
}

func (s *Service) resolveTrustedGatewayURL(raw string) string {
	fallback := strings.TrimRight(s.cfg.SSOServerURL, "/") + "/v1"
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return fallback
	}
	gotScheme, gotHP, isLoop := canonicalSchemeHostPort(u)
	expScheme, expHP, _ := canonicalSchemeHostPort(s.parsedSSOServerURL)
	if (!isLoop && gotScheme != "https") || gotScheme != expScheme || gotHP != expHP {
		return fallback
	}
	if path.Clean(u.Path) != "/v1" {
		return fallback
	}
	return gotScheme + "://" + u.Host + "/v1"
}

func (s *Service) resolveTrustedRechargeURL(raw string) string {
	fallback := strings.TrimRight(s.cfg.SSOWebURL, "/") + "/membership"
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return fallback
	}
	gotScheme, gotHP, isLoop := canonicalSchemeHostPort(u)
	expScheme, expHP, _ := canonicalSchemeHostPort(s.parsedSSOWebURL)
	if (!isLoop && gotScheme != "https") || gotScheme != expScheme || gotHP != expHP {
		return fallback
	}
	cleanP := path.Clean(u.Path)
	if cleanP == "." || !strings.HasPrefix(cleanP, "/") {
		return fallback
	}
	return gotScheme + "://" + u.Host + cleanP
}

func (s *Service) HandleSSOCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	// 1. 先读取启动期静态锁定的唯一 state Cookie 并执行常量时间比对（即使 error=access_denied 也必须先验 state 防恶意破坏在途登录！）
	rawCookieVal, ok := readUniqueCookie(r, s.ssoStateCookieName)
	if !ok {
		s.writeError(w, r, errs.New(400, "TKG_AUTH_SSO_STATE_INVALID", "STATE_COOKIE_MISSING", "授权会话不存在或重复 Cookie 冲突", false))
		return
	}
	savedState, savedNext, ok := s.parseSignedStateCookie(rawCookieVal)
	queryState := r.URL.Query().Get("state")
	if !ok || len(queryState) == 0 || subtle.ConstantTimeCompare([]byte(savedState), []byte(queryState)) != 1 {
		// 规范 §5.2：校验失败直接 400，严禁清除合法用户正在进行中的事务 Cookie！
		s.writeError(w, r, errs.New(400, "TKG_AUTH_SSO_STATE_INVALID", "STATE_MISMATCH", "授权会话校验失败", false))
		return
	}
	// state 常量时间校验通过后，方可清除一次性登录事务 Cookie
	s.clearSSOStateCookie(w, r)

	// 2. 处理用户主动拒绝授权分支（此时 state 已确认合法）
	if r.URL.Query().Get("error") == "access_denied" {
		http.Redirect(w, r, "/?sso_error=access_denied", http.StatusFound)
		return
	}

	code := r.URL.Query().Get("code")
	if len(code) < 16 || len(code) > 128 {
		s.writeError(w, r, errs.New(401, "TKG_AUTH_SSO_EXCHANGE_FAILED", "UPSTREAM_CODE_INVALID", "授权码无效", false))
		return
	}

	// 3. 后端背靠背 POST /api/v1/auth/sso/exchange（15s 超时、禁重定向、响应体限 256 KiB）
	exResp, err := s.exchangeCodeWithTokenyServer(r.Context(), ExchangeReq{
		ClientID:     s.cfg.SSOClientID,
		ClientSecret: s.cfg.SSOClientSecret,
		Code:         code,
		RedirectURI:  s.cfg.SSORedirectURI, // 精确使用服务端配置常量，不接受动态回调参数
	})
	if err != nil {
		s.writeError(w, r, err) // 日志脱敏，绝不打印 code / clientSecret / 原始响应体
		return
	}
	if exResp.Member.ID <= 0 || !strings.HasPrefix(exResp.Gateway.APIKey, "tk_") {
		s.writeError(w, r, errs.New(401, "TKG_AUTH_SSO_EXCHANGE_FAILED", "UPSTREAM_CODE_INVALID", "上游身份或网关凭据无效", false))
		return
	}

	// 4. gatewayBaseUrl 与 rechargeUrl 同源白名单归一化校验
	trustedGatewayURL := s.resolveTrustedGatewayURL(exResp.Gateway.GatewayBaseURL)
	trustedRechargeURL := s.resolveTrustedRechargeURL(exResp.Gateway.RechargeURL)

	// 5. 在短平快双擎写事务内 Upsert 用户、覆盖轮换加密新 tk_... 并签发会话
	var rawSessionToken string
	nowMs := s.clock.NowMs()
	err = s.db.RunInTx(r.Context(), func(txCtx context.Context) error {
		user, err := s.upsertTokenySSOUserTx(txCtx, exResp.Member, exResp.Gateway.APIKey,
			exResp.Gateway.KeyLast4, trustedGatewayURL, trustedRechargeURL, nowMs)
		if err != nil {
			return err
		}
		rawSessionToken, err = s.createSessionTx(txCtx, user.TenantID, user.ID, "tokeny_sso", r, nowMs)
		return err
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}

	// 6. 种下静态锁定的 __Host-tkg_session 并跳转安全站内路径（登出时对称回写 Clear-Site-Data: "cache", "storage"）
	s.setSessionCookie(w, r, rawSessionToken)
	http.Redirect(w, r, sanitizeNextPath(savedNext), http.StatusFound)
}
```

- **合成邮箱双重脱敏函数 `FormatEmailDisplay(email string, isSynthetic bool) string`**：
  - 当 `isSynthetic == true` 或 `strings.HasSuffix(strings.ToLower(email), "@sso.tokeny.local")` 时，后端 DTO 统一输出 `"Tokeny 统一账号"`，确保任何 JSON API 响应（`/bootstrap`、`/members`、任务创建人/指派人卡片）中 `@sso.tokeny.local` 出现次数恒等于 **`0`**。

### 6.4 权限交集、无状态确定性 CSRF、`L3 ConfirmToken` 与幂等双熔断算法

1. **双重权限交集公式（`O(1)` 位掩码实现）与 MCP 单空间物理锁**：
   - 将 8 个标准业务权限映射为 `uint16` 位集：
     - `owner`：`task:read | task:write | sched:write | bridge:manage | codec:export | ai:invoke | mcp:invoke | workspace:admin`（全集）
     - `admin`：同 `owner`（但不可删除工作空间、不可修改或移出 `owner`）
     - `member`：`task:read | task:write | sched:write | codec:export | ai:invoke | mcp:invoke`
     - `viewer`：`task:read | codec:export`
   - 签发 API Key 时：若 `slices.Contains(req.Scopes, "mcp:invoke") && strings.TrimSpace(req.WorkspaceID) == ""`，立即拦截返回 `422 TKG_AUTH_MCP_KEY_REQUIRES_WORKSPACE`；
   - 若 `PrincipalType == "user_session"`：`EffectiveMask = RoleMask(role)`，`AllowPrivateVault = true`；
   - 若 `PrincipalType IN ("api_key", "mcp_agent")`：`EffectiveMask = RoleMask(role) & KeyScopeMask(apiKey)`，`AllowPrivateVault = (apiKey.AllowPrivateVault == 1)`。

2. **无状态确定性 HMAC-CSRF 与全模式 `Host` 防 DNS Rebinding**：
   - `csrfKey = HKDF-SHA256(MasterKey, "taskgrid-salt-v1", "tkg:csrf:v1", 32)`，`csrfToken = hex(HMAC-SHA256(csrfKey, session.ID + ":" + session.TokenHash))`；多标签页并发刷新 `GET /api/v1/auth/bootstrap` 零数据库写锁且令牌天然一致；
   - **包括 `standalone` 免登体验模式在内**，全模式 HTTP 入口前置校验 `r.Host` 属于监听地址/配置 `PublicOrigin` 白名单，且一切 Cookie 会话非 `GET/HEAD/OPTIONS` 写请求强制校验同源 `Origin`（或 `Sec-Fetch-Site: same-origin`）与 `X-CSRF-Token` 常量时间匹配。

3. **规范化 `ComputeConfirmParamsHash` 与 `L3 ConfirmToken` 同事务原子核销**：
   ```go
   // internal/platform/crypto/confirm.go
   func ComputeConfirmParamsHash(action, workspaceID, targetID string, canonicalParams map[string]string) string {
       keys := make([]string, 0, len(canonicalParams))
       for k := range canonicalParams {
           keys = append(keys, k)
       }
       sort.Strings(keys)
       var b strings.Builder
       writeLP := func(s string) {
           b.WriteString(strconv.Itoa(len(s)))
           b.WriteByte(':')
           b.WriteString(s)
           b.WriteByte('\n')
       }
       writeLP(action)
       writeLP(workspaceID)
       writeLP(targetID)
       for _, k := range keys {
           writeLP(k)
           writeLP(canonicalParams[k])
       }
       sum := sha256.Sum256([]byte(b.String()))
       return hex.EncodeToString(sum[:])
   }

   // internal/service/auth/confirm.go
   func (s *Service) VerifyAndConsumeL3(txCtx context.Context, rc reqctx.RequestContext,
       rawToken, action, targetID, canonicalParamsHash string) (string, error) {
       // 首行强制断言当前处于活跃写事务内，确保 L3 业务失败时票据核销同步原子回滚！
       if _, inTx := db.TxFromContext(txCtx); !inTx {
           return "", errs.New(500, "TKG_AUTH_INTERNAL_TX_REQUIRED", "CONFIRM_CONSUME_MUST_RUN_IN_TX", "高危确认核销必须在写事务内执行", false)
       }
       if rc.PrincipalType != "user_session" {
           return "", errs.New(403, "TKG_AUTH_AGENT_SELF_CONFIRM_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "高危操作必须由人类浏览器会话确认", false)
       }
       if strings.TrimSpace(rawToken) == "" {
           return "", errs.New(428, "TKG_AUTH_CONFIRM_REQUIRED", "CONFIRM_TOKEN_MISSING", "缺少二次确认令牌", false)
       }
       tokenHash := sha256Hex(rawToken)
       nowMs := s.clock.NowMs()
       res, err := s.db.WriteExec(txCtx).ExecContext(txCtx, `
           UPDATE tkg_confirm_tokens
              SET consumed_at_ms = ?
            WHERE token_hash = ?
              AND tenant_id = ?
              AND actor_user_id = ?
              AND COALESCE(workspace_id, '') = ?
              AND action = ?
              AND target_id = ?
              AND params_hash = ?
              AND consumed_at_ms IS NULL
              AND expires_at_ms >= ?`,
           nowMs, tokenHash, rc.TenantID, rc.ActorID, rc.WorkspaceID, action, targetID, canonicalParamsHash, nowMs,
       )
       if err != nil {
           return "", err
       }
       affected, _ := res.RowsAffected()
       if affected != 1 {
           return "", errs.New(403, "TKG_AUTH_CONFIRM_INVALID", "TOKEN_EXPIRED_CONSUMED_OR_TAMPERED", "确认令牌无效、已过期或参数不匹配", false)
       }
       return tokenHash, nil
   }
   ```

4. **幂等中间件双层物理凭据熔断器**：
   - 持久化写回 `tkg_idempotency_keys.response_body_json` 前，依次执行两道硬熔断检查：
     1. 路由声明 `SkipIdempotencyPersist == true` **或** 响应头 `Cache-Control` 包含 `"no-store"`；
     2. 对待缓存响应字节流执行预编译正则 `secretLeakPattern = regexp.MustCompile("(tkg_key_|tkg_ics_|tkg_cfm_|phg_key_|tk_)")` 物理扫描；
   - 任一条件命中时，中间件**立即执行 `DELETE FROM tkg_idempotency_keys WHERE tenant_id = ? AND actor_user_id = ? AND idempotency_key = ?`** 释放并发锁行，绝不将含明文凭据的响应体写入数据库。

### 6.5 单调 Crockford-Base32 ULID 与 64-bit HLC 时钟原语

1. **`internal/platform/id`（定长 24 字符单调 ID）**：
   - 结构：`<3字母前缀>_`（4 字节）+ `48-bit 毫秒时间戳`（编码为前 10 位小写 Crockford Base32 `0123456789abcdefghjkmnpqrstvwxyz`）+ `50-bit 密码学随机熵`（编码为后 10 位 Base32）= **24 字符**；
   - 同毫秒内通过进程内互斥单调自增尾数（若随机位溢出则推进 1 逻辑微步），保证单节点生成顺序与 ASCII 字典序（`utf8mb4_bin`）100% 一致，耗时 `< 80 ns/op`，`0` 额外堆分配。
2. **`internal/platform/hlc`（定长 64-bit 混合逻辑时钟）**：
   - 位布局：高 `48-bit` 为有符号/正整数 UTC 物理毫秒（至公元 6400+ 年无符号位溢出），低 `16-bit` 为同毫秒单调逻辑计数器（单毫秒支持 `65,535` 次并发事件）；
   - 时钟漂移防护：接收客户端离线 HLC 水位 `remoteHLC` 时，若 `(remoteHLC >> 16) - serverNowMs > 60_000`（超前服务器超过 60 秒），立即拒绝合并并返回时钟漂移错误，防止恶意客户端伪造未来年份时间戳永久霸占 LWW 寄存器。

---

## 7. 权限与安全设计

### 7.1 角色 × 权限范围（Scope）映射矩阵

| 权限项 (`Scope`) | `owner` | `admin` | `member` | `viewer` | API Key / MCP 附加约束 |
| :--- | :---: | :---: | :---: | :---: | :--- |
| `task:read` | ✅ | ✅ | ✅ | ✅ | 未授 `private:access` 时仅可读 `visibility='team'` |
| `task:write` | ✅ | ✅ | ✅ | ❌ | 未授 `private:access` 时不可创建或修改 `private` 任务 |
| `sched:write` | ✅ | ✅ | ✅ | ❌ | 批量重排 `L2` 需走提案由 `user_session` 确认 |
| `codec:export` | ✅ | ✅ | ✅ | ✅ | 导出范围严格受当前 `AllowPrivateVault` 约束 |
| `ai:invoke` | ✅ | ✅ | ✅ | ❌ | 消耗当前操作人或空间策略绑定的额度 |
| `mcp:invoke` | ✅ | ✅ | ✅ | ❌ | **签发时强制绑定非空单一 `workspace_id`**；`/mcp` 写工具一律生成 `pending` 提案禁直写 |
| `bridge:manage` | ✅ | ✅ | ❌ | ❌ | 配置序格连接与 Webhook 需管理员及以上 |
| `workspace:admin` | ✅ | ✅（受限） | ❌ | ❌ | 仅 `owner` 可删除空间、移交 `owner` 或执行 `L3` 空间销毁 |

### 7.2 攻击面逐项防御与硬数值上限表

| 编号 | 攻击面 / 威胁场景 | 硬拦截机制与架构防线 | 强制数值上限 / 门禁常量 |
| :---: | :--- | :--- | :--- |
| **S-01** | **SSRF 探测云元数据、阿里云内网或本机端口**（`::ffff:127.0.0.1`、SIIT、`::/96`、DNS Rebinding、`302` 跳转、`HTTP_PROXY`） | `RoundTripper` 每次发包重验 `ValidateAndNormalizeURL` + `DialContext` 单次解析 `Unmap()` 封禁 `0000::/8, ::ffff:0:0:0/96, 100::/64` 等保留段 -> 直拨字面量 IP + `Dialer.Control` 完整复核 `isIPAllowed` + `Proxy: nil` + 禁 `3xx`；`AllowedHostPorts` 仅限 `PhaseGridBridge` 专用实例。 | 出站连接超时 `5s`，总超时 `10s`（SSO `15s`），`LimitReader` 响应体硬限 `2 MiB`（SSO `256 KiB`），重定向深度 `0`。 |
| **S-02** | **SSO State 固定、同名 Cookie 走私、`access_denied` 销态与开放重定向** | Cookie 前缀在启动期按静态配置锁定（绝不按 `X-Forwarded-Proto` 降级），`readUniqueCookie` 拒绝多同名 Cookie；**包括 `access_denied` 在内一律先常量时间验 `state` 通过后才清 Cookie**；`next` 仅放行单斜杠路径与 4 个白名单查询键。 | `state` 随机熵 `32 Bytes`，Cookie `Max-Age = 300s`，`next` 长度 `<= 256` 字符，白名单单参 `<= 64` 字符。 |
| **S-03** | **SSO `gatewayBaseUrl` / `rechargeUrl` 伪造诱导凭据或钓鱼跳转** | `resolveTrustedGatewayURL` 与 `resolveTrustedRechargeURL` 校验 `https`、`User==nil`、无 Query/Fragment、端口归一化 `Host` 逐字节相等（网关附加 `path.Clean=="/v1"`），不符回退静态常量。 | 允许信任的外部网关/充值域名数：各 `1`（严格对齐配置源）。 |
| **S-04** | **`tk_...`、`clientSecret` 或 `code` 经日志/前端/浏览器缓存泄露** | `tk_...` 采用 `HKDF + AES-256-GCM`（绑定 `tenant:user` AAD）加密存储，每次 SSO 登录覆盖更新；回调日志剥离 Query String；`POST /auth/logout` 响应附 `Clear-Site-Data: "cache", "storage"`。 | 主密钥 `TKG_MASTER_KEY >= 32 Bytes`；`TKG_SSO_CLIENT_SECRET >= 32 Bytes`（启动期弱口令拦截）。 |
| **S-05** | **`cloud` 或开启 SSO 模式下绕过统一账号走本地密码注册登录** | 当 `cfg.Mode == "cloud" \|\| cfg.SSOEnabled` 时，启动期校验 SSO 配置完备性，且 `/api/v1/auth/{register,login,password}` 路由层硬返回 `403 TKG_AUTH_LOCAL_DISABLED`。 | SSO 开启时本地账号入口开放数：`0`。 |
| **S-06** | **第三方 MCP / API Key 跨空间横向渗透或偷窥个人私密待办** | 含 `mcp:invoke` 的 API Key 强制绑定单一非空 `workspace_id`（缺省返 `422`）；`allow_private_vault` 默认 `0`，仅显式勾选 `private:access` 时置 `1`。 | 单用户活跃 API Key 上限：`20` 把；MCP 密钥可跨空间数：`0`（硬锁 `1` 空间）。 |
| **S-07** | **跨租户 IDOR 枚举与空间越权访问** | `TenantID` 仅从已验证会话或 API Key 提取；空间路由中间件前置校验 `(tenant_id, workspace_id, actor_id, status='active')`，跨租户资源或非成员空间统一返回 `404` 防存在性探测。 | 跨租户枚举信息泄露量：`0`（统一无差别 `404`）。 |
| **S-08** | **L3 高危操作 TOCTOU 参数调包、非事务脱节与 Agent 自批** | `VerifyAndConsumeL3` 首行断言处于活跃写事务内；使用长度前缀 `ComputeConfirmParamsHash` 绑定 `(tenant_id, actor_user_id, COALESCE(workspace_id,''), action, target_id, params_hash)` 单条 SQL 核销；硬锁 `user_session`。 | `ConfirmToken` 有效期 `TTL = 180s`；单次可核销次数：`1`。 |
| **S-09** | **幂等缓存落盘明文密钥或同租户低权限成员跨用户抢占键** | 主键升级为 `(tenant_id, actor_user_id, idempotency_key)` 物理隔离各用户命名空间；落盘前执行 `no-store` 头与 `(tkg_key_\|tkg_ics_\|tkg_cfm_\|phg_key_\|tk_)` 字节流正则双熔断。 | `X-Idempotency-Key` 长度 `8..64` 字符，僵尸锁 CAS 接管阈值 `120s`，缓存 `TTL = 24h`。 |
| **S-10** | **跨站请求伪造（CSRF）与本机 `standalone` DNS Rebinding** | 全模式（含 `standalone`）校验 `Host` 头白名单；写请求强制同源 `Origin`/`Sec-Fetch-Site` + 无状态确定性 `HMAC-SHA256` `X-CSRF-Token` 双重校验。 | CSRF 校验豁免仅限无 Cookie 的 `Bearer tkg_key_...` 或 HMAC 验签 Webhook。 |
| **S-11** | **密码爆破、账号枚举与请求体洪泛 DoS** | 本地密码使用 Argon2id（`m=64MiB, t=3, p=2, salt=16B, key=32B`）；邮箱不存在时执行等耗时 Dummy Argon2id 防时序枚举；登录接口按 `IP + 账号` 滑动窗口限流。 | 鉴权请求体硬限 `64 KiB`；登录失败限流 `10 次 / 5 分钟 / IP`；`ReadHeaderTimeout = 5s`。 |
| **S-12** | **成员离职/降权后多副本跨 Pod WebSocket 长连接滞留越权** | 权限变更同事务递增 `tkg_workspaces.acl_rev`；本机 `< 5 ms` 同步调用 `RoomBroadcaster.RevokePrincipal` 强断，跨 Pod 副本经 `250 ms` `acl_rev` 巡检即时失效缓存并踢线。 | 本机踢线延迟 `< 5 ms`，多副本跨 Pod 踢线收敛上限 `<= 250 ms`。 |

---

## 8. 错误码与故障处理

### 8.1 `TKG_AUTH_*` 全量错误码登记表

| 错误码 | HTTP 状态 | `details.reason` 枚举 | 触发条件 | `retryable` / 客户端处理规范 |
| :--- | :---: | :--- | :--- | :--- |
| `TKG_AUTH_UNAUTHORIZED` | `401` | `MISSING_CREDENTIALS` · `SESSION_EXPIRED_OR_REVOKED` | 未携带有效会话 Cookie / Bearer Key，或会话已过期/已注销 | `false`；跳转登录页或拉起 Tokeny SSO 授权 |
| `TKG_AUTH_API_KEY_INVALID` | `401` | `KEY_NOT_FOUND` · `KEY_REVOKED_OR_EXPIRED` | `tkg_key_...` 格式非法、哈希未命中、已吊销或已过期 | `false`；提示用户在设置页轮换新 API Key |
| `TKG_AUTH_LOCAL_DISABLED` | `403` | `CLOUD_OR_SSO_ONLY_MODE` | `cfg.Mode == "cloud" \|\| cfg.SSOEnabled` 时调用本地注册/密码登录/改密接口 | `false`；前端仅渲染统一 SSO 登录入口 |
| `TKG_AUTH_MCP_KEY_REQUIRES_WORKSPACE` | `422` | `MCP_SCOPE_MUST_BIND_SINGLE_WORKSPACE` | 签发含 `mcp:invoke` 权限的 API Key 时未指定非空 `workspaceId` | `false`；提示选择要绑定的单个目标工作空间 |
| `TKG_AUTH_INVALID_CREDENTIALS` | `401` | `EMAIL_OR_PASSWORD_INCORRECT` | `standalone` 本地登录邮箱不存在或密码不匹配（统一模糊提示防枚举） | `false`；提示核对账号密码 |
| `TKG_AUTH_USER_DISABLED` | `403` | `ACCOUNT_SUSPENDED` | 用户或所属租户 `status != 'active'` | `false`；展示账号停用联系管理员提示 |
| `TKG_AUTH_CSRF_REJECTED` | `403` | `ORIGIN_MISMATCH` · `CSRF_TOKEN_INVALID` | Cookie 会话写请求的 `Origin` 非同源或 `X-CSRF-Token` 不匹配 | `false`；刷新 `/api/v1/auth/bootstrap` 重取 CSRF Token |
| `TKG_AUTH_SSO_STATE_INVALID` | `400` | `STATE_COOKIE_MISSING` · `STATE_MISMATCH` | SSO 回调缺失 `__Host-tkg_sso_state` 或 `state` 常量时间比对失败 | `false`；提示授权会话过期，点击重新发起 SSO 登录 |
| `TKG_AUTH_SSO_EXCHANGE_FAILED` | `401` / `502` | `UPSTREAM_CODE_INVALID` · `UPSTREAM_UNAVAILABLE` | 授权码超过 60s/已消费（返 `401`），或 `go-server` 网络超时（返 `502`） | `401` 为 `false`（重走登录）；`502` 为 `true`（稍后重试） |
| `TKG_AUTH_INSUFFICIENT_SCOPE` | `403` | `MISSING_REQUIRED_SCOPE` · `ROLE_PERMISSION_DENIED` | 当前角色与 API Key 交集权限不含接口所需 Scope（如 `viewer` 调写接口） | `false`；提示当前角色或密钥权限不足 |
| `TKG_AUTH_PRIVATE_VAULT_DENIED` | `403` | `API_KEY_PRIVATE_VAULT_DISABLED` | 未勾选 `private:access` 的 API Key / MCP 显式请求操作个人私密空间 | `false`；提示需人类会话或带私密授权的密钥 |
| `TKG_AUTH_WORKSPACE_NOT_FOUND` | `404` | `WORKSPACE_NOT_VISIBLE` | 工作空间不存在、已归档、跨租户或当前用户非该空间 `active` 成员 | `false`；切回默认工作空间 `/workspace` |
| `TKG_AUTH_WORKSPACE_SLUG_CONFLICT` | `409` | `DUPLICATE_WORKSPACE_SLUG` | 同一租户下空间 `slug` 已存在 | `false`；提示更换空间标识 |
| `TKG_AUTH_DEFAULT_WS_PROTECTED` | `409` | `CANNOT_DELETE_DEFAULT_WORKSPACE` | 尝试删除租户内 `is_default=1` 的个人默认空间 | `false`；前端禁用默认空间删除按钮 |
| `TKG_AUTH_LAST_OWNER_PROTECTED` | `409` | `WORKSPACE_REQUIRES_AT_LEAST_ONE_OWNER` | 尝试移除或降权工作空间最后一位活跃 `owner` | `false`；提示先转让 `owner` 给其他成员 |
| `TKG_AUTH_CONFIRM_REQUIRED` | `428` | `CONFIRM_TOKEN_MISSING` | 调用 `L3` 高危接口未携带 `X-TaskGrid-Confirm-Token` 请求头 | `false`；弹出二次确认框调 `/auth/confirm-tokens` 获取令牌后重发 |
| `TKG_AUTH_CONFIRM_INVALID` | `403` | `TOKEN_EXPIRED_CONSUMED_OR_TAMPERED` | `ConfirmToken` 已超过 180s、已被消费，或目标 `action/targetId/paramsHash` 不匹配 | `false`；重新走人类二次确认弹窗 |
| `TKG_AUTH_AGENT_SELF_CONFIRM_FORBIDDEN` | `403` | `HUMAN_SESSION_REQUIRED` | 使用 `api_key` 或 `mcp_agent` 身份尝试申领 `ConfirmToken` 或核销 `L2/L3` 操作 | `false`；返回审阅链接交由浏览器人类用户点击确认 |
| `TKG_AUTH_IDEMPOTENCY_KEY_INVALID` | `400` | `MALFORMED_IDEMPOTENCY_KEY` | `X-Idempotency-Key` 不满足正则 `^[A-Za-z0-9._:-]{8,64}$` | `false`；修正客户端幂等键生成格式 |
| `TKG_AUTH_IDEMPOTENCY_IN_FLIGHT` | `409` | `CONCURRENT_REQUEST_IN_PROGRESS` | 相同 `(tenant_id, actor_user_id, idempotency_key)` 的首个请求仍在 `120s` 窗口内执行中 | `true`；客户端按指数退避（`200ms..1s`）重试 |
| `TKG_AUTH_IDEMPOTENCY_CONFLICT` | `409` | `PAYLOAD_OR_ROUTE_MISMATCH` | 同一操作人复用已有 `X-Idempotency-Key`，但请求方法、路径或请求体哈希不一致 | `false`；新请求必须更换全新幂等键 |
| `TKG_AUTH_SSRF_BLOCKED` | `403` | `NON_PUBLIC_IP_OR_FORBIDDEN_PORT` · `REDIRECT_FORBIDDEN` · `MALFORMED_OR_USERINFO_URL` | `safenet` 拦截私网/云元数据 IP、非法端口、URL 凭据段或出站 `3xx` 重定向 | `false`；检查目标地址（`standalone` 联调本机序格需配白名单） |
| `TKG_AUTH_RATE_LIMITED` | `429` | `AUTH_WINDOW_LIMIT_EXCEEDED` | 登录、注册或 SSO 回调触发 IP/账号滑动窗口防爆破限流 | `true`；读取 `Retry-After` 秒数后重试 |

### 8.2 关键故障降级与自愈策略

1. **Tokeny IdP (`api.tokeny-ai.com`) 短暂抖动**：仅影响新发起的 SSO 登录兑换（`15s` 超时快速失败返回 `502 TKG_AUTH_SSO_EXCHANGE_FAILED`，不阻塞工作线程）；已登录用户的存量 `__Host-tkg_session` 会话、任务读写、时间块自动排程、矢量 PDF 导出与序格同步 **100% 本地自治可用，零级联雪崩**。
2. **进程异常崩溃留下的 `in_progress` 僵尸幂等键**：若请求执行中途 Pod 被 OOMKill 导致 `tkg_idempotency_keys.state = 'in_progress'` 未完成提交，当 `now_ms - created_at_ms > 120_000`（超过 `120s` 僵尸超时阈值）时，`TryBeginIdempotency` 执行 `DELETE ... WHERE state = 'in_progress' AND created_at_ms = ?` 并断言 `RowsAffected() == 1` 后安全 CAS 接管并允许重试恢复。
3. **启动期迁移中断自愈**：`tkg_schema_migrations` 的每个版本脚本在支持事务的 DDL（SQLite 全量 DDL 事务化；MySQL 幂等 `CREATE TABLE IF NOT EXISTS` + 版本登记）中推进，校验失败立即停止接收流量并使 `/readyz` 返回 `503`，防止半迁移脏库上线。

---

## 9. 性能目标、容量预算与可观测性

### 9.1 核心链路延迟与资源预算

| 性能指标项 | P50 目标 | P95 目标 | P99 硬门禁 | 容量 / 内存预算说明 |
| :--- | :---: | :---: | :---: | :--- |
| **冷启动完成双擎 Schema 校验至 `/readyz` 200** | `12 ms` | `< 35 ms` | **`< 50 ms`**（红线 `R1`） | 零 ORM 反射，预编译静态 SQL 数组直检。 |
| **空载进程常驻物理内存（RSS）** | `16 MiB` | `20 MiB` | **`< 25 MiB`**（红线 `R1`） | `D01` 底座连接池 + 会话分片 LRU 总占用 `< 4.5 MiB`。 |
| **Session / API Key 鉴权中间件耗时** | `0.03 ms` | `0.15 ms` | **`< 0.40 ms`** | LRU 命中纯内存位运算；未命中走单次唯一索引 `uk_tkg_sessions_token_hash`。 |
| **SQLite WAL 单点写事务（含 `ContextWithTx`）** | `0.15 ms` | `0.45 ms` | **`< 1.00 ms`** | `synchronous=NORMAL` + `_txlock=immediate`，50 并发压测 `0` `SQLITE_BUSY`。 |
| **SSO 回调本地落库与 `tk_...` AES-GCM 加密** | `0.60 ms` | `1.50 ms` | **`< 3.00 ms`** | 不含外部 IdP 网络 RTT；HKDF + AES-256-GCM 硬件指令加速 `< 2 μs`。 |
| **成员移出 / Key 吊销至 WS 踢线收敛** | `0.20 ms` | `1.00 ms` | **`< 5.00 ms`（跨 Pod `<= 250 ms`）** | 本机直调 `RevokePrincipal`；多副本兄弟 Pod 经 `250 ms` `acl_rev` 巡检踢断。 |

### 9.2 可观测性指标与安全审计埋点

- **零第三方依赖指标直出（由 `D08` `/api/v1/internal/ops-summary` 汇总暴露）**：
  - `tkg_auth_login_total{method="tokeny_sso|local_password", result="ok|fail"}`
  - `tkg_auth_active_sessions_gauge`
  - `tkg_auth_confirm_consume_total{action, result="ok|rejected"}`
  - `tkg_safenet_blocked_total{mode, reason="private_ip|metadata_ip|bad_port|redirect"}`
  - `tkg_db_tx_duration_ms_bucket{engine="sqlite|mysql"}` & `tkg_db_sqlite_busy_total`（监控告警阈值：`> 0` 即告警）
- **强制写入不可变审计链（`D08` `tkg_audit_logs`）的高敏事件**：SSO 首次开通与密钥轮换（仅记 `keyLast4`）、本地密码修改、API Key 签发（记 `scopes` 与 `allowPrivateVault`）与吊销、空间创建与 `L3` 删除、成员角色升降级与移出、`L3 ConfirmToken` 核销失败告警。

---

## 10. 测试要点与验收用例矩阵

### 10.1 功能验收用例（`T-01 ~ T-10`）

| 用例编号 | 测试场景 | 输入与前置条件 | 期望自动化断言结果 |
| :---: | :--- | :--- | :--- |
| **T-01** | `standalone` 零配置免登体验空间自举 | 空目录全新启动 `TKG_MODE=standalone`，调 `GET /api/v1/auth/bootstrap` | HTTP `200`；自动创建并返回 `tnt_00000000000000000000`、`usr_00000000000000000000`（`displayName="体验用户"`）、`wsp_00000000000000000000`，冷启动至 `/readyz` `< 50 ms`。 |
| **T-02** | `standalone` 本地 Argon2id 注册与登录往返 | `POST /auth/register` 注册新邮箱 -> 注销 -> `POST /auth/login` | 注册 `201`，库内 `password_hash` 前缀为 `$argon2id$v=19$`；登录 `200` 种下会话 Cookie，错密返回 `401 TKG_AUTH_INVALID_CREDENTIALS`。 |
| **T-03** | Tokeny SSO 完整授权回调、白名单深链参数保留与二次登录密钥轮换 | `login?next=/editor?tpl=finance-month-end-close%26proposalId=prp_01jex8k9m2p4q6r8s0t2%26evil=1`；桩 IdP 两次分别返回 `tk_first_1111` 与 `tk_second_2222` | 回调跳转精确保留 `/editor?proposalId=...&tpl=finance-month-end-close` 并剥离 `evil`；二次登录后 `ResolveTokenyGatewayCredential` 解密结果严格等于 `"tk_second_2222"`；登出响应含 `Clear-Site-Data: "cache", "storage"`。 |
| **T-04** | 无邮箱 SSO 会员合成占位邮箱全链路脱敏 | `member.id=10086` 无邮箱，库内生成 `tokeny-10086@sso.tokeny.local`（`email_is_synthetic=1`） | 请求 `/api/v1/auth/bootstrap` 与 `/api/v1/workspaces/{id}/members`，响应 JSON 原始字节流正则匹配 `@sso\.tokeny\.local` 命中数 `== 0`，`emailDisplay == "Tokeny 统一账号"`。 |
| **T-05** | 工作空间创建与四级角色权限交集判定 | 创建团队空间，依次添加 `admin`、`member`、`viewer` 成员并分别调用写任务与改空间设置接口 | `OnWorkspaceCreatedTx` 钩子在同一事务执行；`member` 可写任务但 `PATCH /workspaces/{id}` 返 `403`；`viewer` 读 `200`、写任务返 `403 TKG_AUTH_INSUFFICIENT_SCOPE`。 |
| **T-06** | Scoped API Key 最小权限求交、MCP 单空间绑定与显式 `private:access` | 签发含 `mcp:invoke` 但 `workspaceId=""` 的密钥；再绑定单空间签发 Key A（无私密）与 Key B（含 `private:access`） | 缺 `workspaceId` 的 MCP 密钥被拒返 `422 TKG_AUTH_MCP_KEY_REQUIRES_WORKSPACE`；Key A `AllowPrivateVault == false`；Key B `AllowPrivateVault == true`。 |
| **T-07** | `L3` 高危删除空间 / 销毁本人私密库与 `ConfirmToken` 同事务核销 | `owner` 核销删除空间；成员核销 `POST .../privacy/purge-private-vault`；另测业务事务失败时票据状态 | 正常核销返 `200`，仅本人 `private` 数据被物理清空且 `team` 数据 `0` 损；若业务事务中途报错回滚，`tkg_confirm_tokens.consumed_at_ms` 同步回滚为 `NULL`。 |
| **T-08** | `X-Idempotency-Key` 正常写接口精确重放 | 带 `X-Idempotency-Key: idem_create_ws_0001` 连续两次发送相同 `POST /api/v1/workspaces` | 两次均返回相同 `201` 与同一 `workspace.id`（库内仅新增 1 行空间），第二次响应带 `X-Idempotency-Replayed: true`。 |
| **T-09** | SQLite WAL 与 MySQL 8.0 双擎迁移与篡改校验 | 在 SQLite 与 MySQL 8.0 分别运行两次 `MigrateUp`；随后人为篡改 `tkg_schema_migrations.checksum_sha256` 重启 | 前两次幂等 `0` 报错，9 张表外键与 `CHECK` 约束生效；篡改摘要后启动器立即返回 `checksum mismatch` 错误拒绝启动。 |
| **T-10** | `standalone` 显式配置 `TKG_PHASEGRID_ALLOW_HOSTS=127.0.0.1:8092` | `safenet` 请求本机 `http://127.0.0.1:8092/api/v1/health` 与未授权端口 `http://127.0.0.1:6379` | `127.0.0.1:8092` 正常返回 `200`；未在白名单的本机 `:6379` Redis 端口被拦截返回 `TKG_AUTH_SSRF_BLOCKED`。 |

### 10.2 安全与越权对抗用例（`X-01 ~ X-08`）

| 用例编号 | 攻击向量模拟 | 恶意输入构造 | 期望安全拦截断言 |
| :---: | :--- | :--- | :--- |
| **X-01** | `cloud` 或开启 `SSOEnabled` 模式尝试本地注册密码后门绕过 | `TKG_MODE=cloud`（或 `TKG_SSO_ENABLED=true`）下调用 `POST /api/v1/auth/register` 与 `POST /api/v1/auth/login` | 100% 返回 `403 TKG_AUTH_LOCAL_DISABLED`，数据库 `tkg_users` 零本地账号写入。 |
| **X-02** | SSO 同名双 Cookie 走私、伪造 `X-Forwarded-Proto: http` 降级、`error=access_denied` 错 State 销态攻击 | HTTPS 配置下发 `X-Forwarded-Proto: http` + 无前缀 Cookie；或双同名 `__Host-tkg_sso_state`；或发 `?error=access_denied&state=wrong` | 静态配置拒绝动态降级返 `400`；双同名 Cookie 返 `400`；`access_denied` 错 `state` 返 `400` 且响应**绝不清除**原合法 `__Host-tkg_sso_state` Cookie。 |
| **X-03** | SSO 兑换响应伪造异源/带路径参数 `gatewayBaseUrl` 或 `rechargeUrl` | 模拟上游返回 `"gatewayBaseUrl": "https://user@api.tokeny-ai.com:9443/v1?x=1"` 与异源 `rechargeUrl` | `resolveTrustedGatewayURL` 与 `resolveTrustedRechargeURL` 全部拦截并强制回退至静态配置常量。 |
| **X-04** | `safenet` 复合 SSRF 与跨通道白名单借用攻击 | 设置 `HTTP_PROXY` 请求 `169.254.169.254`、`[::ffff:127.0.0.1]`、`[::ffff:0:127.0.0.1]`、`100.100.100.200`、`302` 跳板；以及在开启 `TKG_PHASEGRID_ALLOW_HOSTS=127.0.0.1:8092` 时通过出站 Webhook / BYOK 探测 `127.0.0.1:8092` | 全部攻击向量（含非序格桥客户端借用 `:8092` 白名单）**100% 被阻断** 返回 `403 TKG_AUTH_SSRF_BLOCKED`，靶机收到 TCP `SYN` 数 `== 0`。 |
| **X-05** | 默认 API Key / 跨空间 MCP 越权刺探个人私密保险箱与他空间数据 | 签发绑定 `wsp_A` 且未授 `private:access` 的 MCP Key，请求 `wsp_A` 私密任务或尝试访问 `wsp_B` | `wsp_A` 私密查询 `0` 行返回、创建私密项返 `403`；跨空间访问 `wsp_B` 直接被空间绑定校验阻断返 `403/404`。 |
| **X-06** | `L3 ConfirmToken` 跨空间/参数调包重放与 MCP Agent 自申领 | 申领 `wsp_A` 的确认令牌用于 `wsp_B` 或篡改 `params`；或用消费过的令牌重放；或用 `Bearer tkg_key_...` 申领令牌 | 跨空间/参数调包与重放均返 `403 TKG_AUTH_CONFIRM_INVALID`；API Key 申领直接返 `403 TKG_AUTH_AGENT_SELF_CONFIRM_FORBIDDEN`。 |
| **X-07** | 幂等双层物理熔断测试（`no-store` 头与响应体凭据正则拦截） | 带 `X-Idempotency-Key` 调签发密钥接口，并构造一个漏标 `SkipIdempotencyPersist` 但响应含 `"tk_test123"` 的模拟 Handler | 双层熔断器均命中并立即 `DELETE` 幂等行，直查 `tkg_idempotency_keys` 断言含凭据响应落盘行数 `== 0`。 |
| **X-08** | 跨租户 IDOR 篡改空间 ID、同租户低权限成员幂等键抢占与本机 DNS Rebinding | 租户 B 访问租户 A 空间；同租户 `viewer` U2 预先注册与 `owner` U1 相同的 `X-Idempotency-Key`；向 `127.0.0.1:8096` 发 `Host: evil.rebind.network` 写请求 | 跨租户返 `404`；因主键含 `actor_user_id`，U2 无法抢占或撞击 U1 的幂等执行；非法 `Host` 头或无确定性 `X-CSRF-Token` 请求 `100%` 返 `403`。 |

### 10.3 并发与极端边界用例（`C-01 ~ C-06`）

| 用例编号 | 并发 / 极端场景 | 压测参数与对抗条件 | 期望收敛断言 |
| :---: | :--- | :--- | :--- |
| **C-01** | SQLite 双池 50 并发读写混合压测 | `go test -race` 启动 25 个写协程（高频创建会话、递增空间 `rev`、嵌套 `ContextWithTx`）+ 25 个读协程（高频查成员与鉴权），持续 5 秒 | 总请求 > 10,000 次，错误数 `== 0`，**`SQLITE_BUSY` 计数 `== 0`**，无 `-race` 数据竞争告警。 |
| **C-02** | 同一 `L3 ConfirmToken` 20 并发瞬时抢占核销 | 使用 `sync.WaitGroup` + 起跑屏障同时发起 20 个携带同一有效 `ConfirmToken` 的 `L3` 请求 | 精确 **`1` 个请求成功（`200`）**，其余 **`19` 个全部返回 `403 TKG_AUTH_CONFIRM_INVALID`**，`L3` 副作用仅执行 1 次。 |
| **C-03** | 同一 `X-Idempotency-Key` 10 并发瞬时到达 | 10 个协程在同一毫秒携带相同 `X-Idempotency-Key` 与相同 Body 请求新建空间（模拟慢事务 `20ms`） | 首个抢锁请求返回 `201`，并发期间到达的请求返回 `409 TKG_AUTH_IDEMPOTENCY_IN_FLIGHT (retryable=true)`，完成后重试返回缓存的 `201`，库内仅创建 `1` 个空间。 |
| **C-04** | `ContextWithTx` 三层跨服务嵌套部分失败原子回滚 | `CreateWorkspace` -> `AddOwnerMember` -> 模拟 `OnWorkspaceCreatedTx` 钩子第 3 步返回错误 | 最外层事务完整 `Rollback`，`tkg_workspaces` 与 `tkg_workspace_members` 零孤儿脏行残留。 |
| **C-05** | 双 `owner` 并发互删对方 `owner` 角色防写偏斜保护 | 空间仅有 Owner A 与 Owner B，在 MySQL 8.0 `REPEATABLE READ` 与 SQLite 下两人同一时刻并发发起将对方降为 `member` | 事务首句 `LockParentRow("tkg_workspaces")` 串行化并发修改：至多 `1` 人降权成功，后获锁事务读取最新状态返回 `409 TKG_AUTH_LAST_OWNER_PROTECTED`，零写偏斜无主空间。 |
| **C-06** | 成员移出空间本机 `< 5ms` 与跨 Pod `acl_rev` `<= 250ms` 强断测试 | 启动 2 个共享同一数据库的实例 Pod-1 与 Pod-2：成员 M 连在 Pod-2 WS 上，管理员在 Pod-1 调 `DELETE /members/{M}` | 本机连接 `< 5 ms` 强断；Pod-1 提交递增 `acl_rev` 后，Pod-2 在 **`<= 250 ms`** 内巡检捕获 `acl_rev` 变化，驱逐角色缓存并以关闭码 `4403` 强断 M 的 WS 连接。 |

---

## 11. 缺口收口、假设与待定事项（G / Q 追踪表）

### 11.1 已消解的跨文档契约差异（`G1 ~ G7`）

| 编号 | 早期潜在歧义点 | 最终冻结收口裁决 | 对齐文档 |
| :---: | :--- | :--- | :---: |
| **G1** | `tkg_workspace_members`、`tkg_confirm_tokens`、`tkg_idempotency_keys` 的主键形态如何防跨用户抢占且免冗余 ULID？ | 严格执行《03》§4.1 `v1.1.0`：分别采用 `(workspace_id, user_id)`、`token_hash`、**`(tenant_id, actor_user_id, idempotency_key)`** 作为物理主键，既消除无效二级索引，又从主键层根除同租户低权限成员抢占管理员幂等键的 DoS 向量。 | `《03》§4.1`、`D08` |
| **G2** | Tokeny SSO 返回的 `tk_...` 密钥能否缓存在进程内存中减少查库？ | **严禁跨请求缓存旧明文密钥**。依据 `sso-integration.md` §2.4，每次重新登录旧密钥即被上游撤销；采用每次 AI 调用时按主键点查 `tkg_users` 实时 AES-GCM 解密（总开销 `< 0.2 ms`），彻底根除 K8s 多 Pod 缓存陈旧密钥导致上游 `401` 的隐患。 | `《05》§3.1`、`D06` |
| **G3** | 本地回环联调 `序格 PhaseGrid` (`127.0.0.1:8092`) 白名单是否会被出站 Webhook / BYOK 借道探测？ | `AllowedHostPorts` **仅注入 `D05` `PhaseGridBridge` 专用 `safenet` 实例**（且 `cloud` 模式物理忽略），出站 Webhook / ICS / BYOK 客户端一律传 `nil`，同时所有模式硬封禁 `169.254.0.0/16` 与 `100.64.0.0/10`。 | `《03》§4.5`、`D05`、`D06` |
| **G4** | 用户在 Cursor / Claude Desktop 配置 MCP API Key 时如何防跨空间与私密库泄露？ | **双重物理隔离**：① 凡含 `mcp:invoke` 的 API Key 强制绑定非空单一 `workspace_id`；② 默认 `allow_private_vault = 0`，仅用户显式二次勾选 `private:access` 时置 `1`。 | `《03》§4.3–§4.4`、`D02`、`D06` |
| **G5** | `tkg_users` 中 `tokeny_api_key_enc` 与 `tkg_tenants.owner_user_id` 在创建瞬间的循环外键问题如何处理？ | `tkg_tenants.owner_user_id` 声明为 `VARCHAR(32) NULL DEFAULT NULL`（不在 `tkg_tenants` 建反向物理外键环），新租户开通在同一事务内先插 `tkg_tenants`、再插 `tkg_users`、最后 `UPDATE tkg_tenants SET owner_user_id = ?`，双擎 `FOREIGN KEY` 零循环报错。 | `《03》§4.2` |
| **G6** | AAD（附加认证数据）跨用户密文移植风险如何封闭？ | `AES-256-GCM` 加密 `tk_...`（以及 `D05` 加密 `phg_key_...`）时统一强制绑定 `tenant_id + ":" + owner_id` 作为 GCM `additionalData`，任何跨行拷贝密文均触发 GCM Tag 校验失败。 | `D05`、`D06` |
| **G7** | K8s 多副本无状态部署下，管理员在 Pod A 踢出离职成员，如何切断其连在 Pod B 上的 WebSocket？ | `tkg_workspaces` 专设权限纪元列 `acl_rev`；成员/密钥吊销同事务 `acl_rev + 1`，本机 `< 5ms` 同步调 `RevokePrincipal`，兄弟 Pod `WorkspaceRoom` 每 `250ms` 批量巡检活跃房间 `acl_rev` 即时失效缓存并踢线，无需引入外部 Redis Pub/Sub。 | `《03》§4.4`、`D04`、`D08` |

### 11.2 待验证假设与后续迭代边界（`Q-1 ~ Q-4`）

| 编号 | 待验证事项 / 边界假设 | 验证里程碑与验证方式 | 兜底预案 |
| :---: | :--- | :--- | :--- |
| **Q-1** | `modernc.org/sqlite` 在 Windows NTFS 与 Linux Container OverlayFS 下 50 并发混合读写 + 审计链推进尾延迟 | **M0 `POC-4`**：在真实工作区双环境跑 50 并发混沌基准测试，采集 `P50/P95/P99` 与 `SQLITE_BUSY` 计数。 | 若低速磁盘 `fsync` 偶发毛刺，启用写事务微批合并（Group Commit 窗口 `2 ms`）并将审计读与业务读走 4 路 `readPool` 分流。 |
| **Q-2** | 生产环境 `go-server` `AUTH_SSO_CLIENTS_JSON` 注册 `clientId: "taskgrid"` 精确回调白名单联调 | **M4 上线前部署清单**：核对 `https://taskgrid.tokeny-ai.com/api/v1/auth/sso/callback` 与 `TKG_SSO_CLIENT_SECRET` 逐字节一致。 | `deploy/` 提供一键配置自检脚本校验 `GET /api/v1/auth/sso/client` 返回 `200 OK`。 |
| **Q-3** | `Argon2id`（`m=64MiB`）在 `standalone` 低配 `256MiB` 容器内高并发恶意登录下的内存峰值 | **M1 单测与限流验证**：限制进程内同时计算的 Argon2id 信号量槽位 `maxConcurrentArgon2 = 2`（超额排队或触发 IP 限流 `429`）。 | 信号量硬上限 `2 × 64MiB = 128MiB`，确保绝不打穿 `256MiB` 容器内存限制。 |
| **Q-4** | 企业私有化版 `ext.IdentityProvider` 对接内网企微/飞书扫码与 LDAP 组角色自动映射 | **Enterprise 商业插件里程碑**：开源核心仅暴露 `ext.IdentityProvider` 标准接口与测试 Mock，不引入重型 LDAP/SAML 依赖包。 | 保持开源单二进制体积 `<= 19.0 MiB` 零膨胀。 |
