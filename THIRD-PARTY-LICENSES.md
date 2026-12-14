# Third-Party Open-Source Software Notices & License Attribution

事格 TaskGrid (`taskgrid`) 严格遵守宽松开源许可白名单（零 GPL / AGPL / LGPL / SSPL 组件，零 CGO 依赖）。以下是本项目直接引用的第三方依赖与内嵌字体许可声明：

## 1. Go Dependencies

### 1.1 Direct Modules

| Module | License | Usage & Notes |
| :--- | :--- | :--- |
| `modernc.org/sqlite` | BSD-3-Clause | 纯 Go 零 CGO SQLite 3 嵌入式存储引擎（https://gitlab.com/cznic/sqlite） |
| `github.com/go-sql-driver/mysql` | **MPL-2.0（原样链接受控例外）** | 纯 Go MySQL 8.0 数据库驱动（https://github.com/go-sql-driver/mysql）。本项目以标准 Go Module 方式**原样链接、未修改该库任何源码文件**，依据 Mozilla Public License 2.0 §1.7 & §3.3 文件级弱 Copyleft 条款与本项目许可证完全兼容；上游源码可直接从上述官方仓库获取。 |
| `github.com/coder/websocket` | ISC | 标准 `net/http` 轻量 WebSocket 库（https://github.com/coder/websocket） |
| `golang.org/x/crypto` | BSD-3-Clause | Argon2id、HKDF-SHA256、AES-256-GCM 密码学原语 |
| `golang.org/x/image` | BSD-3-Clause | `font/sfnt` TrueType 字形解析与矢量度量计算 |

### 1.2 Compiled Indirect Go Modules (Transitive Dependencies)

| Module | License | Transitive Source |
| :--- | :--- | :--- |
| `filippo.io/edwards25519` | BSD-3-Clause | `github.com/go-sql-driver/mysql` |
| `github.com/dustin/go-humanize` | MIT | `modernc.org/sqlite` |
| `github.com/google/uuid` | BSD-3-Clause | `modernc.org/libc`（Linux / macOS 编译目标） |
| `github.com/mattn/go-isatty` | MIT | `modernc.org/libc` |
| `github.com/ncruces/go-strftime` | MIT | `modernc.org/sqlite` |
| `github.com/remyoudompheng/bigfft` | BSD-3-Clause | `modernc.org/mathutil` |
| `golang.org/x/sys` | BSD-3-Clause | `golang.org/x/crypto` / `modernc.org/libc` |
| `golang.org/x/text` | BSD-3-Clause | `golang.org/x/image` |
| `modernc.org/libc` | BSD-3-Clause | `modernc.org/sqlite` |
| `modernc.org/mathutil` | BSD-3-Clause | `modernc.org/sqlite` |
| `modernc.org/memory` | BSD-3-Clause | `modernc.org/sqlite` |

## 2. Embedded Font Assets

- `internal/service/codec/assets/tkg_sans_regular.ttf.gz` & `tkg_sans_bold.ttf.gz`
  - **License**: SIL Open Font License, Version 1.1 (`SIL OFL-1.1`, 完整许可证全文随附于 `internal/service/codec/assets/OFL.txt`)。已剥离保留字体名（RFN），专供无外部浏览器/无系统字体容器环境下动态子集化直出中文矢量 PDF。

## 3. Frontend Dependencies (`web/`)

- `react`, `react-dom`, `react-router-dom` — MIT License
- `lucide-react` — ISC License
- `tailwindcss`, `@tailwindcss/vite`, `@vitejs/plugin-react`, `@types/react`, `@types/react-dom`, `vite`, `typescript` (build-time devDependencies) — MIT / Apache-2.0 License
