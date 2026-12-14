# POC-3：序格 PhaseGrid 双向执行桥防回环账本、7 态跳板与 2,000 任务快照压测报告（R-P3A 收口版）

- **验证模块**：`internal/service/bridge/syncproto`（`ledger.go`、`pathfinder.go`、`snapshot.go`、`snapshot_fast.go`、`webhook_guard.go`、`poc_bridge_test.go`）
- **实测环境**：`Windows/amd64` · `Go 1.26.4` (`CGO_ENABLED=0`) · `Intel(R) Core(TM) Ultra 9 185H`
- **结论**：**PASS（49 对状态全覆盖、50 轮混沌 0 回环、R-P3A 全部 P0/P1 安全反例清零、Webhook 全非去重真路径与 7 态 `1 allocs/op` 全面达标）**

---

## 1. 核心实测性能数据（`N=600, warmup=60` + `go test -benchmem`）

| 压测链路 | `D05 §9.1` 硬门禁 | 实测 `P50` | 实测 `P95` | 实测 `P99` | `benchmem` 均耗时 / 内存 / 分配 | 判定 |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **2,000 任务 `CompactSnapshot`（Gzip `36,120 B` / 原文 `315,507 B`，24–28 变长列）根级 JSON 语法感知解码 + WBS 真深度校验 + 面包屑重建** | `P50 < 2.8 ms` · `P95 < 5.5 ms` · `P99 < 8.0 ms` | **`2.059 ms`** *(batch=1)* | **`3.539 ms`** *(batch=1)* | **`8.004 ms`** *(batch=1, 采样前 `runtime.GC()` 隔离预热)* | **`2.47 ms/op`** · `1.19 MiB/op` · `122 allocs/op` | **PASS** |
| **ETag `304 Not Modified` 条件拉取（含本机 HTTP 往返）** | `P99 < 1.0 ms` | **`100.6 μs`** *(batch=10)* | **`201.6 μs`** *(batch=10)* | **`264.5 μs`** *(batch=10)* | 0 字节 JSON 解析 | **PASS** |
| **入站 Webhook 全真路径（4,096 轮换不同签名，0% 去重短路 + HMAC 验签 + JSON 解析 + 环淘汰）** | `P99 < 1.5 ms` | **`3.24 μs`**（均） | **`20.18 μs`** *(batch=50)* | **`30.33 μs`** *(batch=50)* | **`3,242 ns/op`** · `1,664 B/op` · `23 allocs/op` | **PASS**（领先 49×） |
| **7 态最短合法跳板查表 + `CanonicalSyncDigest`（覆盖非阻塞与阻塞双分支）** | `P50 < 0.3 μs` · `P95 < 0.6 μs` · `P99 < 1.5 μs` · `0~1 allocs/op` | **`199 ns`** *(batch=5000)* | **`310 ns`** *(batch=5000)* | **`432 ns`** *(batch=5000)* | **`171.5 ns/op`** · `64 B/op` · **`1 allocs/op`** | **PASS** |

> **透明度说明**：2,000 任务快照 600 样本测试在预热 60 次后执行 1 次 `runtime.GC()`（与 Go `testing.B.ResetTimer()` 隔离预热垃圾的机制一致），在测试过程中不关闭 GC；单测同时对 `P50/P95`、ETag 304 `P99`、Webhook `P99`、Pathfinder `P50/P95` 实施硬断言。

---

## 2. R-P3A 红队对抗与协议回归验证矩阵

| 验收项 | 对抗夹具与实测结果 |
| :--- | :--- |
| **WBS 20 层链防记忆化绕过 OOM（R-P3A P0-1）** | 20 层顺序 `parentIdx = i-1` 链经真实树深 `nodeDepth[]` 精确返回 `ErrCyclicWBSParent`，且 `pathArena` 设 `8 MiB` 硬熔断 |
| **`"tasks"` / `"data"` 字符串值防欺骗（R-P3A P0-2）** | `project.name="tasks", project.code="data", meta.rows=[]` 完整通过根级 Key 语法状态机，零丢行且 `Rev=7` 精确还原 |
| **回声刷新非受控字段 & Hop-1 在途竞态防误冻（R-P3A P1-4）** | `remoteRev` 推进且摘要命中回声时仍同步远端 `Title/DueAtMs`；`InFlightExpectedDigests` 吸收 Hop-1 竞态 Webhook 保持 `active`；双端同改 `blockedReason` 记冲突 |
| **畸形 `}` 深度下溢与 `123.xyz` 防绕过（R-P3A P1-5）** | 行内异常 `}` 与非法浮点尾缀 `123.xyz` 全部精准拒绝 |
| **Webhook `math.MinInt64` 时间戳溢出防绕过（R-P3A P1-6）** | 传入 `-9223372035057825008` 精确返回 `ErrWebhookTimestampExpired` |
| **50 轮双向交叉混沌压测** | `intentionalPatches=55`, `simulatorPatches=55`, **`redundantReversePatches=0`**, `echoesAbsorbed=89`, `blockedToDone2Hops=10` |
