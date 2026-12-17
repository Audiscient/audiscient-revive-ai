@echo off
setlocal
cd /d "%~dp0" || exit /b 1
echo Checking Revive AI and Windows with temporary sample data...
start "" /wait "%~dp0AudiscientReviveAI.exe" -verify-runtime
set "RESULT=%ERRORLEVEL%"
if "%RESULT%"=="0" (
  echo Offline checks passed. No chats or backups were opened.
) else (
  echo Checks failed. See RUNTIME.txt before using live files.
)
if not defined CI pause
exit /b %RESULT%
