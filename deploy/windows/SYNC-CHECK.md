# Windows 更新后仍是旧页面／联机状态不同步

## 三种版本分别代表什么

- 游戏页面显示的游戏版本来自 `lobby/manifest.json`，不证明 `dist/` 内容同步。
- `GET /health` 的版本代表当前运行的大厅进程，应与本次构建所用的 `VERSION` 一致。更新 exe 后必须重启实际运行的进程。
- 新包的 `build-info.json` 记录真正被打包的客户端资源摘要，可核对实际部署文件。

旧 `pack-lobby.py` 只压缩已经存在的 `dist/`，所以只同步 manifest 或只执行打包，会产生“新版本号＋旧网页”。新版脚本先执行前端构建，成功后才打包。

反转大陆的房主放了城堡、其他人仍等待，可能是旧房主计算客户端与新 Go 服务器混用，也可能是大厅转发代码或运行 exe 没更新。仅凭游戏版本号不能区分这些情况。

## 源码目录对应关系

| Mac | Windows 示例 |
| --- | --- |
| `/Users/o-daniel.guan/work/cheese-thief` | `H:\桌游设计\cheese-thief` |
| `/Users/o-daniel.guan/work/upside-down-world` | `H:\桌游设计\upside-down-world` |
| `/Users/o-daniel.guan/work/entropy-war` | `H:\桌游设计\entropy-war` |
| `/Users/o-daniel.guan/work/upside-down-lobby` | `H:\桌游设计\game-lobby` |

游戏请同步完整源码与资源：`src/`、`public/`、`lobby/`、`scripts/`、`service/`（含 `vendor/`）、`package.json`、`package-lock.json`、`vite.config.js`、`index.html`；若还需要桌面版，同步 `desktop.cjs`、`server/` 和其打包资源。不要只同步 manifest。服务使用已固定的 vendor 依赖构建，不要求旁边的大厅目录名相同。

大厅请同步完整源码：`cmd/`、`internal/`（含迁移、通用会话与服务管理）、`sdk/`、`web/src/`、`web/public/`（头像）、网页构建配置和锁文件、`go.mod`、`go.sum`、`VERSION`、`scripts/`、`deploy/`。保留 Windows 运行目录已有的 `data/` 和运行配置。

## 方案 A：Windows 构建

先停止 Windows 中运行的大厅，再在三个游戏目录分别运行：

```powershell
Set-Location 'H:\桌游设计\cheese-thief'
npm ci
python scripts\pack-lobby.py

Set-Location 'H:\桌游设计\upside-down-world'
npm ci
python scripts\pack-lobby.py

Set-Location 'H:\桌游设计\entropy-war'
npm ci
python scripts\pack-lobby.py
```

同步后的新版脚本会显示 `npm run build` 日志。然后编译大厅，导入新包：

```powershell
Set-Location 'H:\桌游设计\game-lobby'
.\scripts\build-windows.bat

go run .\cmd\e2eseed -db .\release\data\lobby.db -storage .\release\data\storage -package 'H:\桌游设计\cheese-thief\lobby-package.zip' -skip-demo -uploader-email '实际管理员邮箱'
go run .\cmd\e2eseed -db .\release\data\lobby.db -storage .\release\data\storage -package 'H:\桌游设计\upside-down-world\lobby-package.zip' -skip-demo -uploader-email '实际管理员邮箱'
go run .\cmd\e2eseed -db .\release\data\lobby.db -storage .\release\data\storage -package 'H:\桌游设计\entropy-war\lobby-package.zip' -skip-demo -uploader-email '实际管理员邮箱'

Set-Location .\release
.\run.bat
```

以上假定运行配置使用 `./data/lobby.db` 和 `./data/storage`。必须从 `release` 目录启动，或使用绝对路径配置，确保运行服务与导入器访问同一数据目录。

## 方案 B：直接复制 Mac 成品

从 Mac 复制：

- `upside-down-lobby/release/lobby-server-windows-amd64.exe`
- `upside-down-lobby/release/lobby-import-windows-amd64.exe`
- 三个游戏目录中的 `lobby-package.zip`

停止 Windows 服务后替换实际运行的 exe，再用导入工具导入游戏包并重新启动。这种方式不需要复制 `dist/`、安装 npm 依赖或在 Windows 编译。

## 核对实际运行版本

在 Windows 新开 PowerShell，端口按运行配置调整：

```powershell
Invoke-RestMethod 'http://127.0.0.1:8080/health'
Invoke-RestMethod 'http://127.0.0.1:8080/games/cheese-thief/1.3.0/build-info.json'
Invoke-RestMethod 'http://127.0.0.1:8080/games/upside-down-world/0.8.0/build-info.json'
```

当前新包：芝士之夜 `1.3.0`、反转大陆 `0.8.0`、熵战 `0.6.0`，大厅 `0.4.0-services.1`。检查 `builtAt`、`assets` 和打包终端输出的 `clientSha256` 是否对应。新建房间测试，因为已经存在的房间固定使用创建时的游戏版本。管理员可在对应版本的「运行服务」中检查独立服务状态。

`-force` 会删除整款已有游戏及关联数据，不用于日常更新。正常导入上述新版本即可；`-force` 本身不会重建前端，也不会更新大厅 exe。首次迁移顺序见 `../game-services.md`。
