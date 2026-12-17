@echo off
setlocal
cd /d "%~dp0"
set "APP=AudiscientReviveAI.exe"
if /I "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "APP=AudiscientReviveAI-ARM64.exe"
if /I "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "APP=AudiscientReviveAI-ARM64.exe"
if exist "%~dp0AudiscientReviveAI.exe" if not exist "%~dp0%APP%" set "APP=AudiscientReviveAI.exe"
start "" "%~dp0%APP%" -gui-recovery-demo
endlocal
