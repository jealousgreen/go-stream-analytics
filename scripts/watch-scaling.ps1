New-Item -ItemType Directory -Force evidence | Out-Null
while ($true) {
    (Get-Date).ToString('o') | Tee-Object -FilePath evidence/scaling.txt -Append
    kubectl -n highload get hpa go-stream | Tee-Object -FilePath evidence/scaling.txt -Append
    kubectl -n highload get pods -l app=go-stream | Tee-Object -FilePath evidence/scaling.txt -Append
    kubectl -n highload top pods | Tee-Object -FilePath evidence/scaling.txt -Append
    Start-Sleep -Seconds 10
}
