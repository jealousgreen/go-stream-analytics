"""Measure /analyze with and without Redis cache on the same connection."""
import http.client
import statistics
import time
import sys
from urllib.parse import urlparse

base = urlparse(sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:8080")
connection = http.client.HTTPConnection(base.hostname, base.port or 80, timeout=5)

def request(path):
    start = time.perf_counter()
    connection.request("GET", path)
    response = connection.getresponse()
    response.read()
    elapsed = (time.perf_counter() - start) * 1000
    if response.status != 200:
        raise RuntimeError(f"status={response.status}")
    return elapsed, response.getheader("X-Cache")

def summarize(values):
    sorted_values = sorted(values)
    return statistics.mean(values), sorted_values[int(0.95 * (len(values)-1))]

cached, uncached = [], []
for _ in range(250):
    for attempt in range(10):
        request("/analyze")
        ms, header = request("/analyze")
        if header == "HIT":
            break
    else:
        raise RuntimeError(f"Expected HIT, got {header}")
    cached.append(ms)
    ms, header = request("/analyze?cache=off")
    if header != "MISS":
        raise RuntimeError(f"Expected MISS, got {header}")
    uncached.append(ms)

hit_mean, hit_p95 = summarize(cached)
miss_mean, miss_p95 = summarize(uncached)
print(f"Cached: mean={hit_mean:.3f}ms p95={hit_p95:.3f}ms")
print(f"No cache: mean={miss_mean:.3f}ms p95={miss_p95:.3f}ms")
print(f"Mean latency reduction: {(1-hit_mean/miss_mean)*100:.2f}%")
connection.close()
