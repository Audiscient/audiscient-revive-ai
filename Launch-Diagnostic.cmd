@echo off
setlocal
cd /d "%~dp0"
set "ARCH=amd64"
if /I "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "ARCH=arm64"
if /I "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "ARCH=arm64"
echo Starting the GUI with discovery disabled and startup tracing enabled.
echo If no window appears, copy the last lines printed below.
echo No Codex files are opened on startup in this mode.
"%~dp0bin\audiscient-revive-ai-windows-%ARCH%.exe" -gui-no-discovery -gui-trace
echo Exit code: %ERRORLEVEL%
pause
