# Omni Console 开发态一键启动：后端引擎 + 前端 Vite dev server
#
# 只管这两个进程。存储库（PostgreSQL）等外部依赖不归它管：
# 库没起好时引擎会启动失败，下面会打印 engine.err 的尾部，前端照常起来。
#
# 用法：
#   .\scripts\start.cmd               双击（等价于下面第一条）
#   powershell -ExecutionPolicy Bypass -File scripts\start.ps1
#   .\scripts\start.ps1 -Restart      先结束占用端口的旧进程再启动
#   .\scripts\stop.cmd                停止（等价于 scripts\stop.ps1）
#   .\scripts\start.ps1 -NoBrowser    启动后不自动打开浏览器
#
# 日志：logs\engine.out / engine.err / vite.out / vite.err
param(
    [int]$EnginePort = 18000,
    [int]$WebPort = 5174,
    [switch]$Restart,
    [switch]$Stop,
    [switch]$NoBrowser
)

$ErrorActionPreference = "Stop"
# 让重定向到文件的日志也是 UTF-8（PowerShell 5.1 默认用控制台代码页，中文会变问号）
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch { }

$Root      = Split-Path -Parent $PSScriptRoot
$Frontend  = Join-Path $Root "frontend"
$Engine    = Join-Path $Root "engine"
$LogDir    = Join-Path $Root "logs"
$EngineExe = Join-Path $Engine "bin\omni-engine-server.exe"
$ViteJs    = Join-Path $Frontend "node_modules\vite\bin\vite.js"

New-Item -ItemType Directory -Force -Path $LogDir | Out-Null

function Say($msg, $color = "Cyan") { Write-Host "[omni] $msg" -ForegroundColor $color }

function Get-PortOwner([int]$Port) {
    try {
        $conn = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction Stop |
            Select-Object -First 1
        if (-not $conn) { return $null }
        $proc = Get-Process -Id $conn.OwningProcess -ErrorAction SilentlyContinue
        return [pscustomobject]@{ Id = $conn.OwningProcess; Name = $proc.ProcessName }
    } catch { return $null }
}

function Stop-PortOwner([int]$Port, [string]$Label) {
    $owner = Get-PortOwner $Port
    if (-not $owner) { return $false }
    Say "$Label 端口 $Port 被 $($owner.Name) ($($owner.Id)) 占用，结束该进程" "Yellow"
    Stop-Process -Id $owner.Id -Force -ErrorAction SilentlyContinue
    for ($i = 0; $i -lt 20 -and (Get-PortOwner $Port); $i++) { Start-Sleep -Milliseconds 250 }
    return $true
}

function Wait-Http([string]$Url, [int]$TimeoutSec) {
    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    while ((Get-Date) -lt $deadline) {
        try {
            $resp = Invoke-WebRequest -Uri $Url -UseBasicParsing -TimeoutSec 3
            if ($resp.StatusCode -ge 200 -and $resp.StatusCode -lt 500) { return $true }
        } catch { }
        Start-Sleep -Milliseconds 500
    }
    return $false
}

function Show-Tail([string]$Path, [string]$Label) {
    if (-not (Test-Path $Path)) { return }
    $tail = Get-Content -LiteralPath $Path -Tail 15 -ErrorAction SilentlyContinue
    if (-not $tail) { return }
    Say "$Label 最近输出（$Path）：" "Yellow"
    $tail | ForEach-Object { Write-Host "    $_" -ForegroundColor DarkGray }
}

# ---------- 停止 ----------
# 停止逻辑单独放在 stop.ps1（双击入口 scripts\stop.cmd），这里只做转发，
# 免得两处各维护一份收尾流程。
if ($Stop) {
    & (Join-Path $PSScriptRoot "stop.ps1") -EnginePort $EnginePort -WebPort $WebPort
    exit $LASTEXITCODE
}

# ---------- 依赖检查 ----------
if (-not (Test-Path $EngineExe)) {
    $go = (Get-Command go -ErrorAction SilentlyContinue).Source
    if (-not $go) {
        throw "找不到 $EngineExe，且本机没有 Go 工具链。请先运行 scripts\build.ps1，或自行 go build。"
    }
    Say "未找到引擎二进制，开始编译（go build）..." "Yellow"
    Push-Location $Engine
    try {
        & $go build -trimpath -ldflags "-s -w" -o "bin\omni-engine-server.exe" ./cmd/server
    } finally { Pop-Location }
    if (-not (Test-Path $EngineExe)) { throw "引擎编译失败，请手动查看输出。" }
}

