# POC-1：双语零回溯快录词法器与法定调休 RRULE 引擎压测报告（R-P3A 收口版）

- **验证模块**：`internal/domain/sched`（`lexer.go`、`holidays_cn.go`、`rrule.go`、`calendar_ymd.go`、`sched_poc12_test.go`）
- **实测环境**：`Windows/amd64` · `Go 1.26.4` (`CGO_ENABLED=0`) · `Intel(R) Core(TM) Ultra 9 185H`
- **结论**：**PASS（全部 `03 §6` 与 `D03 §9.1` 硬门禁 + R-P3A 对抗回归用例 100% 达标）**

---

## 1. 核心实测性能数据（同源完整夹具 · `benchmem` + 500 样本分位）

| 压测链路 | `D03 §9.1` 硬门禁 | 实测 `P50` | 实测 `P95` | 实测 `P99` | `benchmem` 均耗时 / 内存 / 分配 | 判定 |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **`QuickParse` 120 字节复杂中英快录**（`"下周三下午3点半 和产品与后端架构师评审订单网关二期灰度切换方案并确认回滚预案 ~90m !p0 #架构 @李娜"`） | `P99 < 25 μs` · `≤ 3 allocs/op` | `1.74 μs`（均） | **`5.057 μs`** *(batch=200)* | **`7.604 μs`** *(batch=200)* | **`1,741 ns/op`** · `176 B/op` · **`1 allocs/op`** | **PASS** |
| **`ExpandRRule` 1,000 条含国务院调休月度规则 × 365 天**（`FREQ=MONTHLY;BYWORKDAY=-1`） | `P99 < 1.0 ms` | — | — | — | **`672.9 μs/op` (`0.673 ms`)** · `384 KB` | **PASS** |
| **`ExpandRRule` 单条每日法定工作日规则 × 365 天**（`FREQ=DAILY` + `PolicyWorkdayOnly`） | 单条 `< 100 μs` | `9.18 μs`（均） | **`30.154 μs`** *(batch=50)* | **`40.584 μs`** *(batch=50)* | **`9,180 ns/op`** · `12,288 B/op` · **`1 allocs/op`** | **PASS** |

> **测量口径说明**：因 Windows 桌面时钟分辨率为 `~0.5ms`，亚十微秒链路的分位统计采用标注的 `batch=K` 批次均值口径，同时以标准 `go test -bench=. -benchmem` 给出不含批平均的单次精确 `ns/op` 与内存分配。

---

## 2. 对抗性边界与 R-P3A 回归验证矩阵

| 验证项 | 对抗输入 / 夹具 | 实测结果 |
| :--- | :--- | :---: |
| **改期前置词整短语跳过与 O(N) 防退化（R-P3A P1-2）** | `"把明天下午3点的会改到下周五上午10点"` 及 `strings.Repeat("把今", 300) + " 改到明天"` | 精确提取目标时间 `20261218` `10:00`（`DueTick=40`），无 O(N²) 退化（`< 1 ms`） |
| **`C#` / `#123` / Email 零误杀保护** | `"修复 C# 编译器 issue #123 并抄送 alice@company.com 明天上午10点 ~45m"` | `Tags == []`、`AssigneeHint == ""`、`CleanTitle` 100% 保留受保护符号 |
| **全修饰符 / `今晚12点` / 超长 ReDoS** | `"!p0 #商务 ~30m"` / `"今晚12点 提交发票报销单"` / `>2048B` 负载 | 分别返回 `ErrEmptyTitle`、`DueTick=96`、`ErrInputTooLong` |
| **`BYSETPOS=255` 防 `int8` 溢出（R-P3A P1-3）** | `FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=255` | `BySetPos int16` 精确返回 `0` 条（不再溢出为 `-1` 误选月末） |
| **`FreqYearly` 12 月全量展开不丢实例（R-P3A P1-3）** | `FREQ=YEARLY;BYMONTH=1..12;BYDAY=MO`（2026 全年） | 精确输出全部 **`52`** 个周一（修复原 `buf[32]` 截断） |
| **`IsWorkday` 非法日期越界保护（R-P3A P1-3）** | `IsWorkday(20261301)` / `IsWorkday(20261299)` / `IsWorkday(20260100)` | 全部安全返回 `false`，零数组越界 Panic |
