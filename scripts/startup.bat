@echo off
rem Omni Console dev launcher: source mode (go run), no manual go build needed.
rem Double-click to start. Other actions: startup.bat restart / stop / status
setlocal
rem scripts: switch to repo root so go/npm subprocesses resolve paths the same way
cd /d "%~dp0.."
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0dev.ps1" %*
if errorlevel 1 (
    echo.
    echo [omni] failed, see messages above. Press any key to close.
    pause >nul
)
endlocal
