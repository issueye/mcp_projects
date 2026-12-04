@echo off
setlocal
set GOWORK=off
set CGO_ENABLED=0
REM windowsgui: no console window on launch. Logs go to stderr; stdout is the MCP channel.
go build -trimpath -ldflags="-s -w -H windowsgui" -o bin\black-bear.exe .
exit /b %errorlevel%
