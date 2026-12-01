# Starts Jeogram and makes it reachable from other devices on the same Wi-Fi/LAN.
#
# Usage (from the project root):
#   powershell -ExecutionPolicy Bypass -File scripts/start-lan.ps1
#
# What it does:
#   1. Detects the IPv4 address of the active network interface.
#   2. Writes LAN_IP into .env (creates .env from .env.example if missing).
#   3. Opens Windows Firewall ports 8080, 7880, 7881 (TCP) and 7882 (UDP).
#   4. Runs `docker compose up -d --build`.

$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

# 1. Detect LAN IPv4 (the interface that has a default gateway = real network).
$cfg = Get-NetIPConfiguration |
    Where-Object { $_.IPv4DefaultGateway -ne $null -and $_.NetAdapter.Status -eq "Up" } |
    Select-Object -First 1
if (-not $cfg -or -not $cfg.IPv4Address) {
    throw "Не удалось определить IPv4-адрес. Проверьте подключение к Wi-Fi."
}
$ip = @($cfg.IPv4Address)[0].IPAddress
Write-Host "LAN IP: $ip" -ForegroundColor Cyan

# 2. Ensure .env exists and store LAN_IP there (UTF-8 without BOM).
$envPath = Join-Path $root ".env"
if (-not (Test-Path $envPath)) {
    Copy-Item (Join-Path $root ".env.example") $envPath
    Write-Host "Создан .env из .env.example — заполните JWT_ACCESS_SECRET/JWT_REFRESH_SECRET" -ForegroundColor Yellow
}
$text = [System.IO.File]::ReadAllText($envPath)
if ($text -match "(?m)^LAN_IP=.*$") {
    $text = [regex]::Replace($text, "(?m)^LAN_IP=.*$", "LAN_IP=$ip")
} else {
    $text = $text.TrimEnd() + "`r`nLAN_IP=$ip`r`n"
}
[System.IO.File]::WriteAllText($envPath, $text, (New-Object System.Text.UTF8Encoding($false)))

# 3. Open Windows Firewall ports (requires administrator).
$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if ($isAdmin) {
    $rules = @(
        @{ Name = "Jeogram API 8080";        Proto = "TCP"; Port = 8080 },
        @{ Name = "Jeogram LiveKit 7880";    Proto = "TCP"; Port = 7880 },
        @{ Name = "Jeogram LiveKit 7881";    Proto = "TCP"; Port = 7881 },
        @{ Name = "Jeogram LiveKit 7882 UDP"; Proto = "UDP"; Port = 7882 }
    )
    foreach ($r in $rules) {
        Get-NetFirewallRule -DisplayName $r.Name -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
        New-NetFirewallRule -DisplayName $r.Name -Direction Inbound -Action Allow `
            -Protocol $r.Proto -LocalPort $r.Port -Profile Any | Out-Null
    }
    Write-Host "Правила брандмауэра обновлены" -ForegroundColor Green
} else {
    Write-Host "Запустите PowerShell от администратора, чтобы открыть порты в брандмауэре." -ForegroundColor Yellow
}

# 4. Build and start the stack.
docker compose up -d --build
if ($LASTEXITCODE -ne 0) {
    throw "docker compose завершился с ошибкой"
}

Write-Host ""
Write-Host "Готово. Откройте с телефона/другого ПК в той же Wi-Fi-сети:" -ForegroundColor Green
Write-Host "  Swagger: http://$ip`:8080/swagger/index.html"
Write-Host "  Health:  http://$ip`:8080/health"
Write-Host "  LiveKit: ws://$ip`:7880"
