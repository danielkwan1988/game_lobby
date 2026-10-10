# Windows：四项目编译、打包和部署

适用项目：`upside-down-lobby`、`upside-down-world`、`entropy-war`、`cheese-thief`。命令以 Windows PowerShell 5.1 或 PowerShell 7 为例，路径含中文、空格也可以使用。

## 1. 目录与工具

建议把源码放为同级目录：

```text
H:\桌游设计\
├── game-lobby\
├── upside-down-world\
├── entropy-war\
└── cheese-thief\
```

构建机安装：Go **1.27+**（见大厅 `go.mod`）、Node.js **22.12+**（当前开发环境使用 26）、npm、Python 3。使用 `go version`、`node --version`、`npm --version`、`py -3 --version` 检查。

大厅源码在 Windows 上也可以叫 `game-lobby`。一键脚本从自身位置确定大厅目录，`-ProjectsRoot` 只指定三个游戏所在的父目录。

发布后的大厅服务器无需安装 Go、Node 或 Python。SQLite 模式也不需要 Docker、MySQL、Redis。玩家用浏览器访问大厅。

### 两种游戏产物

| 用途 | 产物 | 规则运行位置 |
| --- | --- | --- |
| 在大厅里联机 | 每游戏的 `lobby-package.zip` | 包内独立规则服务，由大厅部署和调用 |
| 独立桌面／热座／旧局域网模式 | 每游戏的 Electron Windows zip | 游戏工程自己的独立模式实现 |

每款游戏各自维护 Go 服务。默认游戏 zip 包含前端、素材与四平台可执行文件；也可用 `--runtime docker` 打入镜像归档。新增游戏只需上传、部署和上架，毋须重编大厅。Electron 桌面包不上传到大厅。

## 2. 一条命令打包四个项目

```powershell
Set-Location 'H:\桌游设计\game-lobby'
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-release-windows.ps1 `
  -ProjectsRoot 'H:\桌游设计' `
  -OutputDirectory 'H:\桌游设计\windows-release'
```

脚本依次安装锁定依赖、构建三个前端与独立 Go 服务、生成游戏 zip、构建大厅网页、编译大厅与导入工具，最后生成部署压缩包。任何一步失败会终止，不会继续生成“成功”产物。

如果还要同时生成三款独立桌面包，加 `-IncludeDesktop`：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-release-windows.ps1 `
  -ProjectsRoot 'H:\桌游设计' `
  -OutputDirectory 'H:\桌游设计\windows-release' `
  -IncludeDesktop
```

依赖已经安装时可加 `-SkipInstall`。大厅版本默认读取源码目录的 `VERSION`，也可传 `-Version '0.4.0-services.1'`；以下文件名以该版本为例。

主要产物：

```text
windows-release\
├── lobby-windows-x64-0.4.0-services.1.zip
├── lobby\
│   ├── lobby-server-windows-amd64.exe
│   ├── lobby-import-windows-amd64.exe
│   ├── run.bat
│   ├── import-games.ps1
│   ├── config.example.yaml
│   ├── README.md
│   ├── install-service.md
│   └── packages\
│       ├── upside-down-world.zip
│       ├── entropy-war.zip
│       └── cheese-thief.zip
└── desktop\                         使用 -IncludeDesktop 时生成
    ├── upside-down-world\Mirrorfall-Windows-x64-0.5.0.zip
    ├── entropy-war\EntropyWar-Windows-x64-0.4.0.zip
    └── cheese-thief\CheeseThief-Windows-x64-1.0.0.zip
```

桌面文件名版本来自各游戏 `package.json`，与大厅包 `lobby/manifest.json` 版本独立。以上桌面版本是当前源码的值。

部署 zip 只包含程序、模板、脚本和游戏包，不打入已有 `data/` 或已编辑的 `config.yaml`。

## 3. 单独构建某个游戏

在对应工程运行：

```powershell
Set-Location 'H:\桌游设计\upside-down-world'   # 也可换为 entropy-war 或 cheese-thief
npm ci
npm test
py -3 scripts\pack-lobby.py
```

输出为该工程根目录的 `lobby-package.zip`。前端更改后，应先增加 `lobby\manifest.json` 的版本再打包发布。

新版 `pack-lobby.py` 会先自动执行 `npm run build`，构建失败就停止打包。包内 `build-info.json` 记录实际构建时间、客户端内容摘要与 JS/CSS 摘要。版本号来自 manifest，不能单独用于证明网页资源已更新。

同步源码时不需要同步 `dist/` 或 `node_modules/`：在 Windows 重新安装依赖、构建即可。如果使用 Mac 已构建的成品，直接复制三个 `lobby-package.zip` 并导入，不必重新打包。大厅 exe 需要另外更新和重启；`go run .\cmd\e2eseed` 只导入游戏，不会更新正在运行的服务器。

出现“版本号新、页面旧”或城堡状态不同步时，按同目录 `SYNC-CHECK.md` 检查资源、exe 和数据库路径。

生成独立 Windows 桌面包：

```powershell
Set-Location 'H:\桌游设计\upside-down-world'
npm run dist:win

Set-Location 'H:\桌游设计\entropy-war'
npm ci
npm run dist:win

Set-Location 'H:\桌游设计\cheese-thief'
npm ci
npm run dist:win
```

