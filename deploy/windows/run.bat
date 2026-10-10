@echo off
rem Run the lobby server from the release folder.
rem Config: config.yaml in the same directory (see config.example.yaml).
chcp 65001 >nul
cd /d "%~dp0"
if not exist config.yaml (
  echo config.yaml not found, creating from config.example.yaml...
  copy /y config.example.yaml config.yaml >nul
)
if not exist data\storage mkdir data\storage
echo Starting lobby server on http://127.0.0.1:8080 ...
echo Press Ctrl+C to stop.
lobby-server-windows-amd64.exe -config config.yaml
pause
