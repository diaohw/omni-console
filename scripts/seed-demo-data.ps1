# Omni Console 演示数据灌入：ES 索引 + MongoDB 集合
# 用法：
#   powershell -ExecutionPolicy Bypass -File scripts\seed-demo-data.ps1            # 灌入
#   powershell -ExecutionPolicy Bypass -File scripts\seed-demo-data.ps1 -Reset     # 先清空再灌（可反复跑）
#   ... -Logs 1000 -Orders 200 -MongoUsers 60                                      # 自定义条数
param(
    [string]$Engine = "http://127.0.0.1:18000",
    [string]$EsUrl = "http://127.0.0.1:9200",
    [string]$MongoConn = "389226006021406720",
    [string]$MongoDb = "omni_demo",
    [int]$Logs = 600,
    [int]$Orders = 150,
    [int]$MongoUsers = 40,
    [int]$MongoOrders = 80,
    [int]$MongoEvents = 120,
    [switch]$Reset
)

$ErrorActionPreference = "Stop"

$Services = @("订单服务", "支付服务", "用户服务", "库存服务", "API 网关", "消息中继")
$Levels = @("INFO", "INFO", "INFO", "INFO", "INFO", "INFO", "INFO", "WARN", "WARN", "ERROR")
$Cities = @("北京", "上海", "广州", "深圳", "杭州", "成都", "武汉", "西安")
$Statuses = @("待支付", "已支付", "已发货", "已完成", "已取消")
$Channels = @("App", "小程序", "Web", "开放平台")
$Skus = @(
    @{ sku = "SKU-1001"; name = "机械键盘 87 键"; price = 399.0 },
    @{ sku = "SKU-1002"; name = "27 寸 4K 显示器"; price = 1899.0 },
    @{ sku = "SKU-1003"; name = "降噪耳机"; price = 899.0 },
    @{ sku = "SKU-2001"; name = "人体工学椅"; price = 1299.0 },
    @{ sku = "SKU-2002"; name = "升降桌"; price = 1599.0 },
    @{ sku = "SKU-3001"; name = "USB-C 扩展坞"; price = 249.0 }
)
$Pages = @("/home", "/orders", "/orders/detail", "/cart", "/profile", "/search")
$Agents = @("Mozilla/5.0 (Windows NT 10.0)", "Mozilla/5.0 (Macintosh)", "Mozilla/5.0 (iPhone)")
$CitiesCn = $Cities

function Get-RecentTime([int]$MinutesAgo) {
    (Get-Date).ToUniversalTime().AddMinutes(-$MinutesAgo).ToString("yyyy-MM-ddTHH:mm:ss.fffZ")
}

# 引擎的 insert 走 bson.UnmarshalExtJSON(canonical=true)，日期必须用 canonical 形式：
# { "$date": { "$numberLong": "<epoch millis>" } }；写成 { "$date": "ISO 字符串" } 会被拒绝。
function ConvertTo-MongoDate([datetime]$Value) {
    $millis = [DateTimeOffset]::new($Value.ToUniversalTime()).ToUnixTimeMilliseconds()
    return @{ '$date' = @{ '$numberLong' = "$millis" } }
}

# ---------- Elasticsearch ----------
function Invoke-Es([string]$Method, [string]$Path, $Body) {
    $args = @{ Method = $Method; Uri = "$EsUrl$Path"; TimeoutSec = 30; UseBasicParsing = $true }
    if ($null -ne $Body) {
        $args.Body = $Body
        $args.ContentType = "application/json"
    }
    return Invoke-RestMethod @args
}

function Test-EsIndex([string]$Name) {
    try {
        Invoke-Es "HEAD" "/$Name" $null | Out-Null
        return $true
    } catch {
        return $false
    }
}

