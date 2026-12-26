from datetime import datetime, timezone
import random

from locust import FastHttpUser, task, constant_throughput


class MetricUser(FastHttpUser):
    wait_time = constant_throughput(10)
    network_timeout = 3
    connection_timeout = 3

    @task
    def ingest(self):
        rps = random.gauss(500, 12)
        if random.random() < 0.02:
            rps += 180
        with self.client.post(
            "/metrics",
            json={
                "timestamp": datetime.now(timezone.utc).isoformat(),
                "cpu": round(random.uniform(30, 70), 2),
                "rps": round(rps, 2),
            },
            name="POST /metrics",
            catch_response=True
        ) as response:
            if response.status_code != 200:
                response.failure(str(response.status_code))
