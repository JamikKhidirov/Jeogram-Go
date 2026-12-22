@echo off
setlocal
title Jeogram - one-click start
cd /d "%~dp0"

echo ============================================================
echo   Jeogram Messenger - starting Docker stack
echo ============================================================
echo.
echo   Default: lite stack (postgres, redis, livekit, livekit-egress, app)
echo   Full stack:   start.cmd -Mode full -Infra
echo.

powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\start-docker.ps1" %*
set "RC=%ERRORLEVEL%"

echo.
if not "%RC%"=="0" (
  echo [ERROR] Start failed with exit code %RC%.
  echo Check the messages above.
  echo Logs: docker compose logs --tail 100 app
) else (
  echo [OK] Jeogram is running. Use the BASE_URL printed above.
)
echo.
pause
exit /b %RC%
