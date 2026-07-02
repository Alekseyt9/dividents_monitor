@echo off
setlocal
cd /d "%~dp0"

where go >nul 2>nul
if errorlevel 1 (
  echo Go is not installed or is not in PATH.
  echo Install Go or add it to PATH, then run this file again.
  pause
  exit /b 1
)

powershell -NoProfile -ExecutionPolicy Bypass -Command "$port=8095; $listener=Get-NetTCPConnection -LocalPort $port -State Listen -ErrorAction SilentlyContinue; if ($listener) { Start-Process 'http://localhost:8095'; exit 2 }"
if %ERRORLEVEL% EQU 2 exit /b 0

start "" powershell -NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -Command "Start-Sleep -Seconds 2; Start-Process 'http://localhost:8095'"
go run . -addr :8095

echo.
echo Server stopped. If the site did not open, check the error above.
pause
