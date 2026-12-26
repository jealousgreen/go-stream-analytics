param([string]$BaseUrl = "http://127.0.0.1:8080")
$ErrorActionPreference = 'Stop'
1..65 | ForEach-Object {
    $data = @{
        timestamp = (Get-Date).ToUniversalTime().ToString("o")
        cpu = 45
        rps = if ($_ -eq 65) { 900 } else { 500 + ($_ % 5) }
    } | ConvertTo-Json -Compress
    $last = Invoke-RestMethod -Uri "$BaseUrl/metrics" -Method POST -ContentType "application/json" -Body $data
}
$last | ConvertTo-Json -Depth 5
Start-Sleep -Seconds 2
Invoke-RestMethod -Uri "$BaseUrl/analyze" | ConvertTo-Json -Depth 6
curl.exe -s "$BaseUrl/metrics" | Select-String 'stream_(events|anomalies|rolling)'
