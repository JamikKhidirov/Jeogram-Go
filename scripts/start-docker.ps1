# One-click start for the Docker stack.
#
# Usage (from the project root):
#   start.cmd                     -> lite stack (recommended)
#   start.cmd -Mode full          -> deploy/docker-compose.yml (core services)
#   start.cmd -Mode full -Infra   -> + kafka, prometheus, grafana, pgadmin (~6 GB)
#   start.cmd -NoBrowser          -> do not open Swagger in the browser
#   start.cmd -Recreate           -> force recreate containers
#
# What it does:
#   1. Starts Docker Desktop if the engine is not running.
#   2. Builds the jeogram-api:latest image.
#   3. Runs docker compose up -d (postgres, redis, livekit, livekit-egress, app).
#   4. Waits until /health returns 200 and prints the container table.
#   5. Opens Swagger UI in the browser.

param(
    [ValidateSet("full", "lite")]
    [string]$Mode = "lite",
    [switch]$NoBrowser,
    [switch]$Recreate,
    # Дополнительно поднять Kafka, Prometheus, Grafana, pgAdmin (только для -Mode full).
    [switch]$Infra
)

$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

function Write-Step([string]$Text) {
    Write-Host ""
    Write-Host "==> $Text" -ForegroundColor Cyan
}

function Fail([string]$Text) {
    Write-Host ""
    Write-Host $Text -ForegroundColor Red
    exit 1
}

function Get-EnvValue([string]$Key) {
    $path = Join-Path $root ".env"
    if (-not (Test-Path $path)) { return "" }
    $text = [System.IO.File]::ReadAllText($path, [System.Text.Encoding]::UTF8)
    $m = [regex]::Match($text, "(?m)^\s*" + [regex]::Escape($Key) + "=(.*)$")
    if ($m.Success) { return $m.Groups[1].Value.Trim() }
    return ""
}

# 1. Docker engine.
Write-Step "Проверяю Docker..."
docker info *> $null
if ($LASTEXITCODE -ne 0) {
    $desktop = Join-Path $env:ProgramFiles "Docker\Docker\Docker Desktop.exe"
    if (Test-Path $desktop) {
        Write-Host "Docker Desktop не запущен, запускаю..." -ForegroundColor Yellow
        Start-Process $desktop | Out-Null
    } else {
        Write-Host "Docker Desktop не найден. Установите Docker Desktop." -ForegroundColor Yellow
    }
    $ready = $false
    for ($i = 0; $i -lt 90; $i++) {
        Start-Sleep -Seconds 2
        docker info *> $null
        if ($LASTEXITCODE -eq 0) { $ready = $true; break }
    }
    if (-not $ready) { Fail "Docker engine не запустился. Откройте Docker Desktop вручную и повторите." }
}
Write-Host "Docker готов." -ForegroundColor Green

# 2. Compose files.
$composeFiles = @()
if ($Mode -eq "lite") { $composeFiles = @("-f", "deploy/docker-compose.lite.yml") }
$compose = @("compose", "--env-file", ".env") + $composeFiles
if ($Infra -and $Mode -eq "full") { $compose += @("--profile", "infra") }

# 3. .env.
$envPath = Join-Path $root ".env"
if (-not (Test-Path $envPath)) {
    Copy-Item (Join-Path $root ".env.example") $envPath
    Write-Host "Создан .env из .env.example" -ForegroundColor Yellow
}

$appPort = Get-EnvValue "APP_PORT"
if (-not $appPort) { $appPort = "8080" }

# 3b. Проверяем, что порт свободен (если наш app ещё не запущен).
$appRunning = $false
try {
    $running = & docker @compose ps --services --filter "status=running" 2>$null
    if ($running -contains "app") { $appRunning = $true }
} catch {}

if (-not $appRunning) {
    try {
        $busy = Get-NetTCPConnection -LocalPort ([int]$appPort) -State Listen -ErrorAction SilentlyContinue
        if ($busy) {
            $pid2 = ($busy | Select-Object -First 1).OwningProcess
            Fail "Порт $appPort уже занят другим процессом (PID $pid2). Освободите его или поменяйте APP_PORT в .env."
        }
    } catch {}
}

if ($Mode -eq "lite") {
    Write-Host "Стек: lite (postgres, redis, livekit, livekit-egress, app) — без Kafka и мониторинга." -ForegroundColor Gray
    Write-Host "      Серверная запись звонков включена; первый запуск скачивает livekit/egress (~1.2 ГБ)." -ForegroundColor Gray
} elseif ($Infra) {
    Write-Host "Стек: full + infra (kafka, prometheus, grafana, pgadmin)." -ForegroundColor Gray
    try {
        $memGB = [math]::Round(([double](& docker info --format "{{.MemTotal}}" 2>$null)) / 1GB, 1)
        if ($memGB -gt 0 -and $memGB -lt 6) {
            Write-Host "ВНИМАНИЕ: Docker выделено $memGB ГБ, для infra-стека нужно ~6 ГБ." -ForegroundColor Yellow
            Write-Host "          Если контейнеры будут падать — запустите: start.cmd" -ForegroundColor Yellow
        }
    } catch {}
} else {
    Write-Host "Стек: full (postgres, redis, livekit, livekit-egress, app) из deploy/docker-compose.yml." -ForegroundColor Gray
    Write-Host "      Серверная запись звонков включена; первый запуск скачивает livekit/egress (~1.2 ГБ)." -ForegroundColor Gray
    Write-Host "Kafka/Prometheus/Grafana/pgAdmin: start.cmd -Mode full -Infra" -ForegroundColor Gray
}

