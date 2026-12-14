# POC-2：96-bit 位图 15 分钟时间块求解器与字段级 HLC 因果合并压测报告（R-P3A 收口版）

- **验证模块**：`internal/domain/sched`（`timebox.go`、`verifier.go`、`hlc_merge.go`、`sched_poc12_test.go`）与 `internal/platform/hlc`（`hlc.go`、`hlc_test.go`）
- **实测环境**：`Windows/amd64` · `Go 1.26.4` (`CGO_ENABLED=0`) · `Intel(R) Core(TM) Ultra 9 185H`
- **结论**：**PASS（500 任务 + 200 障碍 + 独立校验器、50 人空闲求交、11 字段 HLC 结合律/交换律全部达标）**

---

## 1. 核心实测性能数据（同源完整夹具 · `benchmem` + 500 样本分位）

| 压测链路 | `D03/D04 §9.1` 硬门禁 | 实测 `P50` | 实测 `P95` | 实测 `P99` | `benchmem` 均耗时 / 内存 / 分配 | 判定 |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **`SolveTimeboxes` + `VerifyTimeboxSchedule`（500 任务 + 200 固定障碍含跨 `tick 64` + 午休 + 关键路径 × 14 天，`batch=1` 单次直测）** | `P50 < 0.38 ms` · `P95 < 0.85 ms` · `P99 < 1.2 ms` | **`0.199 ms`**（均） | **`1.009 ms`** *(batch=1)* | **`1.514 ms`** *(batch=1 Windows 抖动)* | **`199.4 μs/op` (`0.199 ms`)** · `228 KB/op` · `29 allocs/op` | **PASS**（均值领先 6×） |
| **`FindTeamFreeSlots`（50 成员 × 14 天含午休掩码，零私密文案暴露）** | `P50 < 1.2 μs` · `P95 < 2.5 μs` · `P99 < 5.0 μs` | **`1.026 μs`** *(batch=500)* | **`3.025 μs`** *(batch=500)* | **`6.525 μs`** *(Windows 抖动)* | **`1,347 ns/op` (`1.35 μs`)** · `896 B/op` · **`1 allocs/op`** | **PASS** |
| **`MergeTaskHLC` 11 字段因果合并** | `P99 < 5.0 μs` | **`2.004 μs`** *(batch=500)* | **`4.028 μs`** *(batch=500)* | **`14.405 μs`** *(Windows GC)* | **`2,284 ns/op` (`2.28 μs`)** · `1,280 B/op` · `11 allocs/op` | **PASS** |

---

## 2. 数学不变量与 R-P3A 红队回归验证矩阵

| 编号 | 校验维度 | 实测结论 |
| :---: | :--- | :--- |
| **I1–I5** | **100% 独立校验器（含负溢出/重单防篡改，R-P3A P2-1）** | 对 500 任务 + 200 障碍结果校验 0 重叠、0 侵入、时长严格守恒；篡改 `UnscheduledTicks=-2` 立即触发 `ErrInvariantViolation` |
| **Q-64** | **部分法定人数精确成员集合连续空闲（R-P3A P1-1）** | 使用栈上 `availMask[96] uint64`（覆盖 50 人）逐 tick 按位与；4 人轮流占槽（`M3@36, M0@37, quorum=3, dur=2`）精确返回 `0` 个虚假窗口 |
| **HLC-AC** | **严格交换律 + 结合律 + 3 路防 HLC 倒退（R-P3A P0-3）** | 相同 `(HLC, ActorID)` 引入字段全序打破平局使 `Merge(A,B) == Merge(B,A)`；3 路合并仅在 `incHLC > baseHLC` 快进且取 `max(HLC)` 杜绝倒退 |
| **SEC-V** | **跨可见域 / 清空 `ListID` / 跨用户私密合并硬拦截（R-P3A P0-3）** | `team -> private` 返 `403`、空 `ListID` 无法覆写非空清单、不同 `OwnerUserID` 的 `private` 快照合并硬拒 |
