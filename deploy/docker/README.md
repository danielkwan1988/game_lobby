# Windows Docker 构建与启动

在大厅源码目录执行（目录可以叫 `game-lobby`）。需要 Docker Desktop 切换到 Linux containers；构建还需要 Go 1.27+、Node.js 22.12+。

## 构建镜像

```powershell
Set-Location 'H:\桌游设计\game-lobby'
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\build-docker-windows.ps1
```

脚本读取 `VERSION`，依次安装网页依赖、类型检查、构建网页、编译 Linux amd64 Go 程序，再构建镜像。编译使用的 Go 环境变量会恢复，不影响之后在 Windows 执行 `go run`。任一步失败都会停止。

可选参数：

```powershell
.\scripts\build-docker-windows.ps1 -SkipInstall
.\scripts\build-docker-windows.ps1 -Version '0.4.0-services.1' -ExportTar .\release\upside-down-lobby-0.4.0-services.1.tar
```

镜像默认名 `upside-down-lobby:<VERSION>`，架构 `linux/amd64`。`.dockerignore` 只发送 Dockerfile、Linux 程序与镜像配置，不发送 node_modules、数据库、头像上传目录或运行密钥。

## 启动容器

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\start-docker-windows.ps1
```

默认容器名 `game-lobby`，访问 `http://127.0.0.1:8080`，使用 SQLite 和命名数据卷 `lobby-data`。首次运行自动生成 `deploy\docker\lobby.env`，包含固定 JWT 密钥和随机初始管理员密码；后续启动不会覆盖它。

查看或修改初始管理员密码、邮箱、外网地址：

```powershell
notepad .\deploy\docker\lobby.env
```

默认管理员邮箱 `admin@lobby.local`。修改配置后用 `-Recreate` 重建容器使配置生效。

端口或容器名称自定义：

```powershell
.\scripts\start-docker-windows.ps1 -Port 8081 -ContainerName game-lobby-test -VolumeName lobby-test-data
```

保持同一配置文件和数据卷升级：

```powershell
.\scripts\build-docker-windows.ps1
.\scripts\start-docker-windows.ps1 -Recreate
```

`-Recreate` 停止并替换容器，不删除数据卷。未显式指定数据参数时，会沿用原容器的 `/app/data` 挂载；端口、自定义配置文件等参数仍需沿用之前的值。

## 使用已有 Windows 数据

先停止原 exe。准备包含原 JWT 密钥、管理员配置的 env 文件（可以参考 `lobby.env.example`），再挂载原来的整个 data 目录：

```powershell
.\scripts\start-docker-windows.ps1 `
  -DataDirectory 'H:\桌游设计\game-lobby\release\data' `
  -EnvFile 'H:\桌游设计\game-lobby\deploy\docker\lobby.env'
```

不要让原 exe 和容器同时使用同一 SQLite 数据库。使用 Docker Desktop 时，确保该磁盘目录可共享给 Docker。

新的空数据卷没有已上架的游戏包，需要登录管理员上传并上架各游戏 `lobby-package.zip`。镜像包含大厅网页、API、通用服务管理和内置头像；各游戏规则由包内独立服务提供，数据保存在 `/app/data`。从内置引擎版迁移时，先备份并用新导入器导入兼容游戏服务，再启动新大厅，详见 `../game-services.md`。

## 部署包内独立游戏服务

默认可执行文件包须包含 `linux-amd64` 服务，可直接在大厅容器内启动，无需 Docker socket。

如果游戏 zip 附带 Docker 镜像归档，使用：

```powershell
.\scripts\start-docker-windows.ps1 -EnableGameDocker
```

已有容器加 `-Recreate`。该参数挂载 Docker socket，并把大厅及游戏容器加入专用网络，默认名为 `<ContainerName>-games`。可用 `-GameNetwork` 自定义，Linux 主机可用 `-DockerSocketGroup` 指定 socket 所属组。重建时继续传相同参数。游戏容器不挂载 socket；拥有大厅部署权限的管理员应审核待执行的包。

## 运行维护与搬迁

```powershell
docker logs --tail 100 game-lobby
curl.exe http://127.0.0.1:8080/health
docker stop game-lobby
docker start game-lobby
docker load -i .\release\upside-down-lobby-0.4.0-services.1.tar
```

`docker save/load` 只搬迁镜像；账号、战绩、游戏包、头像和头像删除状态还需要备份／迁移数据卷。头像文件及 `.deleted.json` 位于 `/app/data/storage/avatars`。

脚本已在本机 PowerShell + Docker Desktop 下验证 Linux amd64 镜像构建、启动、容器重建与登录／数据库持久化。`0.4.0-services.1` 另通过容器内可执行游戏服务、专用网络游戏镜像、服务调用与战绩验收，包含 `-EnableGameDocker` 启动路径；尚未在 Windows 实机运行。
