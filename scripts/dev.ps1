# Omni Console 源码直跑：引擎走 go run（不产出 bin 文件），前端走 vite dev。
#
# 用法（任意目录；scripts\startup.bat 与全局命令 omni 都转发到这里）：
#   .\scripts\dev.ps1             # 启动（默认 start）
#   .\scripts\dev.ps1 restart     # 重启：改完 Go 代码用它，无需手动 go build
#   .\scripts\dev.ps1 stop        # 停止引擎 + 前端
#   .\scripts\dev.ps1 status      # 看端口与健康状态
#   .\scripts\dev.ps1 start -Build  # 改为 go build 产物启动（PID 更干净，仍需重启才生效）
#
# 引擎每次启动都由 go 工具链从源码编译到临时目录（go run），所以不需要维护 bin 产物；
# 前端由 vite HMR 自动热更新，不用重启。
param(
    [Parameter(Position = 0)]
    [ValidateSet("start", "stop", "restart", "status")]
    [string]$Action = "start",
    [int]$EnginePort = 18000,
    [int]$WebPort = 5174,
    [switch]$NoBrowser,
    [switch]$Build
)

$ErrorActionPreference = "Stop"
# 重定向到文件的日志也走 UTF-8，否则 PowerShell 5.1 会把中文写成问号
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch { }

$Root      = Split-Path -Parent $PSScriptRoot
$EngineDir = Join-Path $Root "engine"
$Frontend  = Join-Path $Root "frontend"
$LogDir    = Join-Path $Root "logs"
$EngineExe = Join-Path $EngineDir "bin\omni-engine-server.exe"
$ViteJs    = Join-Path $Frontend "node_modules\vite\bin\vite.js"
$EnginePid = Join-Path $LogDir "dev-engine.pid"
$WebPid    = Join-Path $LogDir "dev-web.pid"

New-Item -ItemType Directory -Force -Path $LogDir | Out-Null

function Say($msg, $color = "Cyan") { Write-Host "[omni] $msg" -ForegroundColor $color }

function Get-PortOwner([int]$Port) {
    try {
        $conn = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction Stop | Select-Object -First 1
        if (-not $conn) { return $null }
        $proc = Get-Process -Id $conn.OwningProcess -ErrorAction SilentlyContinue
        return [pscustomobject]@{ Id = $conn.OwningProcess; Name = $proc.ProcessName }
    } catch { return $null }
}

function Test-Health([int]$Port) {
    try {
        return (Invoke-WebRequest "http://127.0.0.1:$Port/healthz" -UseBasicParsing -TimeoutSec 3).Content.Trim() -eq "ok"
    } catch { return $false }
}

# vite 的首屏是现场转换出来的，冷启动/依赖预构建时单次响应可能超过 2 秒（实测可达 2~5 秒），
# 所以超时给足并重试一次，避免把"慢"误判成"端口被别的程序占了"。
function Test-Web([int]$Port) {
    for ($i = 0; $i -lt 2; $i++) {
        try {
            $r = Invoke-WebRequest "http://localhost:$Port/" -UseBasicParsing -TimeoutSec 6
            return ($r.StatusCode -ge 200 -and $r.StatusCode -lt 500)
        } catch {
            if ($i -eq 0) { Start-Sleep -Milliseconds 700 }
        }
    }
    return $false
}

