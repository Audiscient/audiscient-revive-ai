@echo off
setlocal
cd /d "%~dp0source" || exit /b 1
set "GOPROXY=off"
set "GOTOOLCHAIN=local"
set "GOWORK=off"
python -B build_resources.py
if errorlevel 1 exit /b 1
set CGO_ENABLED=0
set GOOS=windows
set GOFLAGS=-mod=vendor -buildvcs=false -trimpath
if not exist ..\bin mkdir ..\bin
set GOARCH=amd64
go build -ldflags "-H=windowsgui -s -w" -o ..\AudiscientReviveAI.exe .
if errorlevel 1 exit /b 1
go build -ldflags "-s -w" -o ..\bin\audiscient-revive-ai-windows-amd64.exe .
if errorlevel 1 exit /b 1
go test -c -o ..\AudiscientReviveAI.Tests.exe .
if errorlevel 1 exit /b 1
set GOARCH=arm64
go build -ldflags "-H=windowsgui -s -w" -o ..\AudiscientReviveAI-ARM64.exe .
if errorlevel 1 exit /b 1
go build -ldflags "-s -w" -o ..\bin\audiscient-revive-ai-windows-arm64.exe .
if errorlevel 1 exit /b 1
go test -c -o ..\AudiscientReviveAI.Tests-ARM64.exe .
if errorlevel 1 exit /b 1
echo Built both architectures with native TOML and separate console binaries.
endlocal
