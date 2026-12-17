@echo off
setlocal
cd /d "%~dp0source" || exit /b 1
set "CGO_ENABLED=0"
set "GOWORK=off"
set "GOPROXY=off"
set "GOTOOLCHAIN=local"
echo Testing synthetic data only. No API key or Codex account is required.
go test -mod=vendor -buildvcs=false -trimpath -count=1 -v -run "^(TestCopyCompressedOffline|TestJSONLine213SameCountsDifferentFindings|TestApproveBoundToBytesPathFolderAndStore|TestApproveStrictEligibility|TestApproveManualBackupAndProtectedHistory|TestSampleCompressed396)$" .
exit /b %ERRORLEVEL%