function Wait-Until([scriptblock]$Check, [int]$TimeoutSec) {
    $deadline = (Get-Date).AddSeconds($TimeoutSec)
    while ((Get-Date) -lt $deadline) {
        if (& $Check) { return $true }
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

function Stop-PidFile([string]$PidFile, [string]$Label) {
    if (-not (Test-Path $PidFile)) { return }
    $recorded = Get-Content -LiteralPath $PidFile -ErrorAction SilentlyContinue | Select-Object -First 1
    Remove-Item -LiteralPath $PidFile -Force -ErrorAction SilentlyContinue
    if (-not $recorded) { return }
    $p = Get-Process -Id $recorded -ErrorAction SilentlyContinue
    if ($p) {
        Say "结束$Label（pid $recorded，$($p.ProcessName)）" "Yellow"
        Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
    }
}

# 记录的是父进程（go run 是 go.exe），真正监听端口的是它编译出的子进程，
# 所以 PID 之外再按端口兜底一次，确保端口一定放出来。
function Stop-Port([int]$Port, [string]$Label, [int]$TimeoutSec = 10) {
    $owner = Get-PortOwner $Port
    if (-not $owner) { return $true }
    Say "结束占用端口 $Port 的$Label（$($owner.Name) $($owner.Id)）" "Yellow"
    Stop-Process -Id $owner.Id -Force -ErrorAction SilentlyContinue
    if (Wait-Until { -not (Get-PortOwner $Port) } $TimeoutSec) { return $true }
    Say "端口 $Port 仍被占用，请手动处理" "Red"
    return $false
}

# ---------------- 引擎 ----------------
function Start-Engine {
    if (Get-PortOwner $EnginePort) {
        if (Test-Health $EnginePort) {
            Say "引擎已在 $EnginePort 运行，跳过启动（要换源码就 dev.ps1 restart）" "Yellow"
            return $true
        }
        Say "端口 $EnginePort 被占用且 /healthz 不通过（换端口 -EnginePort 或先 dev.ps1 stop）" "Red"
        return $false
    }

    # go run 也要满足 //go:embed all:dist，缺了会直接编译失败
    if (-not (Test-Path (Join-Path $EngineDir "internal\web\dist\index.html"))) {
        Say "engine\internal\web\dist 不存在：先跑 scripts\build.ps1（会构建前端并复制 dist）" "Red"
        return $false
    }

    $go = (Get-Command go -ErrorAction SilentlyContinue).Source
    if (-not $go) { Say "找不到 go 工具链（go run 需要它）" "Red"; return $false }

    $out = Join-Path $LogDir "dev-engine.out"
    $err = Join-Path $LogDir "dev-engine.err"
    $engineArgs = @("-mode", "standalone", "-addr", "127.0.0.1:$EnginePort")

    if ($Build) {
        Say "编译引擎（go build）..."
        Push-Location $EngineDir
        try { & $go build -trimpath -ldflags "-s -w" -o "bin\omni-engine-server.exe" ./cmd/server }
        finally { Pop-Location }
        if (-not (Test-Path $EngineExe)) { Say "引擎编译失败" "Red"; return $false }
        Say "启动引擎 $EnginePort（二进制）..."
        $proc = Start-Process -FilePath $EngineExe -ArgumentList $engineArgs -WorkingDirectory $EngineDir `
            -RedirectStandardOutput $out -RedirectStandardError $err -WindowStyle Hidden -PassThru
    } else {
        Say "启动引擎 $EnginePort（go run 源码直跑，首次要编译十几秒）..."
        $proc = Start-Process -FilePath $go -ArgumentList (@("run", "./cmd/server") + $engineArgs) -WorkingDirectory $EngineDir `
            -RedirectStandardOutput $out -RedirectStandardError $err -WindowStyle Hidden -PassThru
    }
    $proc.Id | Set-Content -LiteralPath $EnginePid

    if (-not (Wait-Until { Test-Health $EnginePort } 120)) {
        Say "引擎没起来" "Red"
        Show-Tail $err "引擎"
        Show-Tail $out "引擎"
        return $false
    }
    Say "引擎就绪 http://127.0.0.1:$EnginePort" "Green"
    return $true
}

function Stop-Engine {
    Stop-PidFile $EnginePid "引擎"
    Stop-Port $EnginePort "引擎" | Out-Null
}

# ---------------- 前端 ----------------
function Start-Web {
    if (Get-PortOwner $WebPort) {
        if (Test-Web $WebPort) {
            Say "前端已在 $WebPort 运行，跳过启动" "Yellow"
            return $true
        }
        Say "端口 $WebPort 有进程（$($owner.Name) $($owner.Id)）在监听，但 HTTP 未响应；可能还在编译首屏，稍等几秒再执行一次 start（或 -WebPort 换端口）" "Red"
        return $false
    }

    $node = (Get-Command node -ErrorAction SilentlyContinue).Source
    if (-not $node) { Say "找不到 node（前端 dev server 需要）" "Red"; return $false }

    if (-not (Test-Path $ViteJs)) {
        Say "frontend\node_modules 不完整，先 npm install ..." "Yellow"
        Push-Location $Frontend
        try { & npm install } finally { Pop-Location }
        if (-not (Test-Path $ViteJs)) { Say "npm install 后仍找不到 vite" "Red"; return $false }
    }

    Say "启动前端 http://localhost:$WebPort ..."
    $proc = Start-Process -FilePath $node -ArgumentList @($ViteJs, "--port", "$WebPort", "--strictPort") `
        -WorkingDirectory $Frontend `
        -RedirectStandardOutput (Join-Path $LogDir "dev-vite.out") `
        -RedirectStandardError (Join-Path $LogDir "dev-vite.err") `
        -WindowStyle Hidden -PassThru
    $proc.Id | Set-Content -LiteralPath $WebPid

    if (-not (Wait-Until { Test-Web $WebPort } 90)) {
        Say "前端没起来" "Red"
        Show-Tail (Join-Path $LogDir "dev-vite.err") "前端"
        return $false
    }
    Say "前端就绪 http://localhost:$WebPort" "Green"
    return $true
}

function Stop-Web {
    Stop-PidFile $WebPid "前端"
    Stop-Port $WebPort "前端" | Out-Null
}

# ---------------- 主流程 ----------------
switch ($Action) {
    "start" {
        $engineOk = Start-Engine
        $webOk = Start-Web
        Write-Host ""
        Say "启动完成" "Green"
        Write-Host "    前端   http://localhost:$WebPort/"
        if ($engineOk) { Write-Host "    引擎   http://127.0.0.1:$EnginePort/  (健康检查 /healthz)" }
        else { Write-Host "    引擎   未就绪 — 看 logs\dev-engine.err" -ForegroundColor Red }
        Write-Host "    日志   $LogDir"
        Write-Host "    停止   omni stop / scripts\dev.ps1 stop"
        if (-not $NoBrowser) { Start-Process "http://localhost:$WebPort/" }
        if (-not ($engineOk -and $webOk)) {
            $e = if ($engineOk) { "OK" } else { "失败" }
            $w = if ($webOk) { "OK" } else { "失败" }
            Say "启动未完成：引擎=$e 前端=$w（原因见上方红字与 logs\ 下的日志）" "Red"
            exit 1
        }
    }
    "stop" {
        Stop-Engine
        Stop-Web
        Say "已停止" "Green"
    }
    "restart" {
        Stop-Engine
        Stop-Web
        Start-Sleep -Milliseconds 300
        $engineOk = Start-Engine
        $webOk = Start-Web
        if (-not $NoBrowser) { Start-Process "http://localhost:$WebPort/" }
        if (-not ($engineOk -and $webOk)) {
            $e = if ($engineOk) { "OK" } else { "失败" }
            $w = if ($webOk) { "OK" } else { "失败" }
            Say "重启未完成：引擎=$e 前端=$w（原因见上方红字与 logs\ 下的日志）" "Red"
            exit 1
        }
        Say "重启完成（Go 代码已按最新源码编译）" "Green"
    }
    "status" {
        $e = Get-PortOwner $EnginePort
        $w = Get-PortOwner $WebPort
        if ($e) {
            # go run 编译出的临时 exe 在 %TEMP%\go-build*，二进制启动的在 bin\ 下
            $exePath = (Get-Process -Id $e.Id -ErrorAction SilentlyContinue).Path
            $mode = if ($exePath -like "*\go-build*") { "go run 源码直跑" }
                    elseif ($exePath -like "*\bin\omni-engine-server.exe") { "go build 产物" }
                    else { $e.Name }
            Say ("引擎  {0}  PID {1}  {2}  healthz={3}" -f $EnginePort, $e.Id, $mode, (Test-Health $EnginePort))
        } else { Say "引擎  $EnginePort  未运行" "Yellow" }
        if ($w) { Say ("前端  {0}  PID {1}  {2}" -f $WebPort, $w.Id, $w.Name) }
        else { Say "前端  $WebPort  未运行" "Yellow" }
    }
}
