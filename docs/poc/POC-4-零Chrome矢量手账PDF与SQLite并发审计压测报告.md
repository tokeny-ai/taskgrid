# POC-4：零 Chrome 300 汉字矢量手账 PDF、防注入编解码与 SQLite WAL 并发审计压测报告（R-P3A 收口版）

- **验证模块**：`internal/service/codec`（`fonts.go`、`ttf_subset.go`、`pdf_writer.go`、`csv_safe.go`、`ics_stream.go`、`codec_poc4_test.go`）与 `internal/platform/db`（`db.go`、`migrations.go`、`db_test.go`）
- **实测环境**：`Windows/amd64` · `Go 1.26.4` (`CGO_ENABLED=0`) · `Intel(R) Core(TM) Ultra 9 185H`
- **结论**：**PASS（300 字级无水印矢量 PDF `< 100 KB` & `< 35 ms`、零豆腐块自动采字、CMap `<=100` 分块、32 协程并发安全、SQLite WAL 50 并发 `0 SQLITE_BUSY` 全部达标）**

---

## 1. 核心实测性能数据（同源 284 唯一汉字 + ASCII 300+ 字形完整夹具）

| 压测链路 | `D04/D08 §9.1` 硬门禁 | 实测 `P50` | 实测 `P95` | 实测 `P99` | 产物体积 / `benchmem` | 判定 |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **每日 15m 时间块手账矢量 PDF（A4 竖版无水印，284 唯一汉字 + ASCII 300+ 字形，两阶段零漏字收集，`N=200 batch=1`）** | `P99 < 35.0 ms` · 体积 `< 100.0 KB` | **`5.052 ms`** *(batch=1)* | **`10.526 ms`** *(batch=1)* | **`16.547 ms`** *(batch=1)* | **`84,365 B` (`82.4 KB`)** · **`6.09 ms/op`** | **PASS** |
| **团队执行周报矢量 PDF（A4 横版无水印）** | 体积 `< 100.0 KB` | — | — | — | **`38,643 B` (`37.7 KB`)** | **PASS** |
| **SQLite WAL 50 并发协程排队 × 5 写事务（250 条连续 HMAC 审计链）** | **`0 SQLITE_BUSY`** · 1..250 零断链 | **`5.285 ms`** *(50 协程排队端到端)* | **`26.399 ms`** | **`35.656 ms`** | `250/250` 成功，**`SQLITE_BUSY == 0`** | **PASS** |
| **30 张 `tkg_*` 物理表迁移校验** | 精确 `30` 表 · 零方言违规 | `0.06 s` | — | — | SQLite 实库幂等迁移 + MySQL 8.0 DDL 静态方言与表数校验通过（MySQL 实库迁移见 M1 CI） | **PASS** |

---

## 2. R-P3A 安全、编码与许可证合规验证矩阵

| 验证项 | 实测结果 |
| :--- | :--- |
| **零豆腐块（`.notdef`）自动字形采集（R-P3A P1-7 / Bench P1-3）** | `pdfCanvas` 两阶段命令队列自动提取 `F1`/`F2` 实际绘制全部字符（含页脚、`"预估/进度/m"` 与截断省略号 `'…'`），`pf.gidCache` 仅缓存存在字形并限容 `16,384` |
| **ISO 32000-1 `/ToUnicode` CMap `<= 100` 分块与 32 协程并发** | 260+ 唯一字形验证切分为 `>= 3` 个 `beginbfchar` 块且每块 `<= 100`；32 协程并发渲染 0 竞态 0 报错 |
| **OWASP CSV 防绕过与空行 DoS 拦截（R-P3A P1-8）** | `\uFEFF=cmd`、`\x00=HYPERLINK`、`\u200B+SUM`、`\u3000=` 全部精准转义前置 `'`；1,005 行空 CSV 触发 `ErrCSVTooLarge` |
| **RFC 5545 `.ics` 75-octet UTF-8 折行** | 含中文与 4 字节 Emoji (`🚀🔥🎯`) 每物理行严格 `<= 75` 字节，展开逐字节 100% 还原 |
| **依赖许可证与单二进制预算（R-P3A P1-4）** | `THIRD-PARTY-LICENSES.md` 已补齐全部 5 Direct + 10 Indirect 编译期模块（零 CGO、零 Chromium、零 GPL/AGPL，明确标明 `go-sql-driver/mysql` MPL-2.0 原样链接受控例外）；最终单二进制 `<= 19.0 MiB` 门禁将在 M3 `cmd/taskgrid` 合流编译后实测验收 |
