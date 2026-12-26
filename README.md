# Go Stream Analytics

Итоговый проект по дисциплине «Высоконагруженные системы».

Сервис на Go принимает поток метрик, рассчитывает средние значения CPU и RPS, прогнозирует нагрузку и выявляет аномалии. Проект развернут в Kubernetes на локальном Minikube. Для хранения результатов и кэширования используется Redis, для сбора метрик и построения графиков используются Prometheus и Grafana.

## Как работает сервис

На вход поступают JSON-события с временем, загрузкой CPU и значением RPS. Запросы передаются в буферизированный канал, из которого их читает отдельная goroutine. Для расчета показателей используется скользящее окно из 50 событий.

Прогноз RPS рассчитывается как среднее предыдущих значений. После заполнения окна аномалии определяются по z-score: если абсолютное значение больше 2, событие считается аномальным.

У каждой реплики свое окно. Состояние реплик сохраняется в Redis каждые 250 мс. Ответ на запрос аналитики кэшируется на 1 секунду. При росте нагрузки Kubernetes увеличивает количество реплик с 2 до 5 по показателю CPU.

### API

| Метод | Путь | Назначение |
|---|---|---|
| POST | `/metrics` | Прием события и расчет показателей |
| GET | `/analyze` | Получение аналитики по репликам |
| GET | `/analyze?cache=off` | Получение аналитики без кэша |
| GET | `/metrics` | Метрики для Prometheus |
| GET | `/healthz` | Проверка состояния приложения |
| GET | `/readyz` | Проверка готовности принимать запросы |

## Структура проекта

```text
main.go             HTTP API, Redis, метрики Prometheus
analytics.go        Расчет прогноза и обнаружение аномалий
analytics_test.go   Unit-тесты аналитики
Dockerfile          Сборка приложения
compose.yaml        Запуск через Docker Compose
k8s/                Манифесты Kubernetes, HPA и Ingress
monitoring/         Настройки Helm и дашборды Grafana
load/               Сценарии Locust и тест кэширования
scripts/            PowerShell-скрипты для проверки приложения
```

## Запуск

Для запуска нужны Docker Desktop, Minikube, kubectl и Helm. Команды приведены для Windows PowerShell. Тестирование выполнялось на кластере с 2 CPU и 4 ГБ памяти.

Сборка образа и запуск кластера:

```powershell
docker build -t go-stream:1.0 .
minikube start --driver=docker --cpus=2 --memory=4096
minikube addons enable metrics-server
minikube addons enable ingress
minikube image load go-stream:1.0
kubectl apply -f k8s/00-namespace.yaml
```

Unit-тесты запускаются автоматически при сборке Docker-образа.

Установка Redis через Helm:

```powershell
helm repo add bitnami https://charts.bitnami.com/bitnami
helm repo update
helm upgrade --install redis bitnami/redis -n highload -f monitoring/redis-values.yaml --wait --timeout 5m
```

При использовании Redis из Helm в файле `k8s/20-service.yaml` должен быть указан адрес `redis-master:6379`. В секции `securityContext` контейнера приложения нужно установить `runAsUser: 10001`, чтобы pod запускался от непривилегированного пользователя.

```powershell
kubectl apply -f k8s/20-service.yaml
kubectl apply -f k8s/30-hpa.yaml
kubectl apply -f k8s/40-ingress.yaml
kubectl -n highload rollout status deployment/go-stream
kubectl -n highload get deploy,pods,svc,hpa,ingress
```

Для доступа к приложению открыть отдельное окно PowerShell:

```powershell
kubectl -n ingress-nginx port-forward svc/ingress-nginx-controller 8080:80
```

