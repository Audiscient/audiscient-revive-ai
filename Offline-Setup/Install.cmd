@echo off
setlocal
cd /d "%~dp0" || exit /b 1
if /I "%PROCESSOR_ARCHITEW6432%"=="ARM64" goto arm
if /I "%PROCESSOR_ARCHITECTURE%"=="ARM64" goto arm
if /I "%PROCESSOR_ARCHITEW6432%"=="AMD64" goto x64
if /I "%PROCESSOR_ARCHITECTURE%"=="AMD64" goto x64
echo This preview needs 64-bit Windows on Intel, AMD or Arm.
if not defined CI pause
exit /b 1
:arm
set "PACKAGE=%~dp0ARM64\Setup.exe"
goto run
:x64
set "PACKAGE=%~dp0x64\Setup.exe"
:run
if not exist "%PACKAGE%" (
  echo Missing installer. Extract the complete Offline-Setup folder and try again.
  if not defined CI pause
  exit /b 1
)
if /I "%~1"=="-verify-runtime" goto verify
start "" "%PACKAGE%"
exit /b %ERRORLEVEL%
:verify
start "" /wait "%PACKAGE%" -verify-runtime
exit /b %ERRORLEVEL%
