$ErrorActionPreference = 'Stop'
$base = 'http://127.0.0.1:18099'
$h = '172.27.10.249'

function New-Conn($body) {
    (Invoke-RestMethod -Method Post -Uri "$base/api/connections" -ContentType 'application/json' -Body ($body | ConvertTo-Json -Compress -Depth 5)).id
}

function Try-Call($label, $url, $body, $method = 'Get') {
    $sw = [Diagnostics.Stopwatch]::StartNew()
    try {
        if ($body) {
            $r = Invoke-RestMethod $url -Method $method -ContentType 'application/json' -Body $body -TimeoutSec 30
        } else {
            $r = Invoke-RestMethod $url -Method $method -TimeoutSec 30
        }
        $sw.Stop()
        $json = ($r | ConvertTo-Json -Compress -Depth 4)
        if ($json.Length -gt 240) { $json = $json.Substring(0, 240) + '…' }
        "{0}: OK {1}ms -> {2}" -f $label, $sw.ElapsedMilliseconds, $json
    } catch {
        $sw.Stop()
        $msg = $_.ErrorDetails.Message
        if (-not $msg) { $msg = $_.Exception.Message }
        "{0}: FAIL {1}ms -> {2}" -f $label, $sw.ElapsedMilliseconds, (($msg -replace '\s+', ' '))
    }
}

Write-Output '===== MongoDB（docker 27017）====='
$m = New-Conn @{ name = '_probe_mongo_docker'; category = 'mongodb'; type = 'mongodb'; host = $h; port = 27017 }
Try-Call 'databases' "$base/api/mongo/$m/databases"
Try-Call 'collections' "$base/api/mongo/$m/collections?database=omni_test"
Try-Call 'find age>=30' "$base/api/mongo/$m/find" (@{ database = 'omni_test'; collection = 'users'; filter = '{"age":{"$gte":30}}'; limit = 10 } | ConvertTo-Json -Compress) 'Post'
Try-Call 'insert' "$base/api/mongo/$m/insert" (@{ database = 'omni_test'; collection = 'users'; doc = '{"name":"delta","age":50}' } | ConvertTo-Json -Compress) 'Post'
Try-Call 'update' "$base/api/mongo/$m/update" (@{ database = 'omni_test'; collection = 'users'; filter = '{"name":"delta"}'; update = '{"$set":{"age":51}}' } | ConvertTo-Json -Compress) 'Post'
Try-Call 'delete' "$base/api/mongo/$m/delete" (@{ database = 'omni_test'; collection = 'users'; filter = '{"name":"delta"}' } | ConvertTo-Json -Compress) 'Post'

Write-Output '===== Elasticsearch（docker 9200）====='
$e = New-Conn @{ name = '_probe_es_docker'; category = 'elasticsearch'; type = 'elasticsearch'; host = $h; port = 9200 }
Try-Call 'health' "$base/api/es/$e/health"
Try-Call 'indices' "$base/api/es/$e/indices"
Try-Call 'mapping' "$base/api/es/$e/mapping?index=omni-test"
Try-Call 'search match_all' "$base/api/es/$e/search" (@{ index = 'omni-test'; query = '{"query":{"match_all":{}},"size":5}' } | ConvertTo-Json -Compress) 'Post'
Try-Call 'index id=gamma-1' "$base/api/es/$e/index" (@{ index = 'omni-test'; id = 'gamma-1'; doc = '{"name":"gamma","level":3}' } | ConvertTo-Json -Compress) 'Post'
Try-Call 'search gamma' "$base/api/es/$e/search" (@{ index = 'omni-test'; query = '{"query":{"match":{"name":"gamma"}}}' } | ConvertTo-Json -Compress) 'Post'
Try-Call 'delete gamma-1' "$base/api/es/$e/delete" (@{ index = 'omni-test'; id = 'gamma-1' } | ConvertTo-Json -Compress) 'Post'

Write-Output '===== RabbitMQ（docker 15672）====='
$r = New-Conn @{ name = '_probe_rabbit_docker'; category = 'rabbitmq'; type = 'rabbitmq'; host = $h; port = 15672; user = 'omni'; password = 'omni123' }
Try-Call 'queues' "$base/api/rabbitmq/$r/queues"
Try-Call 'publish' "$base/api/rabbitmq/$r/publish" (@{ vhost = ''; exchange = 'amq.direct'; routingKey = 'omni-rk'; payload = 'hello from docker stack' } | ConvertTo-Json -Compress) 'Post'
Try-Call 'messages' "$base/api/rabbitmq/$r/messages" (@{ vhost = ''; queue = 'omni-q'; count = 5 } | ConvertTo-Json -Compress) 'Post'
Try-Call 'bindings' "$base/api/rabbitmq/$r/bindings"

Write-Output '===== SSH（docker 2222）====='
$s = New-Conn @{ name = '_probe_ssh_docker'; category = 'ssh'; type = 'ssh'; host = $h; port = 2222; user = 'omnitest'; password = 'OmniTest123' }
Try-Call 'files /config' "$base/api/ssh/$s/files?path=/config"
Try-Call 'write file' "$base/api/ssh/$s/file" (@{ path = '/config/from-omni.txt'; content = "docker stack $(Get-Date -Format o)" } | ConvertTo-Json -Compress) 'Post'
Try-Call 'read file' "$base/api/ssh/$s/file?path=/config/from-omni.txt"
Try-Call 'mkdir' "$base/api/ssh/$s/mkdir" (@{ path = '/config/sub' } | ConvertTo-Json -Compress) 'Post'

foreach ($id in @($m, $e, $r, $s)) {
    try { $null = Invoke-RestMethod -Method Delete "$base/api/connections/$id" } catch {}
}
Write-Output '临时连接已清理'