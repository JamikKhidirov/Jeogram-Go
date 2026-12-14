# Checks the Jeogram WebSocket endpoint (/ws).
#
# Works locally and over Wi-Fi/LAN.
#
# Usage:
#   powershell -ExecutionPolicy Bypass -File scripts/ws-check.ps1
#   powershell -ExecutionPolicy Bypass -File scripts/ws-check.ps1 -BaseUrl http://192.168.1.50:8080
#   powershell -ExecutionPolicy Bypass -File scripts/ws-check.ps1 -BaseUrl http://192.168.1.50:8080 -Seconds 60
#   powershell -ExecutionPolicy Bypass -File scripts/ws-check.ps1 -BaseUrl http://192.168.1.50:8080 -Token <access_token>
#
# Default mode creates two temporary users, makes them contacts, creates a
# private chat, connects user A via WebSocket and sends a message as user B.
# You should see a "message.new" event. This proves that HTTP + WebSocket +
# database all work (also from another device in the same network).
#
# -Quick       only connect and listen (no test users / messages)
# -Token ...   use an existing access token (implies -Quick)

param(
    [string]$BaseUrl = "http://localhost:8080",
    [string]$Token = "",
    [string]$Email = "",
    [string]$Password = "",
    [int]$Seconds = 25,
    [switch]$Quick
)

$ErrorActionPreference = "Stop"
$BaseUrl = $BaseUrl.TrimEnd('/')

function Invoke-Api {
    param([string]$Method, [string]$Path, $Body, [string]$Token)
    $headers = @{}
    if ($Token) { $headers['Authorization'] = "Bearer $Token" }
    $params = @{
        Method      = $Method
        Uri         = "$BaseUrl$Path"
        Headers     = $headers
        ContentType = "application/json"
    }
    if ($null -ne $Body) { $params['Body'] = ($Body | ConvertTo-Json -Depth 8) }
    return Invoke-RestMethod @params
}

function New-TestUser {
    param([string]$Prefix)
    $suffix = [guid]::NewGuid().ToString('N').Substring(0, 10)
    $body = @{
        email    = "$Prefix`_$suffix@example.com"
        username = "$Prefix$suffix"
        password = 'Passw0rd!23'
    }
    $r = Invoke-Api -Method Post -Path '/auth/register' -Body $body
    if (-not $r.data.access_token) { throw "register failed: $($r | ConvertTo-Json -Depth 5)" }
    return @{ Token = $r.data.access_token; Id = $r.data.user.id; Email = $body.email }
}

function Receive-WsEvent {
    param($Ws, [int]$TimeoutMs)
    $buffer = New-Object byte[] 16384
    $ms = New-Object System.IO.MemoryStream
    $cts = [System.Threading.CancellationTokenSource]::new([TimeSpan]::FromMilliseconds($TimeoutMs))
    try {
        while ($true) {
            $seg = [ArraySegment[byte]]::new($buffer)
            $res = $Ws.ReceiveAsync($seg, $cts.Token).GetAwaiter().GetResult()
            if ($res.MessageType -eq [System.Net.WebSockets.WebSocketMessageType]::Close) { return $null }
            if ($res.Count -gt 0) { $ms.Write($buffer, 0, $res.Count) }
            if ($res.EndOfMessage) {
                $text = [System.Text.Encoding]::UTF8.GetString($ms.ToArray())
                $ms.SetLength(0)
                if ($text) { return $text }
            }
        }
    } catch {
        return $null
    } finally {
        $cts.Dispose()
    }
}

$wsToken = $Token
$chatId = $null
$senderToken = $null

