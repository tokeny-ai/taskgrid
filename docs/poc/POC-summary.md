# 事格 TaskGrid — M0 四大核心硬骨头 POC 实测总览（R-P3A 红队收口版）

> **基准环境**：`Windows/amd64` · `Go 1.26.4` (`CGO_ENABLED=0`) · `Intel(R) Core(TM) Ultra 9 185H`  
> **红队门禁状态**：已完整执行 **Review Gate R-P3 关卡 A**（算法对抗边界审查官 + 性能与基准反作弊复核官），全部 `7` 项 `P0` 与 `11` 项 `P1` 发现均已完成外科手术代码修复、回归单测补齐与同源全规模重测，全仓包 **100% PASS**。

| POC 编号 | 核心硬骨头与详细报告 | 同源完整夹具实测（`benchmem` + 分位） | 门禁判定 |
| :---: | :--- | :--- | :---: |
| **POC-1** | [双语零回溯快录与法定调休 RRULE](./POC-1-双语快录词法器与法定调休RRULE压测报告.md) | 120B 快录 **`1.74 μs/op` (`1 allocs/op`, `P99=7.60 μs`)**；1,000 条月度调休规则 × 365 天 **`0.673 ms/op`**（`< 1.0 ms`）；改期整短语跳过、`BYSETPOS=255`、12 月 52 周一、`IsWorkday` 防越界全过 | **PASS** |
| **POC-2** | [96-bit 位图 15m 时间块与 HLC 因果合并](./POC-2-位图15m时间块求解与HLC合并压测报告.md) | 500 任务 + 200 障碍 + 独立校验器 **`0.199 ms/op` (`P95=1.01 ms`, `batch=1`)**；50 人×14 天空闲求交 **`1.35 μs/op` (`1 allocs/op`)**；64-bit 精确成员掩码部分法定人数 + HLC 交换律/结合律/防倒退 **`2.28 μs/op`** | **PASS** |
| **POC-3** | [序格 PhaseGrid 双向执行桥与防回环账本](./POC-3-序格PhaseGrid双向桥防回环与7态跳板压测报告.md) | 2,000 任务 Gzip (`36 KB`) 根级语法感知解码+WBS 真深度校验 **`2.47 ms/op` (`P50=2.06 ms / P95=3.54 ms`)**；Webhook 全非去重真路径 **`3.24 μs/op`**；7 态跳板+摘要 **`171.5 ns/op` (`1 allocs/op`, `P99=432 ns`)**；50 轮混沌 **`0` 回环** | **PASS** |
| **POC-4** | [零 Chrome 300 汉字矢量 PDF 与并发审计](./POC-4-零Chrome矢量手账PDF与SQLite并发审计压测报告.md) | 284 唯一汉字+ASCII 300+ 字形零豆腐块无水印手账 PDF **`82.4 KB` (`< 100 KB`, `6.09 ms/op`, `P99=16.55 ms`, `batch=1`)**；SQLite WAL 50 协程 250 写事务 **`0 SQLITE_BUSY`** + 250 条连续 HMAC 审计链；CSV BOM/NUL/ZWSP 防注入通过 | **PASS** |
| **全量二进制** | `CGO_ENABLED=0 go build -tags timetzdata -trimpath -ldflags="-s -w"`（内嵌 React 19 + 字体子集 + SQLite/MySQL + 时区库） | 静态单文件 **`15.29 MiB` (`16,032,768 B`)**（严格低于 `19.0 MiB` 体积门禁，留有 `3.71 MiB` 裕量） | **PASS** |
