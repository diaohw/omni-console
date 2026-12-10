@echo off
rem Omni Console one-click stop: double-click to run, same as scripts\stop.ps1
rem Keep this file ASCII-only: cmd.exe parses .cmd in the OEM code page,
rem so Chinese text here would turn into mojibake. All Chinese output comes
rem from stop.ps1 (which sets the console encoding itself).
setlocal
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\stop.ps1" %*
if errorlevel 1 (
    echo.
    echo Stop failed, check the output above.
    pause
) else (
    timeout /t 2 /nobreak >nul 2>nul
)
endlocal