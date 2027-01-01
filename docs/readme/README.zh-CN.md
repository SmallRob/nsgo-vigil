<p align="center">
  <img src="../assets/icon.png" alt="Vigil 图标" width="112">
</p>

<h1 align="center">Vigil</h1>

<p align="center">
  <strong>把「个人电脑优化」和「服务器监控」放进同一个原生桌面应用，并附带可选的网页控制台与 SSH 主机视图。</strong>
</p>

<p align="center">
  <a href="../../README.md">English</a> |
  <strong>简体中文</strong>
</p>

<p align="center">
  <a href="https://github.com/SmallRob/nsgo-vigil/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/SmallRob/nsgo-vigil/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/SmallRob/nsgo-vigil/releases"><img alt="最新发布" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-vigil?sort=semver"></a>
  <a href="../../LICENSE"><img alt="许可证" src="https://img.shields.io/github/license/nsgo-dev/nsgo-vigil"></a>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go&logoColor=white">
  <img alt="Python" src="https://img.shields.io/badge/Python-3.10%2B-3776AB?logo=python&logoColor=white">
</p>

Vigil 是基于 [NSGo](https://github.com/nsgo-dev/nsgo) 构建的原生桌面应用，把通常需要两套工具才能完成的事情合在一起：

- **本机**——面向 Windows、macOS 与 Linux 桌面（含统信 UOS、麒麟 Kylin）的垃圾清理、内存整理、可逆系统优化、开机自启管理、进程管理和环境诊断。
- **服务器**——本机服务器的实时资源监控、趋势回放、应用使用时长与系统诊断，以及只读 SSH 远程 Linux 主机监控和浏览器网页控制台。

两部分共用同一套外壳：同一个窗口、侧栏、主题切换、托盘图标和设置弹窗。无需账号、无遥测、不预置默认密码。


## 界面截图

| 桌面端 · 服务器总览 | 网页版 · 总览 |
| --- | --- |
| ![Vigil 桌面端 · 服务器总览](../../docs/assets/screenshots/desktop-fleet-overview.png) | ![Vigil 网页版 · 总览](../../docs/assets/screenshots/web-overview-dark.png) |

| 网页版 · 实时监控 | 网页版 · 趋势回溯 |
| --- | --- |
| ![Vigil 网页版 · 实时监控](../../docs/assets/screenshots/web-realtime-dark.png) | ![Vigil 网页版 · 趋势回溯](../../docs/assets/screenshots/web-trends-dark.png) |

<sub>截图使用合成演示数据（主机名 `demo-server` 与示例进程）。</sub>

## 功能

### 桌面端 · 本机

- **总览**：内存、磁盘、开机自启、最近清理的概览卡片，以及一键优化入口。
- **系统清理**：临时文件、浏览器缓存、更新缓存、回收站等可清理空间的分类明细；整理内存工作集；可选定时自动清理；任何清理动作执行前都会弹窗确认。
- **系统优化**：按平台整理的优化项（Windows 注册表/视觉效果、macOS defaults、Linux 桌面优化），每一项都可以单独还原。
- **进程与自启**：可排序的进程列表（CPU/内存占用），结束进程前需要确认；开关开机自启项，无需手工编辑系统文件。
- **环境诊断**：汇总系统版本、硬件、权限与工具可用性，便于反馈问题。

### 桌面端 · 服务器机群

- **总览与实时监控**：内存环形仪表、CPU/内存/磁盘/网络图表、逐核 CPU 条、按 CPU/内存/IO 排序的进程榜，以及实时告警。
- **趋势回溯**：分钟级历史、高负载自动快照，以及任意历史时间点的回放。
- **应用时长**：前台应用使用时间线，支持按小时和按天统计。
- **系统诊断**：崩溃/无响应汇总，以及开关机、睡眠唤醒、系统更新和 Vigil 动作的时间线。
- **顶栏机群控件**：切到服务器页面时，顶栏会切换为主机选择、自动守护开关和连接状态；桌面端可按需启动随仓库附带的本地服务端。

### 服务端与网页版

- **内置 FastAPI 服务**：SQLite（WAL）存储、后台采样引擎、数据保留策略，以及可选的 CPU 门控自动清理。
- **网页控制台**：深色/浅色主题、管理员密码锁屏（没有默认密码）、SSE 实时推送，以及与桌面端一致的实时监控 / 趋势回溯 / 应用时长 / 系统诊断视图。
- **SSH 远程 Linux 主机**：自包含的只读探针，一次往返采集整机与逐核 CPU、内存/交换区/缓存、根分区、网络、磁盘 IO、进程和监听端口。主机与凭据保存在 env 文件里，API 永不返回凭据。
- **远程 Agent 上报**：`POST /api/agent/ingest` 可接收轻量 agent 推送的采样，可选共享口令校验。

## 平台支持

| 组件 | Windows | macOS | Linux |
| --- | --- | --- | --- |
| 桌面端（NSGo） | x64 | Apple silicon | x64 |
| 本机优化功能 | 支持 | 支持 | 支持（UOS / 麒麟 / 通用发行版） |
| 服务器监控与网页版 | 支持 | 部分支持 | 部分支持 |

服务端的 Windows 深度指标（提交内存、句柄、进程 IO、前台应用时长、事件日志诊断）通过 `psutil`/`ctypes` 调用系统接口；Linux 与 macOS 上仅启用可移植的采集子集。安装 `paramiko` 后，任意服务端主机都可以通过 SSH 监控远程 Linux 主机。

## 安全与隐私

- **数据留在本地**：配置、采样、快照和日志都写入 `$VIGIL_HOME`（默认 `~/.vigil`），不会上传。
- **没有默认密码**：在设置中配置管理员密码或设置环境变量 `VIGIL_ADMIN_PASSWORD` 之前，网页锁定功能保持不可用；密码只保存在本地，API 不会回显。
- **远程只读**：SSH 采集只运行固定的只读 POSIX 探针，不能从 Vigil 对远程主机执行清理或结束进程。
- **操作前确认**：整理内存、清理垃圾、结束进程都会二次确认；清理不会触碰受保护的系统进程和用户文档。
- **凭据不入库**：`remote.env`、`settings.json`、数据库和日志都被 `.gitignore` 忽略，也不会打进发布包。

## 安装与运行

### 桌面端

预编译包发布在 [Releases](https://github.com/SmallRob/nsgo-vigil/releases)。从源码构建需要 Go 1.27.5（仓库是 Go workspace，NSGo v0.8.0 通过 `apps/vigil/go.mod` 的 tool 指令锁定）：

```bash
go test ./apps/vigil/...
cd apps/vigil
go tool nsgo build -target windows_x64     # 可选 windows_x64 | macos_arm64 | linux_x64
```

产物位于 `apps/vigil/dist/Vigil-<version>-<target>/`。

首次启动时，桌面端会在仓库内查找 `apps/server/main.py`（或可执行文件旁的 `server/` 目录）。如果服务端未运行，服务器页面会提示并用服务端目录中的 Python 环境启动它。

开发时常用环境变量：

| 变量 | 说明 |
| --- | --- |
| `VIGIL_PAGE` | 启动页，如 `local:overview`、`fleet:overview` |
| `VIGIL_CONFIG_DIR` | 桌面端配置/日志目录（Windows 默认 `%APPDATA%\Vigil`） |
| `VIGIL_SERVER_DIR` | 显式指定 `apps/server` 路径 |
| `VIGIL_API_URL` | 让桌面端服务器页面连接已运行的服务端 |
| `VIGIL_NO_LAUNCH` | 不自动拉起服务端（测试用） |

### 服务端与网页版

需要 Python 3.10+。

```bash
cd apps/server
python -m venv .venv
# Windows: .venv\Scripts\activate    macOS/Linux: source .venv/bin/activate
pip install -r requirements.txt
python main.py --host 127.0.0.1 --port 8752
```

打开 <http://127.0.0.1:8752/>。如需让内网其他机器访问，可改为 `--host 0.0.0.0`（或在设置里修改 `server_host`），并先配置管理员密码。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `VIGIL_HOME` | `~/.vigil` | 数据目录（`data/vigil.db`、`data/settings.json`、`data/remote.env`、`logs/`） |
| `VIGIL_ADMIN_PASSWORD` | 未设置 | 网页锁屏的管理员密码（优先于设置中保存的值） |
| `VIGIL_REMOTE_ENV` | `$VIGIL_HOME/data/remote.env` | SSH 主机清单文件 |

### 远程 Linux 主机（可选）

在 `$VIGIL_HOME/data/remote.env` 中新增主机：

```dotenv
REMOTE_WEB1_NAME=web-01
REMOTE_WEB1_HOST=192.0.2.10
REMOTE_WEB1_USER=ops
REMOTE_WEB1_PASSWORD=change-me
REMOTE_WEB1_PORT=22
REMOTE_WEB1_GROUP=prod
REMOTE_WEB1_ENABLED=true
```

字段：`NAME`、`HOST`、`USER`、`PASSWORD`、`PORT`、`GROUP`、`NOTE`、`ENABLED`、`TIMEOUT`。没有写 `PASSWORD` 时会回退读取同名环境变量。SSH 采集需要安装 `paramiko`；未安装时仍能看到主机列表，采集会返回明确的错误提示。主机启停可在 Vigil 中操作，无需修改该文件。

## 开发

```bash
# 桌面端（仓库根目录，Go 1.27.5 + NSGo v0.8.0）
gofmt -l apps/vigil
go vet ./apps/vigil/...
go test ./apps/vigil/...

# 服务端单测（无需启动服务或联网）
cd apps/server
python -m unittest discover -s tests -p "test_*.py" -v
python tests/dom_ids_check.py

# 端到端冒烟（先启动服务端）
VIGIL_HOME=/tmp/vigil-dev python main.py --port 8752 &
python tests/smoke.py --base http://127.0.0.1:8752
```

模块边界、数据流与安全设计见 [ARCHITECTURE.md](../../ARCHITECTURE.md)，贡献流程见 [CONTRIBUTING.md](../../CONTRIBUTING.md)，给编码 Agent 的精简地图见 [AGENTS.md](../../AGENTS.md)。

## 仓库结构

```
apps/
  vigil/                 NSGo 桌面端（Go 1.27.5、NSGo v0.8.0、nsgo-ui）
    internal/local/      本机功能（总览 / 清理 / 优化 / 进程 / 自启 / 诊断）
    internal/fleet/      服务器监控客户端（总览 / 实时 / 趋势 / 应用时长 / 诊断 / 设置）
    internal/platform/   跨平台能力层（Windows / macOS / Linux）
  server/                FastAPI 服务端与内置网页控制台
    app/                 配置、存储、引擎、采集器、远程 SSH 监控、访问控制
    web/                 静态前端（原生 JS + ECharts 本地 vendor）
    tests/               单测、DOM id 检查、冒烟测试
docs/                    架构说明、多语言 README、图片资源
scripts/                 维护脚本（图标生成）
.github/                 CI、发布流程、Issue 与 PR 模板
```

## 参与贡献

欢迎提交 Issue 和 Pull Request。请先阅读 [CONTRIBUTING.md](../../CONTRIBUTING.md) 与 [CODE_OF_CONDUCT.md](../../CODE_OF_CONDUCT.md)；安全问题请按 [SECURITY.md](../../SECURITY.md) 私下报告，不要公开提 Issue。

## 致谢

Vigil 基于 [NSGo](https://github.com/nsgo-dev/nsgo) 与 `nsgo-ui` 构建，网页版内置 [Apache ECharts](https://echarts.apache.org/)。Go 模块与第三方组件声明见 [THIRD_PARTY_NOTICES.txt](../../THIRD_PARTY_NOTICES.txt)。

## 许可证

[MIT](../../LICENSE) © 2027 Vigil contributors
