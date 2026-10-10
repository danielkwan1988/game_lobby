# Upside Down Lobby — 颠倒世界游戏大厅

跨平台网页游戏大厅：玩家无需客户端，浏览器（PC / 手机 / 微信内）即开即玩。
内置一款游戏「反转大陆 Mirrorfall」，支持通过上传游戏包接入更多纯前端游戏。

A cross-platform web game lobby. Players join from any browser — desktop,
phone, or inside WeChat — with no client install. Ships with "Mirrorfall" and
accepts more static-web games via package upload.

## 功能 / Features

- **账号体系**：邮箱 + 图片验证码注册、微信登录（https 后启用）、游客模式
- **战绩**：每局服务端落库（账号 id / 游戏 id / JSON），胜率、最高最低分、分游戏统计
- **大厅**：游戏列表 → 房间列表（10 秒自动刷新）→ 创建（可选密码）/ 加入 / 销毁
- **房间**：空闲 24 小时（可配置）自动销毁；游客与注册玩家同权限；断线重连保留席位
- **中继**：单端口 WebSocket 承载全部房间，游戏无关，天然支持反代与微信 wss
- **游戏接入**：超管上传 zip 游戏包（manifest + 前端资源），版本上架 / 秒级回滚
- **开发者**：申请 → 超管审核 → 上传权限；站内消息全流程
- **中英双语**、移动端与微信内自适应
- **部署**：Windows exe（单文件）/ macOS 可执行 / Docker 镜像；配置 yaml + 环境变量

## 快速开始 / Quick start

零依赖模式（SQLite，无需安装 MySQL/Redis）：

```bash
# macOS / Linux
make build && ./release/lobby-server
```

```bat
:: Windows（或在 Win10 上直接运行发布包里的 run.bat）
scripts\build-windows.bat
release\run.bat
```

打开 <http://127.0.0.1:8080>，超级管理员由 `security.super_admin_email/password`
在首次启动时自动创建。

生产模式（MySQL + Redis）：先 `make dev-up` 或参见 `DOCKER.md`，然后
`DATABASE_DRIVER=mysql DATABASE_DSN='...' ./lobby-server`。

## 仓库结构 / Layout

```
cmd/server/            服务入口（含全站路由注册测试）
cmd/e2eseed/           E2E 播种工具（测试辅助）
internal/
  config/ logx/ store/ httpx/    基础设施：配置、日志、迁移、HTTP
  auth/                          JWT、图片验证码、游客、四级鉴权
  message/ developer/            站内消息、开发者审核
  game/                          manifest、zip 安全解包、版本管理、契约接口
  lobby/ relay/                  房间、通用 WebSocket 中继
  record/                        服务端战绩落库与交叉校验
  webui/                         go:embed 前端产物
web/                   Vue 3 + TS 前端（含 Playwright E2E）
migrations→internal/store/migrations   SQL 迁移（MySQL 方言为主）
deploy/                docker-compose、nginx、traefik、Windows 发布
scripts/               跨平台构建脚本（bat / Makefile）
docs/                  设计与接口文档
```

## 测试 / Testing

```bash
go test ./...                      # 单元 + HTTP + WebSocket 集成（SQLite，零依赖）
make test-mysql                    # 同一套测试打真 MySQL（需 make dev-up）
cd web && npm run build            # 构建前端（E2E 依赖它）
cd web && npx playwright test      # 浏览器端到端（含真实游戏 iframe 对局）
go test -race ./internal/relay/ ./internal/lobby/   # 并发安全
```

## 关键设计决策 / Design notes

| 决策 | 原因 |
|---|---|
| 游戏包 = 纯前端 zip，不做可执行文件 | 浏览器游玩是硬需求；可执行文件 = RCE 风险 |
| 单一 WS 中继，而非每房间一端口 | 端口上限 / 反代不可行 / 微信强制 443 |
| 战绩由服务端从中继结算写入 | 客户端可伪造战绩；房主与客人交叉校验防篡改 |
| 模式/人数由游戏 manifest 声明，大厅校验锁定 | 新游戏零代码接入，配置表单自动生成 |
| MySQL 生产 + SQLite 测试夹具 | 双击即跑验证闭环，生产可扩展 |

详见 `docs/` 与 `deploy/windows/RELEASE.md`（Win10 发布）。
