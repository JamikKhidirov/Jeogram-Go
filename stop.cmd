@echo off
setlocal
title Jeogram - stop
cd /d "%~dp0"

echo ============================================================
echo   Jeogram Messenger - stopping Docker stack
echo ============================================================
echo.

docker compose down --remove-orphans
docker compose -f docker-compose.lite.yml down --remove-orphans

echo.
echo [OK] Containers stopped. Data volumes are kept.
echo      To delete data too: docker compose down -v
echo.
pause
exit /b 0