输出在各工程 `release\`。把 zip **完整解压**后启动里面的 exe，需保留同目录的 Electron DLL、`resources` 等文件，不能只复制 exe。

浏览器测试（各工程都有 Playwright）：

```powershell
npx playwright install chromium
npx playwright test
```

反转大陆生成说明书：`npm run docs`。

## 4. 单独编译大厅

```powershell
Set-Location 'H:\桌游设计\game-lobby'
.\scripts\test-windows.bat
.\scripts\build-windows.bat
```

构建结果在大厅 `release\`。脚本会先构建嵌入网页，再编译服务器和 SQLite 游戏包导入工具；不会覆盖已经存在的 `release\config.yaml`。

不用批处理的等价核心命令：

```powershell
Set-Location 'H:\桌游设计\game-lobby\web'
npm ci
npm run typecheck
npm run build

Set-Location ..
$version = (Get-Content .\VERSION -Raw).Trim()
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
New-Item -ItemType Directory -Force .\release | Out-Null
go build -trimpath -ldflags "-s -w -X main.version=$version" -o .\release\lobby-server-windows-amd64.exe .\cmd\server
go build -trimpath -ldflags '-s -w' -o .\release\lobby-import-windows-amd64.exe .\cmd\e2eseed
```

`npm run build` 输出到 `internal\webui\dist`，随后 Go 编译通过 `go:embed` 打进 exe。仅重新编译 Go 不会自动更新网页资源。Windows 不要求安装 GNU Make。

## 5. 首次部署大厅及三款游戏

### 5.1 解压并配置

将部署 zip 复制到 Windows 服务器，解压到运行目录，例如：

```powershell
Expand-Archive -LiteralPath 'H:\桌游设计\windows-release\lobby-windows-x64-0.4.0-services.1.zip' `
  -DestinationPath 'H:\桌游设计\lobby-runtime' -Force
Set-Location 'H:\桌游设计\lobby-runtime'
Copy-Item .\config.example.yaml .\config.yaml
notepad .\config.yaml
```

配置中设置稳定的 `security.jwt_secret`、管理员邮箱和初始密码。默认 SQLite 路径是 `./data/lobby.db`，游戏资源路径是 `./data/storage`，监听端口为 8080。外网访问时，把 `server.public_url` 改成实际 HTTPS 地址，例如 `https://144ignr91843.vicp.fun`。

### 5.2 首次启动初始化

```powershell
.\run.bat
```

浏览器打开 `http://127.0.0.1:8080`，确认可以使用配置中的管理员登录。程序已创建数据库和管理员后，按 Ctrl+C 停止，继续批量导入。

### 5.3 批量导入三个游戏包（SQLite）

```powershell
Set-Location 'H:\桌游设计\lobby-runtime'
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\import-games.ps1 `
  -AdminEmail '你的管理员邮箱'
.\run.bat
```

脚本使用已经存在的管理员归属导入游戏，不创建测试管理员或演示游戏。它导入并上架 `packages\*.zip`，重复版本跳过，历史版本和战绩保留。

单包等价命令：

```powershell
.\lobby-import-windows-amd64.exe -db .\data\lobby.db -storage .\data\storage `
  -package .\packages\upside-down-world.zip -skip-demo -uploader-email '你的管理员邮箱'
```

自定义 SQLite 数据路径时，给导入脚本传 `-Database`、`-Storage`，与实际运行配置保持一致。MySQL 部署使用管理员页面上传和上架游戏；此导入工具的 `-db` 参数是 SQLite 文件。

也可以保持大厅运行，在服务器本机的管理页面分别上传三个 `lobby-package.zip` 并上架，完成相同部署。

### 5.4 检查访问

```powershell
curl.exe http://127.0.0.1:8080/health
curl.exe http://127.0.0.1:8080/api/games
```

健康检查应返回 `status: ok` 和大厅版本；游戏列表应包含三款游戏。局域网玩家访问 `http://服务器局域网IP:8080`。需要开放局域网端口时，在管理员 PowerShell 执行：

```powershell
New-NetFirewallRule -DisplayName 'Lobby Server 8080' -Direction Inbound -Protocol TCP -LocalPort 8080 -Action Allow
```

花生壳映射外部 HTTPS 域名到服务器 `127.0.0.1:8080`。API、网页和 `/ws/relay` 共用这一个端口。

## 6. 更新已有部署

1. 停止大厅（控制台 Ctrl+C，或停止 NSSM 服务）。
2. 备份运行目录中的 `data\` 和 `config.yaml`。
3. 解压新的部署 zip 到同一运行目录，替换 exe、脚本、模板和 `packages\`。发布包不包含运行配置和数据。
4. 使用同一个管理员执行 `import-games.ps1` 导入新版本，然后启动 `run.bat`。
5. 检查 `/health`、`/api/games`，新建房间测试新版。

不要用开发播种器的 `-force` 更新已有游戏。保持同一 `jwt_secret` 使登录令牌可跨重启使用；原生对局的完整快照与去重记录保存在数据库中。

从内置引擎版首次升级时，先使用新导入器导入反转大陆 `0.8.0`、熵战 `0.6.0`、芝士之夜 `1.3.0`，再启动新大厅。旧对局会绑定兼容的 `go-1` 服务；缺少服务会阻止启动。回退旧大厅需恢复升级前数据备份。服务部署与 Docker 模式见 `../game-services.md`。

## 7. 开机自启

参见同目录 `install-service.md` 的 NSSM 命令。当前 exe 是控制台程序，需要服务包装器；直接 `sc.exe create` 指向它不会实现 Windows 服务协议。
