@echo off
setlocal
cd /d "%~dp0"
set "TEST=AudiscientReviveAI.Tests.exe"
if /I "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "TEST=AudiscientReviveAI.Tests-ARM64.exe"
if /I "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "TEST=AudiscientReviveAI.Tests-ARM64.exe"
set "LOG=%TEMP%\AudiscientReviveAI-Windows-Tests.log"
echo Tests use temporary synthetic folders, not your actual Codex files.
echo Close Codex first to exercise Windows-specific replacement tests.
echo Native TOML is included. No Python or zstd.exe is needed.
"%TEST%" -test.v > "%LOG%" 2>&1
set "RESULT=%ERRORLEVEL%"
type "%LOG%"
echo.
echo Exit code: %RESULT%
echo Log: %LOG%
echo Check for skipped tests as well as failures.
if not defined CI pause
exit /b %RESULT%