function Seed-ES {
    Write-Host "[ES] 目标 $EsUrl" -ForegroundColor Cyan

    if ($Reset) {
        foreach ($idx in @("omni-demo-logs", "omni-demo-orders")) {
            if (Test-EsIndex $idx) {
                Invoke-Es "DELETE" "/$idx" $null | Out-Null
                Write-Host "[ES] 已删除索引 $idx"
            }
        }
    }

    # 日志索引：显式 mapping，方便在 UI 里看到字段类型
    if (-not (Test-EsIndex "omni-demo-logs")) {
        $logsMapping = @{
            settings = @{ number_of_shards = 1; number_of_replicas = 0 }
            mappings = @{
                properties = @{
                    "@timestamp" = @{ type = "date" }
                    level        = @{ type = "keyword" }
                    service      = @{ type = "keyword" }
                    host         = @{ type = "keyword" }
                    trace_id     = @{ type = "keyword" }
                    message      = @{ type = "text"; fields = @{ keyword = @{ type = "keyword"; ignore_above = 256 } } }
                    latency_ms   = @{ type = "integer" }
                    status       = @{ type = "integer" }
                    tags         = @{ type = "keyword" }
                }
            }
        } | ConvertTo-Json -Depth 10
        Invoke-Es "PUT" "/omni-demo-logs" $logsMapping | Out-Null
        Write-Host "[ES] 已创建 omni-demo-logs"
    }

    # 订单索引：带对象与数组字段，验证嵌套展示
    if (-not (Test-EsIndex "omni-demo-orders")) {
        $ordersMapping = @{
            settings = @{ number_of_shards = 1; number_of_replicas = 0 }
            mappings = @{
                properties = @{
                    order_no   = @{ type = "keyword" }
                    amount     = @{ type = "double" }
                    currency   = @{ type = "keyword" }
                    status     = @{ type = "keyword" }
                    channel    = @{ type = "keyword" }
                    created_at = @{ type = "date" }
                    user       = @{ properties = @{ id = @{ type = "keyword" }; name = @{ type = "keyword" }; city = @{ type = "keyword" } } }
                    items      = @{ properties = @{ sku = @{ type = "keyword" }; name = @{ type = "keyword" }; qty = @{ type = "integer" }; price = @{ type = "double" } } }
                }
            }
        } | ConvertTo-Json -Depth 10
        Invoke-Es "PUT" "/omni-demo-orders" $ordersMapping | Out-Null
        Write-Host "[ES] 已创建 omni-demo-orders"
    }

    $sb = [System.Text.StringBuilder]::new()
    for ($i = 1; $i -le $Logs; $i++) {
        $level = $Levels[(Get-Random -Maximum $Levels.Count)]
        $svc = $Services[(Get-Random -Maximum $Services.Count)]
        $status = if ($level -eq "ERROR") { 500 } elseif ($level -eq "WARN") { 429 } else { 200 }
        $latency = if ($level -eq "ERROR") { Get-Random -Minimum 800 -Maximum 3000 } else { Get-Random -Minimum 5 -Maximum 320 }
        $msg = switch ($level) {
            "ERROR" { "$svc 调用下游失败：connection reset by peer（重试 3 次后放弃）" }
            "WARN" { "$svc 响应偏慢，队列积压 $(Get-Random -Minimum 50 -Maximum 900) 条" }
            default { "$svc 处理请求完成，用户 $(Get-Random -Minimum 1 -Maximum $MongoUsers) 查询订单列表" }
        }
        $doc = @{
            "@timestamp" = (Get-RecentTime (Get-Random -Minimum 0 -Maximum 1440))
            level        = $level
            service      = $svc
            host         = "node-{0:d2}" -f (Get-Random -Minimum 1 -Maximum 6)
            trace_id     = [guid]::NewGuid().ToString("N").Substring(0, 16)
            message      = $msg
            latency_ms   = $latency
            status       = $status
            tags         = @(@("prod", "omni") + $(if ($level -ne "INFO") { @("needs-attention") } else { @() }))
        }
        [void]$sb.AppendLine((@{ index = @{ _index = "omni-demo-logs" } } | ConvertTo-Json -Compress))
        [void]$sb.AppendLine(($doc | ConvertTo-Json -Compress -Depth 5))
    }

    for ($i = 1; $i -le $Orders; $i++) {
        $itemCount = Get-Random -Minimum 1 -Maximum 4
        $items = @()
        $amount = 0.0
        for ($k = 0; $k -lt $itemCount; $k++) {
            $p = $Skus[(Get-Random -Maximum $Skus.Count)]
            $qty = Get-Random -Minimum 1 -Maximum 4
            $amount += $p.price * $qty
            $items += @{ sku = $p.sku; name = $p.name; qty = $qty; price = $p.price }
        }
        $uid = Get-Random -Minimum 1 -Maximum $MongoUsers
        $doc = @{
            order_no   = "SO{0}{1:d6}" -f (Get-Date).ToString("yyMMdd"), $i
            amount     = [math]::Round($amount, 2)
            currency   = "CNY"
            status     = $Statuses[(Get-Random -Maximum $Statuses.Count)]
            channel    = $Channels[(Get-Random -Maximum $Channels.Count)]
            created_at = (Get-RecentTime (Get-Random -Minimum 0 -Maximum 10080))
            user       = @{
                id   = "U{0:d4}" -f $uid
                name = "用户$uid"
                city = $CitiesCn[(Get-Random -Maximum $CitiesCn.Count)]
            }
            items      = $items
        }
        [void]$sb.AppendLine((@{ index = @{ _index = "omni-demo-orders" } } | ConvertTo-Json -Compress))
        [void]$sb.AppendLine(($doc | ConvertTo-Json -Compress -Depth 6))
    }

    $payload = $sb.ToString()
    $resp = Invoke-RestMethod -Method Post -Uri "$EsUrl/_bulk?refresh=true" -ContentType "application/x-ndjson" -Body $payload -TimeoutSec 120
    if ($resp.errors) {
        $bad = ($resp.items | Where-Object { $_.index.error } | Select-Object -First 3)
        Write-Warning "[ES] 有文档写入失败：$($bad | ConvertTo-Json -Depth 6 -Compress)"
    }
    Write-Host ("[ES] 写入完成：日志 {0} 条、订单 {1} 条（took {2} ms）" -f $Logs, $Orders, $resp.took) -ForegroundColor Green
}

