@echo off
setlocal
cd /d "%~dp0"
set "GOOS=windows"
set "GOARCH=amd64"
set "CGO_ENABLED=0"

go mod tidy || exit /b 1
go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -manifest main.manifest -ico trayicon/icon.ico -o resource_windows_amd64.syso || exit /b 1
go build -trimpath -ldflags="-s -w -H windowsgui" -o MSIAfterburnerProfileSwitcher.exe || exit /b 1
endlocal