if (-not $wsToken -and -not $Quick) {
    Write-Host "Creating two temporary users..." -ForegroundColor Cyan
    $a = New-TestUser -Prefix "wsa"
    $b = New-TestUser -Prefix "wsb"
    $wsToken = $a.Token
    $senderToken = $b.Token
    Write-Host "  user A: $($a.Email)  (WebSocket listener)"
    Write-Host "  user B: $($b.Email)  (sends a message)"

    Invoke-Api -Method Post -Path '/contacts' -Body @{ user_id = $a.Id } -Token $b.Token | Out-Null
    Invoke-Api -Method Post -Path "/contacts/$($b.Id)/accept" -Body @{} -Token $a.Token | Out-Null
    $chat = Invoke-Api -Method Post -Path '/chats/private' -Body @{ user_id = $b.Id } -Token $a.Token
    $chatId = $chat.data.id
    Write-Host "  chat:   $chatId"
} elseif (-not $wsToken -and $Email) {
    $r = Invoke-Api -Method Post -Path '/auth/login' -Body @{ email = $Email; password = $Password }
    $wsToken = $r.data.access_token
}
if (-not $wsToken) { throw "No access token. Pass -Token, or -Email/-Password, or omit -Quick." }

if ($BaseUrl -match '^https://') { $wsBase = $BaseUrl -replace '^https://', 'wss://' }
elseif ($BaseUrl -match '^http://') { $wsBase = $BaseUrl -replace '^http://', 'ws://' }
else { $wsBase = "ws://$BaseUrl" }

$wsUrl = "$wsBase/ws?token=" + [uri]::EscapeDataString($wsToken)
Write-Host ""
Write-Host "Connecting: $($wsUrl.Substring(0, [Math]::Min(80, $wsUrl.Length)))..." -ForegroundColor Cyan

$ws = [System.Net.WebSockets.ClientWebSocket]::new()
$connectCts = [System.Threading.CancellationTokenSource]::new([TimeSpan]::FromSeconds(10))
try {
    [void]$ws.ConnectAsync([Uri]$wsUrl, $connectCts.Token).GetAwaiter().GetResult()
} catch {
    Write-Host "CONNECT FAILED: $($_.Exception.Message)" -ForegroundColor Red
    Write-Host "Check that the server is running, the IP/port is correct, Windows Firewall allows port 8080," -ForegroundColor Yellow
    Write-Host "and that HTTP_HOST=0.0.0.0 in .env (not localhost)." -ForegroundColor Yellow
    exit 1
} finally {
    $connectCts.Dispose()
}
Write-Host "CONNECTED (state: $($ws.State))" -ForegroundColor Green

if ($chatId -and $senderToken) {
    Write-Host "Sending a test message as user B..." -ForegroundColor Cyan
    try {
        Invoke-Api -Method Post -Path '/messages' -Token $senderToken -Body @{
            chat_id = $chatId
            type    = 'text'
            text    = "ws-check $(Get-Date -Format o)"
        } | Out-Null
    } catch {
        Write-Host "Send failed: $($_.Exception.Message)" -ForegroundColor Red
    }
} else {
    Write-Host "Listening for events. Send a message / start a call from another client to see events." -ForegroundColor Cyan
}

Write-Host "Listening for $Seconds seconds... (Ctrl+C to stop)" -ForegroundColor Cyan
$deadline = (Get-Date).AddSeconds($Seconds)
$events = 0
$gotMessage = $false

while ((Get-Date) -lt $deadline -and $ws.State -eq [System.Net.WebSockets.WebSocketState]::Open) {
    $msg = Receive-WsEvent -Ws $ws -TimeoutMs 1000
    if ($null -ne $msg) {
        $events++
        Write-Host "EVENT #${events}: $msg" -ForegroundColor Green
        if ($msg -match '"type"\s*:\s*"message\.new"') { $gotMessage = $true; break }
    }
}

try {
    [void]$ws.CloseAsync([System.Net.WebSockets.WebSocketCloseStatus]::NormalClosure, "bye", [System.Threading.CancellationToken]::None).GetAwaiter().GetResult()
} catch {}
$ws.Dispose()

Write-Host ""
Write-Host "Result: connected OK, received $events event(s)." -ForegroundColor Green
if ($chatId -and -not $gotMessage) {
    Write-Host "WARNING: message.new was not received. Check the server log for errors." -ForegroundColor Yellow
    exit 1
}
exit 0