$node = (Get-Command node -ErrorAction SilentlyContinue).Source
if (-not $node) { throw "找不到 node，请先安装 Node.js（前端 dev server 依赖）。" }

if (-not (Test-Path $ViteJs)) {
    Say "frontend\node_modules 不完整，先执行 npm install ..." "Yellow"
    Push-Location $Frontend
    try {
        & npm install
    } finally { Pop-Location }
    if (-not (Test-Path $ViteJs)) { throw "npm install 后仍找不到 vite，请手动在 frontend 下安装依赖。" }
}

# ---------- 启动引擎 ----------
$engineBusy = Get-PortOwner $EnginePort
if ($engineBusy -and $Restart) { Stop-PortOwner $EnginePort "引擎" | Out-Null; $engineBusy = $null }

$engineOk = $false
if ($engineBusy) {
    if (Wait-Http "http://127.0.0.1:$EnginePort/healthz" 3) {
        Say "引擎已在 $EnginePort 运行，跳过启动" "Yellow"
        $engineOk = $true
    } else {
        Say "端口 $EnginePort 被 $($engineBusy.Name) ($($engineBusy.Id)) 占用且不是可用引擎（换端口 -EnginePort，或 -Restart）" "Red"
    }
} else {
    Say "启动引擎 http://127.0.0.1:$EnginePort ..."
    $engineProc = Start-Process -FilePath $EngineExe `
        -ArgumentList "-mode standalone -addr 127.0.0.1:$EnginePort" `
        -WorkingDirectory $Engine `
        -RedirectStandardOutput (Join-Path $LogDir "engine.out") `
        -RedirectStandardError  (Join-Path $LogDir "engine.err") `
        -WindowStyle Hidden -PassThru
    $engineProc.Id | Set-Content -LiteralPath (Join-Path $LogDir "engine.pid")

    if (Wait-Http "http://127.0.0.1:$EnginePort/healthz" 40) {
        $engineOk = $true
    } else {
        Say "引擎没起来：前端照常启动，但接口会 502（存储库等外部依赖没连上时同样如此）" "Red"
        Show-Tail (Join-Path $LogDir "engine.err") "引擎"
        Show-Tail (Join-Path $LogDir "engine.out") "引擎"
    }
}

# ---------- 启动前端 ----------
$webBusy = Get-PortOwner $WebPort
if ($webBusy -and $Restart) { Stop-PortOwner $WebPort "前端" | Out-Null; $webBusy = $null }

if ($webBusy) {
    if (Wait-Http "http://localhost:$WebPort/" 3) {
        Say "前端已在 $WebPort 运行，跳过启动" "Yellow"
    } else {
        throw "端口 $WebPort 被 $($webBusy.Name) ($($webBusy.Id)) 占用。换端口用 -WebPort，或加 -Restart。"
    }
} else {
    Say "启动前端 http://localhost:$WebPort ..."
    $viteProc = Start-Process -FilePath $node `
        -ArgumentList @($ViteJs, "--port", "$WebPort", "--strictPort") `
        -WorkingDirectory $Frontend `
        -RedirectStandardOutput (Join-Path $LogDir "vite.out") `
        -RedirectStandardError  (Join-Path $LogDir "vite.err") `
        -WindowStyle Hidden -PassThru
    $viteProc.Id | Set-Content -LiteralPath (Join-Path $LogDir "vite.pid")

    if (-not (Wait-Http "http://localhost:$WebPort/" 60)) {
        Show-Tail (Join-Path $LogDir "vite.err") "前端"
        Show-Tail (Join-Path $LogDir "vite.out") "前端"
        throw "前端未能在 60 秒内就绪，已退出。"
    }
}

# ---------- 完成 ----------
Say "启动完成" "Green"
Write-Host "    前端   http://localhost:$WebPort/"
if ($engineOk) {
    Write-Host "    引擎   http://127.0.0.1:$EnginePort/  (健康检查 /healthz)"
} else {
    Write-Host "    引擎   未就绪 — 看 logs\engine.err" -ForegroundColor Red
}
Write-Host "    日志   $LogDir"
Write-Host "    停止   .\scripts\stop.cmd"

if (-not $NoBrowser) { Start-Process "http://localhost:$WebPort/" }
if (-not $engineOk) { exit 1 }