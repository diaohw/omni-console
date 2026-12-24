# Omni Console 生产构建：前端 dist 内嵌到后端二进制
# 用法：powershell -ExecutionPolicy Bypass -File scripts\build.ps1
$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
$Frontend = Join-Path $Root "frontend"
$Engine = Join-Path $Root "engine"
$Dist = Join-Path $Frontend "dist"
$EmbedDir = Join-Path $Engine "internal\web\dist"

Write-Host "[0/5] 同步版本号（VERSION → 各清单）..." -ForegroundColor Cyan
& node (Join-Path $Root "scripts\sync-version.mjs")
if ($LASTEXITCODE -ne 0) { throw "版本号同步失败（检查根目录 VERSION）" }

Write-Host "[1/5] 构建前端..." -ForegroundColor Cyan
Push-Location $Frontend
try {
    npm run build
} finally {
    Pop-Location
}

if (-not (Test-Path $Dist)) {
    throw "前端构建产物不存在：$Dist"
}

Write-Host "[2/5] 预压缩 dist 到 engine/internal/web/dist ..." -ForegroundColor Cyan
# go:embed 原样嵌入不压缩，19MB 的前端会直接让二进制胖 19MB。
# 这里生成 gz-only 目录（图片/字体原样），运行时由 web.Handler 按 Accept-Encoding 返回。
& node (Join-Path $Root "scripts\gzip-dist.mjs") $Dist $EmbedDir
if ($LASTEXITCODE -ne 0) { throw "前端产物预压缩失败" }

Write-Host "[3/5] 编译后端..." -ForegroundColor Cyan
Push-Location $Engine
try {
    go build -trimpath -ldflags "-s -w" -o bin\omni-engine-server.exe ./cmd/server
} finally {
    Pop-Location
}

Write-Host "[4/5] 完成" -ForegroundColor Green
Write-Host "  二进制: $Engine\bin\omni-engine-server.exe"
Write-Host "  启动后直接访问 http://127.0.0.1:18000/ 即可（前端与 API 同域）"
