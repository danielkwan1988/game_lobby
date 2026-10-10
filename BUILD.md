# BUILD — 编译打包说明

所有产物均从仓库根目录构建。Windows 命令在「Win10 发布」一节。

## 依赖 / Prerequisites

- Go 1.27+（`go version`；依赖链要求 ≥1.26，跨机请与开发机同版本）
- Node.js 20+ 与 npm（仅构建前端时需要）
- Docker（仅构建镜像时需要）

## 前端 / Web bundle

前端产物输出到 `internal/webui/dist/`，由 `go:embed` 打进二进制。

```bash
cd web
npm install        # 首次
npm run build      # 产物 → ../internal/webui/dist
npx vue-tsc --noEmit   # 类型检查
```

改了 `web/` 下任何文件后必须重新 `npm run build` 再编译后端，否则嵌入的是旧前端。

## 后端 / Server

```bash
make build           # 本机平台 → release/lobby-server
make build-windows   # Windows x64 → release/lobby-server-windows-amd64.exe
make build-macos     # macOS arm64 + amd64
make build-linux     # Linux x64（Docker 用）
make build-all       # 以上全部
```

不带 Makefile 时（PowerShell）：

```powershell
cd web; npm run build; cd ..
$env:CGO_ENABLED="0"; $env:GOOS="windows"; $env:GOARCH="amd64"
go build -trimpath -ldflags "-s -w -X main.version=0.1.0" -o release\lobby-server-windows-amd64.exe .\cmd\server
```

版本号来自 `VERSION` 文件，可通过 `make build-all VERSION=1.2.0` 覆盖。

## Win10 发布 / Windows 10 release

开发机一条命令产出整个发布文件夹：

```bat
scripts\build-windows.bat
```

产物 `release\` 拷到 Win10 任意目录即可运行（`run.bat` 或注册服务），
目标机器无需任何运行时。细节见 `deploy/windows/RELEASE.md`。

要点：

- `CGO_ENABLED=0` + 纯 Go 依赖 → 无 DLL 依赖，Win10 原生可跑
- `scripts\*.bat` 全部 CRLF + ASCII，任意代码页不会解析出错
- SQLite 模式零外部依赖；MySQL 模式需自备 MySQL 8
- Ctrl+C 优雅退出；服务方式运行建议配置 `log.file`

## Docker

```bash
make docker-build     # 先 build-linux 再打镜像（容器内零下载）
docker run -d -p 8080:8080 -e DATABASE_DRIVER=sqlite \
  -e DATABASE_DSN=/app/data/lobby.db upside-down-lobby:0.1.0
```

详见 `DOCKER.md`。

## 验证产物 / Smoke test

```bash
./release/lobby-server-windows-amd64.exe --help   # 在 Windows 上
./release/lobby-server -port 19999 &              # 在 macOS/Linux 上
curl http://127.0.0.1:19999/health
curl http://127.0.0.1:19999/ | head -5            # 嵌入的 SPA
```

## 清理 / Clean

```bash
make clean    # 删除 release/ 与 data/
```
