# 端到端冒烟：起一个临时引擎（独立 sqlite 库 + 独立端口），
# 建一条达梦连接，然后走 HTTP 接口验证测试连接 / 结构树 / 取数 / DDL。
$ErrorActionPreference = 'Stop'
$root   = 'E:\Workspace\omni-console'
$engine = Join-Path $root 'engine'
$exe    = Join-Path $env:TEMP 'omni-engine-smoke.exe'
$store  = Join-Path $env:TEMP 'omni-smoke.db'
$port   = 18099
$base   = "http://127.0.0.1:$port"

Remove-Item -LiteralPath $store -ErrorAction SilentlyContinue
Push-Location $engine
try { go build -trimpath -o $exe ./cmd/server } finally { Pop-Location }

$proc = Start-Process -FilePath $exe -ArgumentList @(
    '-mode','standalone','-addr',"127.0.0.1:$port",'-store','sqlite','-store-dsn',$store
) -PassThru -WindowStyle Hidden

try {
    $ok = $false
    for ($i=0; $i -lt 40; $i++) {
        try { if ((Invoke-WebRequest "$base/healthz" -UseBasicParsing -TimeoutSec 2).StatusCode -eq 200) { $ok = $true; break } } catch { }
        Start-Sleep -Milliseconds 500
    }
    if (-not $ok) { throw '引擎未就绪' }

    $body = @{
        name='dm-smoke'; type='dm'; host='127.0.0.1'; port=5236
        user='SYSDBA'; password='SYSDBA001'; database='DAMENG'; enabled=$true
        group=''
    } | ConvertTo-Json -Compress

    Write-Host '--- 测试连接'
    $cfg = Invoke-RestMethod -Uri "$base/api/connections" -Method Post -Body $body -ContentType 'application/json'
    Write-Host ("id={0} type={1}" -f $cfg.id, $cfg.type)

    $test = Invoke-RestMethod -Uri "$base/api/connections/test" -Method Post -Body $body -ContentType 'application/json'
    Write-Host ("test => " + ($test | ConvertTo-Json -Compress))

    $id = $cfg.id
    Write-Host '--- 库/模式'
    Invoke-RestMethod "$base/api/database/$id/databases" | ConvertTo-Json -Compress
    Invoke-RestMethod "$base/api/database/$id/schemas"    | ConvertTo-Json -Compress

    Write-Host '--- 表'
    Invoke-RestMethod "$base/api/database/$id/tables?schema=OMNI" | ConvertTo-Json -Compress -Depth 4

    Write-Host '--- 列'
    Invoke-RestMethod "$base/api/database/$id/columns?schema=OMNI&table=T_USER" | ConvertTo-Json -Compress -Depth 5

    Write-Host '--- 索引/外键/视图'
    Invoke-RestMethod "$base/api/database/$id/indexes?schema=OMNI&table=T_USER" | ConvertTo-Json -Compress -Depth 4
    Invoke-RestMethod "$base/api/database/$id/foreignkeys?schema=OMNI&table=T_ORDER" | ConvertTo-Json -Compress -Depth 4
    Invoke-RestMethod "$base/api/database/$id/views?schema=OMNI" | ConvertTo-Json -Compress -Depth 4

    Write-Host '--- 取数'
    Invoke-RestMethod "$base/api/database/$id/table/data?schema=OMNI&table=T_USER&limit=3" | ConvertTo-Json -Compress -Depth 4

    Write-Host '--- 建表语句'
    Invoke-RestMethod "$base/api/database/$id/table/ddl?schema=OMNI&table=T_ORDER" | ConvertTo-Json -Compress -Depth 3

    Write-Host '--- 查询'
    $q = @{ sql='select count(*) as cnt from OMNI.T_ORDER'; database='OMNI' } | ConvertTo-Json -Compress
    Invoke-RestMethod "$base/api/database/$id/query" -Method Post -Body $q -ContentType 'application/json' | ConvertTo-Json -Compress -Depth 4

    Write-Host '--- 统计'
    Invoke-RestMethod "$base/api/database/$id/stats" | ConvertTo-Json -Compress -Depth 3
}
finally {
    Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $exe,$store -ErrorAction SilentlyContinue
}
