@echo off
rem Omni Console one-click start: double-click to run, same as scripts\start.ps1
rem Keep this file ASCII-only: cmd.exe parses .cmd in the OEM code page,
rem so Chinese text here would turn into mojibake. All Chinese output comes
rem from start.ps1 (which sets the console encoding itself).
setlocal
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\start.ps1" %*
if errorlevel 1 (
    echo.
    echo Start failed, check the output above.
    pause
)
endlocal