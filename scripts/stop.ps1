# Omni Console 开发态一键停止：引擎(18000) + 前端 Vite dev server(5174)
#
# 只管这两个进程。WSL、WSL 里的数据库一概不碰（要停库自己 wsl --shutdown）。
#
# 用法：
#   .\stop.cmd                                          双击（等价于下面第一条）
#   powershell -ExecutionPolicy Bypass -File scripts\stop.ps1
#   .\scripts\stop.ps1 -EnginePort 18001 -WebPort 5175  端口不是默认值时指定
#   .\scripts\stop.ps1 -DryRun                          只列出会被结束的进程，不动手
#
# 收尾顺序：logs\*.pid → 端口占用 → 进程清单兜底（只认本工程的引擎 exe 与本目录的 vite.js）。
# 不会碰别的 node 进程。重复执行是安全的。
param(
    [int]$EnginePort = 18000,
    [int]$WebPort = 5174,
    [switch]$DryRun
)

$ErrorActionPreference = "Stop"
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch { }

$Root      = Split-Path -Parent $PSScriptRoot
$Frontend  = Join-Path $Root "frontend"
$Engine    = Join-Path $Root "engine"
$LogDir    = Join-Path $Root "logs"
$EngineExe = Join-Path $Engine "bin\omni-engine-server.exe"
$ViteJs    = Join-Path $Frontend "node_modules\vite\bin\vite.js"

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

# PID 会被系统复用：删之前确认这个 PID 现在跑的还是我们那个进程，
# 否则宁可漏杀交给端口兜底，也不能误杀别人的 node。
function Test-Owner([string]$Kind, [int]$TargetId) {
    $proc = Get-Process -Id $TargetId -ErrorAction SilentlyContinue
    if (-not $proc) { return $false }
    switch ($Kind) {
        "engine" { return $proc.ProcessName -like "omni-engine-server*" }
        "vite"   { return $proc.ProcessName -like "node*" }
        default  { return $false }
    }
}

function Stop-Proc([int]$TargetId, [string]$Label) {
    # 同一个进程可能在 PID 文件、端口占用、进程清单三处都出现，只报一次
    if ($script:seen.ContainsKey($TargetId)) { return $false }
    $script:seen[$TargetId] = $true
    if ($DryRun) {
        Say "将结束 $Label (PID $TargetId)" "Yellow"
        return $true
    }
    Say "结束 $Label (PID $TargetId)" "Yellow"
    Stop-Process -Id $TargetId -Force -ErrorAction SilentlyContinue
    return $true
}

$script:seen = @{}
$stopped = 0

Say "停止 Omni Console（引擎 $EnginePort / 前端 $WebPort）..."

# ---------- 1. PID 文件 ----------
foreach ($name in @("engine", "vite")) {
    $pidFile = Join-Path $LogDir "$name.pid"
    if (-not (Test-Path $pidFile)) { continue }
    $targetId = 0
    if (-not [int]::TryParse(((Get-Content -LiteralPath $pidFile -Raw) -replace "\s", ""), [ref]$targetId)) {
        Remove-Item -LiteralPath $pidFile -Force -ErrorAction SilentlyContinue
        continue
    }
    if (Test-Owner $name $targetId) {
        if (Stop-Proc $targetId $name) { $stopped++ }
    } elseif (Get-Process -Id $targetId -ErrorAction SilentlyContinue) {
        Say "$name.pid 里的 PID $targetId 已被别的进程占用，跳过（交给端口/清单兜底）" "Yellow"
    }
    if (-not $DryRun) { Remove-Item -LiteralPath $pidFile -Force -ErrorAction SilentlyContinue }
}

# ---------- 2. 端口占用（PID 文件丢了、或手工起的也能收掉） ----------
foreach ($pair in @(@{ Port = $EnginePort; Label = "引擎" }, @{ Port = $WebPort; Label = "前端" })) {
    $owner = Get-PortOwner $pair.Port
    if (-not $owner) { continue }
    Say "$($pair.Label) 端口 $($pair.Port) 仍被 $($owner.Name) ($($owner.Id)) 占用" "Yellow"
    if (Stop-Proc $owner.Id "$($pair.Label) 端口占用") { $stopped++ }
    if (-not $DryRun) {
        for ($i = 0; $i -lt 20 -and (Get-PortOwner $pair.Port); $i++) { Start-Sleep -Milliseconds 250 }
    }
}

# ---------- 3. 进程清单兜底 ----------
# 引擎：只要 exe 是本工程 bin 下那个，换端口起的也算
try {
    Get-CimInstance Win32_Process -Filter "Name = 'omni-engine-server.exe'" -ErrorAction Stop |
        Where-Object { $_.ExecutablePath -and ($_.ExecutablePath -ieq $EngineExe) } |
        ForEach-Object {
            if (Stop-Proc $_.ProcessId "引擎（清单兜底）") { $stopped++ }
        }
} catch { }

# 前端：只认本目录 vite.js 这条命令行，别的 node 不动
try {
    Get-CimInstance Win32_Process -Filter "Name = 'node.exe'" -ErrorAction Stop |
        Where-Object { $_.CommandLine -and $_.CommandLine -like "*$ViteJs*" } |
        ForEach-Object {
            if (Stop-Proc $_.ProcessId "前端 vite（清单兜底）") { $stopped++ }
        }
} catch { }

Start-Sleep -Milliseconds 300

# ---------- 结果 ----------
$leftEngine = Get-PortOwner $EnginePort
$leftWeb = Get-PortOwner $WebPort
if ($DryRun) {
    Say "试运行模式：没有结束任何进程" "Yellow"
    exit 0
}
if ($leftEngine -or $leftWeb) {
    if ($leftEngine) { Say "引擎端口 $EnginePort 仍被 $($leftEngine.Name) ($($leftEngine.Id)) 占用" "Red" }
    if ($leftWeb) { Say "前端端口 $WebPort 仍被 $($leftWeb.Name) ($($leftWeb.Id)) 占用" "Red" }
    Say "剩下的进程可能不是本次启动的，未强行结束；需要的话手动 Stop-Process。" "Red"
    exit 1
}

if ($stopped -eq 0) {
    Say "没有在跑的引擎/前端（已经是停止状态）" "Green"
} else {
    Say "已停止（$stopped 个进程）" "Green"
}
Write-Host "    日志   $LogDir" -ForegroundColor DarkGray
exit 0