# ---------- MongoDB（走引擎 API，复用其连接配置与加密口令） ----------
function Invoke-Mongo([string]$Action, $Body) {
    $json = $Body | ConvertTo-Json -Depth 12 -Compress
    return Invoke-RestMethod -Method Post -Uri "$Engine/api/mongo/$MongoConn/$Action" -ContentType "application/json" -Body $json -TimeoutSec 60
}

function Seed-Mongo {
    Write-Host "[Mongo] 连接 $MongoConn / 库 $MongoDb" -ForegroundColor Cyan

    if ($Reset) {
        foreach ($coll in @("users", "orders", "events")) {
            try {
                Invoke-Mongo "delete" @{ database = $MongoDb; collection = $coll; filter = "{}" } | Out-Null
                Write-Host "[Mongo] 已清空 $coll"
            } catch {
                Write-Warning "[Mongo] 清空 $coll 失败（可能不存在）：$($_.Exception.Message)"
            }
        }
    }

    $now = Get-Date
    for ($i = 1; $i -le $MongoUsers; $i++) {
        $doc = @{
            name      = "用户$i"
            email     = "user$i@example.com"
            age       = Get-Random -Minimum 18 -Maximum 60
            city      = $CitiesCn[(Get-Random -Maximum $CitiesCn.Count)]
            roles     = @(if ($i % 7 -eq 0) { "admin" } elseif ($i % 3 -eq 0) { "ops" } else { "member" })
            active    = ($i % 5 -ne 0)
            profile   = @{ level = Get-Random -Minimum 1 -Maximum 9; score = Get-Random -Minimum 0 -Maximum 1000 }
            createdAt = ConvertTo-MongoDate ($now.AddDays(-(Get-Random -Minimum 1 -Maximum 365)))
        }
        Invoke-Mongo "insert" @{ database = $MongoDb; collection = "users"; doc = ($doc | ConvertTo-Json -Depth 8 -Compress) } | Out-Null
    }
    Write-Host "[Mongo] users 写入 $MongoUsers 条"

    for ($i = 1; $i -le $MongoOrders; $i++) {
        $itemCount = Get-Random -Minimum 1 -Maximum 4
        $items = @()
        $amount = 0.0
        for ($k = 0; $k -lt $itemCount; $k++) {
            $p = $Skus[(Get-Random -Maximum $Skus.Count)]
            $qty = Get-Random -Minimum 1 -Maximum 3
            $amount += $p.price * $qty
            $items += @{ sku = $p.sku; name = $p.name; qty = $qty; price = $p.price }
        }
        $created = $now.AddHours(-(Get-Random -Minimum 1 -Maximum 720))
        $doc = @{
            orderNo   = "MO{0}{1:d5}" -f $now.ToString("yyMMdd"), $i
            userId    = Get-Random -Minimum 1 -Maximum $MongoUsers
            amount    = [math]::Round($amount, 2)
            status    = $Statuses[(Get-Random -Maximum $Statuses.Count)]
            channel   = $Channels[(Get-Random -Maximum $Channels.Count)]
            items     = $items
            createdAt = ConvertTo-MongoDate $created
        }
        if ($doc.status -in @("已支付", "已发货", "已完成")) {
            $doc.paidAt = ConvertTo-MongoDate $created.AddMinutes(3)
        }
        Invoke-Mongo "insert" @{ database = $MongoDb; collection = "orders"; doc = ($doc | ConvertTo-Json -Depth 8 -Compress) } | Out-Null
    }
    Write-Host "[Mongo] orders 写入 $MongoOrders 条"

    for ($i = 1; $i -le $MongoEvents; $i++) {
        $doc = @{
            type    = @("page_view", "click", "add_cart", "search", "login")[(Get-Random -Maximum 5)]
            userId  = Get-Random -Minimum 1 -Maximum $MongoUsers
            ts      = ConvertTo-MongoDate ($now.AddMinutes(-(Get-Random -Minimum 1 -Maximum 4320)))
            payload = @{
                page       = $Pages[(Get-Random -Maximum $Pages.Count)]
                ua         = $Agents[(Get-Random -Maximum $Agents.Count)]
                durationMs = Get-Random -Minimum 20 -Maximum 4000
            }
        }
        Invoke-Mongo "insert" @{ database = $MongoDb; collection = "events"; doc = ($doc | ConvertTo-Json -Depth 8 -Compress) } | Out-Null
    }
    Write-Host "[Mongo] events 写入 $MongoEvents 条" -ForegroundColor Green
}

Seed-ES
Seed-Mongo

Write-Host ""
Write-Host "完成。UI 里查看：" -ForegroundColor Green
Write-Host "  ES   : 连接「本地 Elasticsearch」→ 索引 omni-demo-logs / omni-demo-orders"
Write-Host "  Mongo: 连接「本地 MongoDB」→ 库 $MongoDb → users / orders / events"
Write-Host "重跑或清理：加 -Reset 参数（会先删同名索引/集合文档再灌）"
