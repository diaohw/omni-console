@echo off
rem Omni Console dev launcher: source mode (go run), no manual go build needed.
rem Double-click to start. Other actions: startup.bat restart / stop / status
setlocal
cd /d "%~dp0"
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\dev.ps1" %*
if errorlevel 1 (
    echo.
    echo [omni] failed, see messages above. Press any key to close.
    pause >nul
)
endlocal
