# Starts Jeogram locally (go run .) and makes it reachable from other devices
# on the same Wi-Fi/LAN.
#
# Usage (from the project root):
#   powershell -ExecutionPolicy Bypass -File scripts/start-lan-local.ps1
#   powershell -ExecutionPolicy Bypass -File scripts/start-lan-local.ps1 -UseBinary
#
# What it does:
#   1. Detects the IPv4 address of the active network interface.
#   2. Writes LAN_IP and HTTP_HOST=0.0.0.0 into .env.
#   3. Opens Windows Firewall port 8080 (TCP) if run as Administrator.
#   4. Runs `go run .` (or bin\server.exe with -UseBinary).
#
# Options:
#   -NoFirewall   do not touch Windows Firewall rules
#   -NoRun        only update .env and print addresses
#   -UseBinary    run bin\server.exe instead of `go run .`

param(
    [switch]$NoFirewall,
    [switch]$NoRun,
    [switch]$UseBinary
)

$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

# 1. Detect LAN IPv4 (the interface that has a default gateway = real network).
$cfg = Get-NetIPConfiguration |
    Where-Object { $_.IPv4DefaultGateway -ne $null -and $_.NetAdapter.Status -eq "Up" } |
    Select-Object -First 1
if (-not $cfg -or -not $cfg.IPv4Address) {
    throw "Could not detect an IPv4 address. Check your Wi-Fi connection."
}
$ip = @($cfg.IPv4Address)[0].IPAddress
Write-Host "LAN IP: $ip" -ForegroundColor Cyan

# 2. Ensure .env exists and store LAN_IP / HTTP_HOST there.
function Set-EnvValue {
    param([string]$Text, [string]$Key, [string]$Value)
    $pattern = "(?m)^\s*" + [regex]::Escape($Key) + "=.*$"
    $replacement = "$Key=$Value"
    if ([regex]::IsMatch($Text, $pattern)) {
        return [regex]::Replace($Text, $pattern, { param($m) $replacement })
    }
    return ($Text.TrimEnd() + "`r`n$Key=$Value`r`n")
}

$envPath = Join-Path $root ".env"
if (-not (Test-Path $envPath)) {
    Copy-Item (Join-Path $root ".env.example") $envPath
    Write-Host "Created .env from .env.example - check JWT secrets and DB settings." -ForegroundColor Yellow
}

$bytes = [System.IO.File]::ReadAllBytes($envPath)
$hasBom = $bytes.Length -ge 3 -and $bytes[0] -eq 0xEF -and $bytes[1] -eq 0xBB -and $bytes[2] -eq 0xBF
$text = [System.IO.File]::ReadAllText($envPath, [System.Text.Encoding]::UTF8)
$text = Set-EnvValue -Text $text -Key "LAN_IP" -Value $ip
$text = Set-EnvValue -Text $text -Key "HTTP_HOST" -Value "0.0.0.0"
$publicMatch = [regex]::Match($text, "(?m)^\s*PUBLIC_BASE_URL=(.*)$")
if (-not $publicMatch.Success -or $publicMatch.Groups[1].Value.Trim() -eq "") {
    $text = Set-EnvValue -Text $text -Key "PUBLIC_BASE_URL" -Value "http://${ip}:8080"
}
[System.IO.File]::WriteAllText($envPath, $text, (New-Object System.Text.UTF8Encoding($hasBom)))
Write-Host "Updated .env: LAN_IP=$ip, HTTP_HOST=0.0.0.0" -ForegroundColor Green

# Also export for the current process, so `go run .` sees them immediately.
$env:LAN_IP = $ip
$env:HTTP_HOST = "0.0.0.0"
if (-not $env:PUBLIC_BASE_URL) { $env:PUBLIC_BASE_URL = "http://${ip}:8080" }

# 3. Open Windows Firewall ports (requires administrator).
if (-not $NoFirewall) {
    $isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    $rules = @(
        @{ Name = "Jeogram API 8080";        Proto = "TCP"; Port = 8080 },
        @{ Name = "Jeogram LiveKit 7880";    Proto = "TCP"; Port = 7880 },
        @{ Name = "Jeogram LiveKit 7881";    Proto = "TCP"; Port = 7881 },
        @{ Name = "Jeogram LiveKit 7882 UDP"; Proto = "UDP"; Port = 7882 }
    )
    if ($isAdmin) {
        foreach ($r in $rules) {
            Get-NetFirewallRule -DisplayName $r.Name -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
            New-NetFirewallRule -DisplayName $r.Name -Direction Inbound -Action Allow `
                -Protocol $r.Proto -LocalPort $r.Port -Profile Any | Out-Null
        }
        Write-Host "Windows Firewall rules updated" -ForegroundColor Green
    } else {
        Write-Host "Firewall: run PowerShell as Administrator (or run this script from an elevated prompt) to open ports." -ForegroundColor Yellow
        Write-Host '  netsh advfirewall firewall add rule name="Jeogram API 8080" dir=in action=allow protocol=TCP localport=8080 profile=any' -ForegroundColor DarkGray
    }
}

Write-Host ""
Write-Host "Open from a phone/another PC in the SAME Wi-Fi network:" -ForegroundColor Green
Write-Host "  BASE_URL:  http://${ip}:8080   <-- use this in the mobile client"
Write-Host "  Swagger:   http://${ip}:8080/swagger/index.html"
Write-Host "  Health:    http://$ip`:8080/health"
Write-Host "  WebSocket: ws://$ip`:8080/ws?token=<access_token>"
Write-Host "  Socket.IO: ws://$ip`:8080/socket.io/?token=<access_token>&EIO=3&transport=websocket"
Write-Host "  LiveKit:   ws://$ip`:7880"
Write-Host ""
Write-Host "Check realtime end-to-end:" -ForegroundColor Cyan
Write-Host "  go run ./scripts/wsprobe -base http://$ip`:8080"
Write-Host ""

if ($NoRun) { return }

if ($UseBinary -and (Test-Path (Join-Path $root "bin\server.exe"))) {
    & (Join-Path $root "bin\server.exe")
} else {
    go run .
}