# 3c. Брандмауэр Windows: порты для доступа с телефона (best effort).
try {
    $isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if ($isAdmin) {
        $rules = @(
            @{ Name = "Jeogram API $appPort"; Proto = "TCP"; Ports = "$appPort" },
            @{ Name = "Jeogram LiveKit 7880"; Proto = "TCP"; Ports = "7880" },
            @{ Name = "Jeogram LiveKit 7881"; Proto = "TCP"; Ports = "7881" },
            @{ Name = "Jeogram LiveKit 7882 UDP"; Proto = "UDP"; Ports = "7882" }
        )
        foreach ($rule in $rules) {
            if (-not (Get-NetFirewallRule -DisplayName $rule.Name -ErrorAction SilentlyContinue)) {
                New-NetFirewallRule -DisplayName $rule.Name -Direction Inbound -Action Allow `
                    -Protocol $rule.Proto -LocalPort $rule.Ports -Profile Any -ErrorAction Stop | Out-Null
            }
        }
        Write-Host "Порты открыты в брандмауэре Windows." -ForegroundColor Green
    } else {
        Write-Host "Совет: один раз запустите start.cmd от имени администратора —" -ForegroundColor DarkGray
        Write-Host "       скрипт откроет порты в брандмауэре, чтобы телефон подключался без вопросов." -ForegroundColor DarkGray
    }
} catch {
    Write-Host "Правила брандмауэра не добавлены: $($_.Exception.Message)" -ForegroundColor Yellow
}

# 4. Build.
Write-Step "Собираю образ jeogram-api:latest..."
& docker @compose build
if ($LASTEXITCODE -ne 0) { Fail "Сборка образа завершилась ошибкой." }

# 5. Start.
Write-Step "Запускаю контейнеры..."
$upArgs = @("up", "-d")
if ($Recreate) { $upArgs += "--force-recreate" }
& docker @compose @upArgs
if ($LASTEXITCODE -ne 0) { Fail "docker compose up завершился ошибкой." }

# 6. Wait for /health.
Write-Step "Жду, пока API ответит /health..."
$healthUrl = "http://127.0.0.1:$appPort/health"
$deadline = (Get-Date).AddSeconds(180)
$healthy = $false
while ((Get-Date) -lt $deadline) {
    try {
        $r = Invoke-WebRequest -UseBasicParsing -TimeoutSec 3 $healthUrl
        if ($r.StatusCode -eq 200) { $healthy = $true; break }
    } catch {}
    Start-Sleep -Seconds 2
}
if (-not $healthy) {
    Write-Host "API не ответил за 3 минуты. Последние логи app:" -ForegroundColor Red
    & docker @compose logs --tail 80 app
    exit 1
}
Write-Host "API отвечает: $healthUrl" -ForegroundColor Green

# 7. Container status.
Write-Step "Контейнеры:"
& docker @compose ps

# 8. Addresses.
$public = Get-EnvValue "PUBLIC_BASE_URL"
if (-not $public) {
    $lan = Get-EnvValue "LAN_IP"
    if (-not $lan) { $lan = "localhost" }
    $public = "http://${lan}:$appPort"
}
$public = $public.TrimEnd("/")

$wsBase = $public
if ($wsBase -like "https://*") { $wsBase = "wss://" + $wsBase.Substring(8) }
elseif ($wsBase -like "http://*") { $wsBase = "ws://" + $wsBase.Substring(7) }

Write-Host ""
Write-Host "------------------------------------------------------------" -ForegroundColor Green
Write-Host "  Готово. Всё запущено." -ForegroundColor Green
Write-Host "------------------------------------------------------------" -ForegroundColor Green
Write-Host "  BASE_URL:  $public"
Write-Host "  Swagger:   $public/swagger/index.html"
Write-Host "  Health:    $public/health"
Write-Host "  WebSocket: $wsBase/ws?token=<access_token>"
Write-Host ""
Write-Host "  Записи:    $public/recordings/<файл>.mp4"
Write-Host "  Контейнеры: jeogram-app, jeogram-postgres, jeogram-redis, jeogram-livekit, jeogram-livekit-egress"
Write-Host "  Логи:       docker compose logs -f app"
Write-Host "  Остановка:  stop.cmd"
Write-Host "------------------------------------------------------------" -ForegroundColor Green

if (-not $NoBrowser) {
    try { Start-Process "$public/swagger/index.html" } catch {}
}