Проверить API в другом окне:

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\smoke.ps1
curl.exe http://localhost:8080/analyze
```

## Мониторинг

```powershell
helm repo add grafana https://grafana.github.io/helm-charts
helm repo update
kubectl create namespace monitoring
helm upgrade --install prometheus oci://ghcr.io/prometheus-community/charts/prometheus -n monitoring -f monitoring/prometheus-values.yaml --wait --timeout 5m
kubectl -n monitoring create configmap stream-dashboards --from-file=monitoring/traffic.json --from-file=monitoring/analytics.json --from-file=monitoring/scaling.json
helm upgrade --install grafana grafana/grafana -n monitoring -f monitoring/grafana-values.yaml --wait --timeout 5m
```

Для Prometheus использовался OCI-репозиторий, поскольку при загрузке чарта из GitHub Releases возникла ошибка DNS.

В отдельных окнах PowerShell:

```powershell
kubectl -n monitoring port-forward svc/prometheus-server 9090:80
kubectl -n monitoring port-forward svc/grafana 3000:80
```

Prometheus доступен по адресу http://localhost:9090, Grafana по адресу http://localhost:3000. Для входа в Grafana используется admin, пароль можно получить из секрета Kubernetes:

```powershell
$secret = kubectl -n monitoring get secret grafana -o json | ConvertFrom-Json
[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret.data.'admin-password'))
```

В Grafana в папке Highload доступны три дашборда: Traffic and latency, Streaming analytics и Kubernetes scaling. В Prometheus настроено правило HighAnomalyRate, которое срабатывает при более чем 5 аномалиях за минуту в течение 15 секунд.

## Нагрузочное тестирование

Locust запускается внутри Kubernetes и отправляет запросы через Service. Каждый тест длится 5 минут.

```powershell
kubectl -n highload create configmap locust-script --from-file=load/locustfile.py --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f load/job-500.yaml
kubectl -n highload wait --for=condition=Ready pod -l job-name=load-500 --timeout=180s
kubectl -n highload logs -f job/load-500
```

После окончания первого теста и снижения нагрузки запускается второй:

```powershell
kubectl apply -f load/job-1000.yaml
kubectl -n highload wait --for=condition=Ready pod -l job-name=load-1000 --timeout=180s
kubectl -n highload logs -f job/load-1000
```

Для наблюдения за масштабированием можно запустить `scripts/watch-scaling.ps1`. При повторном тестировании нужно предварительно удалить соответствующий Job.

## Результаты

### Locust

| Показатель | 50 пользователей | 120 пользователей |
|---|---:|---:|
| Запросов в секунду | 495,71 | 1171,60 |
| Всего запросов | 148 472 | 350 816 |
| Ошибок | 0 | 5 |
| Средняя задержка, мс | 3 | 10 |
| p95, мс | 7 | 22 |
| Успешные запросы | 100% | 99,9986% |

При росте нагрузки HPA увеличил количество реплик до 5. После окончания теста количество реплик постепенно вернулось к 2. Правило HighAnomalyRate в Prometheus сработало.

### Аналитика и оптимизация

| Показатель | Результат |
|---|---:|
| Точность прогноза (отклонение не более 10%) | 98,49% |
| Точность классификации | 98,16% |
| Ложные срабатывания (FPR) | 1,86% |
| Recall | 100% |
| Размер Docker-образа на диске | 24,6 МБ |
| Среднее время ответа с кэшем | 2,673 мс |
| Среднее время ответа без кэша | 2,758 мс |
| Снижение средней задержки | 3,09% |

Все три unit-теста прошли успешно. Тестирование аналитики проводилось на синтетических данных. Для сравнения кэшированных и некэшированных ответов использовался скрипт `load/cache_bench.py`.

```powershell
python load/cache_bench.py
kubectl -n highload exec redis-master-0 -- redis-cli CONFIG GET maxmemory-policy
```

Redis использует политику вытеснения allkeys-lru. Кэширование уменьшило среднее время ответа, но целевой результат в 20% в этом эксперименте получить не удалось.

По результатам работы сервис достиг требуемой производительности в 1000 запросов в секунду и задержки p95 менее 50 мс. Пять ошибок второго теста зафиксированы в логах Locust. Долгосрочный SLA не оценивался. В приложении предусмотрен pprof, отдельный профиль CPU не снимался.

Логи нагрузочных тестов и состояние ресурсов Kubernetes приложены к отчету отдельным архивом. Скриншоты работы приложения, мониторинга и тестов находятся в отчете.
