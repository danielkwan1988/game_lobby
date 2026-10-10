@echo off
setlocal
pushd "%~dp0.." || exit /b 1
set "BUILD_VERSION=%~1"
if not defined BUILD_VERSION set /p BUILD_VERSION=<VERSION

echo [1/3] Building embedded web UI...
pushd web || goto :fail
if /I "%~2"=="--skip-install" goto :web_build
call npm ci --no-audit --no-fund
if errorlevel 1 goto :web_fail
:web_build
call npm run typecheck
if errorlevel 1 goto :web_fail
call npm run build
if errorlevel 1 goto :web_fail
popd

echo [2/3] Compiling Windows x64 server and package importer...
go version || goto :fail
if not exist release mkdir release
set "CGO_ENABLED=0"
set "GOOS=windows"
set "GOARCH=amd64"
go build -trimpath -ldflags "-s -w -X main.version=%BUILD_VERSION%" -o release\lobby-server-windows-amd64.exe ./cmd/server || goto :fail
go build -trimpath -ldflags "-s -w" -o release\lobby-import-windows-amd64.exe ./cmd/e2eseed || goto :fail

echo [3/3] Copying runtime templates...
copy /y deploy\windows\config.example.yaml release\config.example.yaml >nul || goto :fail
if not exist release\config.yaml copy deploy\windows\config.example.yaml release\config.yaml >nul
copy /y deploy\windows\run.bat release\run.bat >nul || goto :fail
copy /y deploy\windows\import-games.ps1 release\import-games.ps1 >nul || goto :fail
copy /y deploy\windows\install-service.md release\install-service.md >nul || goto :fail
copy /y deploy\windows\RELEASE.md release\README.md >nul || goto :fail
copy /y deploy\windows\SYNC-CHECK.md release\SYNC-CHECK.md >nul || goto :fail
echo Release ready: release\lobby-server-windows-amd64.exe (%BUILD_VERSION%)
popd
exit /b 0

:web_fail
popd
:fail
echo BUILD FAILED
popd
exit /b 1
