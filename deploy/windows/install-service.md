# Windows 服务与开机自启

大厅 exe 是普通控制台程序。使用 NSSM 包装后可作为 Windows 服务开机启动，并在进程退出时重启。`sc.exe create` 不能直接把此 exe 变成实现服务协议的程序。

从 <https://nssm.cc/download> 获取适合 Windows 的 `nssm.exe`，放在运行目录。以下命令在**管理员 PowerShell**运行：

```powershell
$root = 'H:\桌游设计\lobby-runtime'
Set-Location $root
.\nssm.exe install LobbyServer "$root\lobby-server-windows-amd64.exe"
.\nssm.exe set LobbyServer AppParameters "-config `"$root\config.yaml`""
.\nssm.exe set LobbyServer AppDirectory "$root"
.\nssm.exe set LobbyServer AppStdout "$root\lobby.log"
.\nssm.exe set LobbyServer AppStderr "$root\lobby.log"
.\nssm.exe set LobbyServer AppRotateFiles 1
.\nssm.exe set LobbyServer Start SERVICE_AUTO_START
.\nssm.exe start LobbyServer
curl.exe http://127.0.0.1:8080/health
```

`AppDirectory` 必须指向运行目录，SQLite 和游戏资源的相对路径才会落在正确位置。

维护命令：

```powershell
.\nssm.exe status LobbyServer
.\nssm.exe stop LobbyServer
.\nssm.exe start LobbyServer
.\nssm.exe restart LobbyServer
.\nssm.exe remove LobbyServer confirm
```

更新程序或批量导入游戏包前先停止服务，完成后启动。运行配置、游戏资源、数据库、JWT 密钥均沿用已有值。健康检查返回 `status: ok` 后，再从浏览器检查游戏列表和新房间。
