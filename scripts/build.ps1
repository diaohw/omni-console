# Omni Console 生产构建：前端 dist 内嵌到后端二进制
# 用法：powershell -ExecutionPolicy Bypass -File scripts\build.ps1
$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
$Frontend = Join-Path $Root "frontend"
$Engine = Join-Path $Root "engine"
$Dist = Join-Path $Frontend "dist"
$EmbedDir = Join-Path $Engine "internal\web\dist"

Write-Host "[1/4] 构建前端..." -ForegroundColor Cyan
Push-Location $Frontend
try {
    npm run build
} finally {
    Pop-Location
}

if (-not (Test-Path $Dist)) {
    throw "前端构建产物不存在：$Dist"
}

Write-Host "[2/4] 复制 dist 到 engine/internal/web/dist ..." -ForegroundColor Cyan
if (Test-Path $EmbedDir) {
    Remove-Item $EmbedDir -Recurse -Force
}
New-Item -ItemType Directory -Path $EmbedDir -Force | Out-Null
Copy-Item (Join-Path $Dist "*") $EmbedDir -Recurse -Force

Write-Host "[3/4] 编译后端..." -ForegroundColor Cyan
Push-Location $Engine
try {
    go build -trimpath -ldflags "-s -w" -o bin\omni-engine-server.exe ./cmd/server
} finally {
    Pop-Location
}

Write-Host "[4/4] 完成" -ForegroundColor Green
Write-Host "  二进制: $Engine\bin\omni-engine-server.exe"
Write-Host "  启动后直接访问 http://127.0.0.1:18000/ 即可（前端与 API 同域）"
