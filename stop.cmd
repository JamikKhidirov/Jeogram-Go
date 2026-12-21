@echo off
setlocal
title Jeogram - stop
cd /d "%~dp0"

echo ============================================================
echo   Jeogram Messenger - stopping Docker stack
echo ============================================================
echo.

docker compose --env-file .env -f deploy/docker-compose.yml down --remove-orphans
docker compose --env-file .env -f deploy/docker-compose.lite.yml down --remove-orphans

echo.
echo [OK] Containers stopped. Data volumes are kept.
echo      To delete data too: docker compose --env-file .env -f deploy/docker-compose.yml down -v
echo.
pause
exit /b 0
