# DEPS — 依赖工具列表及安装方法

## 运行目标机器 / Release target

| 平台 | 需要什么 |
|---|---|
| **Windows 10 x64（发布环境）** | 无。单 exe + config.yaml 即可；可选 MySQL 8、花生壳客户端 |
| macOS 12+ | 无（SQLite 模式）；MySQL 模式需 MySQL 8 |
| Linux 服务器 | Docker，或任意发行版 + MySQL 8 |

## 开发机 / Dev machine

| 工具 | 版本 | Windows 安装 | macOS 安装 | 验证 |
|------|------|-------------|-----------|------|
| Go | 1.27+（依赖 x/crypto v0.57 要求 1.26，建议直接装最新） | <https://go.dev/dl> | `brew install go` | `go version` |
| Node.js | 20+ | <https://nodejs.org> | `brew install node` | `node -v && npm -v` |
| Git | 2.40+ | <https://git-scm.com> | `brew install git` | `git --version` |
| Docker Desktop | 24+ | <https://docker.com>（需 WSL2） | `brew install --cask docker` | `docker version` |
| Playwright 浏览器 | — | `cd web && npx playwright install chromium` | 同左 | E2E 可跑 |

> Go / npm 国内加速（可选，容器构建已无需）：
> `go env -w GOPROXY=https://goproxy.cn,direct`
> `npm config set registry https://registry.npmmirror.com`

## 数据库 / Databases

| 组件 | 何时需要 | 安装 |
|------|---------|------|
| MySQL 8.0 | 生产 / `make test-mysql` | Win10: <https://dev.mysql.com/downloads> 或 Docker；macOS: `brew install mysql` |
| Redis 7 | 可选（当前未强依赖） | Win10: Docker；macOS: `brew install redis` |
| SQLite | 内置（纯 Go 驱动） | 无需安装 |

本地依赖一键起（Docker）：

```bash
make dev-up       # MySQL(3307) + Redis(6379)
make dev-down
```

若 3306 被占用，Makefile 默认映射到 3307，可用 `make dev-up DEV_MYSQL_PORT=3306` 覆盖。

## 对游戏开发者 / For game developers

接入新游戏只需要：

1. 任意前端工程能产出 `index.html` + 静态资源
2. 一份 `manifest.json`（见 `web/src/views/GuideView.vue` 内的完整示例）
3. 按 postMessage 桥协议对接中继（大厅页面「开发者须知」有现成代码）

无需 Go/Node 之外的任何 SDK；上传走管理页面。

## 常见问题 / Troubleshooting

- `go build` 报网络超时 → `go env -w GOPROXY=https://goproxy.cn,direct`
- `npm install` 慢 → `npm config set registry https://registry.npmmirror.com`
- E2E 报端口占用 → `lsof -i :19100`（mac）或 `netstat -ano | findstr 19100`（Win）清理残留进程
- Win10 双击 exe 闪退 → 先在 cmd 里运行看报错；常见原因是 config.yaml 的 DSN 写错
