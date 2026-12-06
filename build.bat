@echo off
rem Builds darktide-settings-sync.exe. Needs Go 1.24+; no C compiler required.
go test ./... || exit /b 1
go build -trimpath -ldflags "-s -w -H windowsgui" -o darktide-settings-sync.exe . || exit /b 1
echo Built darktide-settings-sync.exe
