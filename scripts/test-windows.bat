@echo off
rem Runs the Go test suite on Windows (SQLite fixture, no server needed).
setlocal
cd /d "%~dp0.."
go test ./...
exit /b %errorlevel%
