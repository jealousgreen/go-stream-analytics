$ErrorActionPreference = 'Continue'
New-Item -ItemType Directory -Force evidence | Out-Null
kubectl get nodes -o wide | Tee-Object evidence/nodes.txt
kubectl -n highload get deploy,pods,svc,hpa,ingress -o wide | Tee-Object evidence/resources.txt
kubectl -n highload top pods | Tee-Object evidence/top.txt
kubectl -n highload describe hpa go-stream | Tee-Object evidence/hpa.txt
kubectl -n highload get events --sort-by=.lastTimestamp | Tee-Object evidence/events.txt
kubectl -n highload logs -l app=go-stream --tail=100 --prefix=true | Tee-Object evidence/go-logs.txt
kubectl -n monitoring get pods,svc | Tee-Object evidence/monitoring.txt
