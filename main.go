package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"sort"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
)

var (
	processed = promauto.NewCounter(prometheus.CounterOpts{Name: "stream_events_total", Help: "Accepted samples."})
	anomalies = promauto.NewCounter(prometheus.CounterOpts{Name: "stream_anomalies_total", Help: "Detected anomalies."})
	rolling = promauto.NewGauge(prometheus.GaugeOpts{Name: "stream_rolling_rps", Help: "Average input RPS in last 50 samples."})
	latency = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "stream_http_duration_seconds", Help: "HTTP request latency.", Buckets: prometheus.DefBuckets}, []string{"route"})
	requests = promauto.NewCounterVec(prometheus.CounterOpts{Name: "stream_http_requests_total", Help: "HTTP requests."}, []string{"route"})
	cache = promauto.NewCounterVec(prometheus.CounterOpts{Name: "stream_cache_requests_total", Help: "Analysis cache results."}, []string{"result"})
)

type task struct {
	sample Sample
	reply  chan Snapshot
}
type service struct {
	rdb    *redis.Client
	jobs   chan task
	latest atomic.Value
	pod    string
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func newService(ctx context.Context) *service {
	s := &service{
		pod: env("POD_NAME", env("HOSTNAME", "local")),
		rdb: redis.NewClient(&redis.Options{Addr: env("REDIS_ADDR", "localhost:6379"),
			Password: os.Getenv("REDIS_PASSWORD"), DialTimeout: time.Second,
			ReadTimeout: 250 * time.Millisecond, WriteTimeout: 250 * time.Millisecond}),
		jobs: make(chan task, 4096),
	}
	s.latest.Store(Snapshot{Pod: s.pod})
	go s.worker(ctx)
	go s.publisher(ctx)
	return s
}

func (s *service) worker(ctx context.Context) {
	var w Window
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-s.jobs:
			r := w.Update(t.sample)
			r.Pod = s.pod
			s.latest.Store(r)
			processed.Inc()
			rolling.Set(r.Mean)
			if r.Anomaly {
				anomalies.Inc()
			}
			t.reply <- r
		}
	}
}

func (s *service) publisher(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r := s.latest.Load().(Snapshot)
			r.Updated = time.Now().UTC()
			data, _ := json.Marshal(r)
			// A shared hash is a compact read model; old pods are filtered by timestamp.
			c, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			s.rdb.HSet(c, "stream:snapshots", s.pod, data)
			cancel()
		}
	}
}

func jsonResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *service) ingest(w http.ResponseWriter, r *http.Request) {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	var sample Sample
	if d.Decode(&sample) != nil || d.Decode(new(any)) != io.EOF ||
		sample.Timestamp.IsZero() || sample.CPU < 0 || sample.CPU > 100 ||
		sample.RPS < 0 || sample.RPS > 1e9 {
		jsonResponse(w, 400, map[string]string{"error": "invalid metric: timestamp, CPU 0..100, RPS 0..1e9"})
		return
	}
	t := task{sample: sample, reply: make(chan Snapshot, 1)}
	select {
	case s.jobs <- t:
	case <-r.Context().Done():
		return
	default:
		jsonResponse(w, 503, map[string]string{"error": "queue full"})
		return
	}
	select {
	case result := <-t.reply:
		jsonResponse(w, 200, result)
	case <-r.Context().Done():
	}
}

type Analysis struct {
	Generated time.Time  `json:"generated_at"`
	Pods      []Snapshot `json:"pods"`
}

func (s *service) analyze(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
	defer cancel()
	const key = "stream:analysis-cache"
	bypass := r.URL.Query().Get("cache") == "off"
	if !bypass {
		if b, err := s.rdb.Get(ctx, key).Bytes(); err == nil {
			cache.WithLabelValues("hit").Inc()
			w.Header().Set("X-Cache", "HIT")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
			return
		}
	}
	cache.WithLabelValues("miss").Inc()
	result := Analysis{Generated: time.Now().UTC(), Pods: []Snapshot{}}
	items, err := s.rdb.HGetAll(ctx, "stream:snapshots").Result()
	for pod, raw := range items {
		var p Snapshot
		if json.Unmarshal([]byte(raw), &p) == nil {
			if time.Since(p.Updated) < 5*time.Second {
				result.Pods = append(result.Pods, p)
			} else if time.Since(p.Updated) > time.Minute {
				s.rdb.HDel(ctx, "stream:snapshots", pod)
			}
		}
	}
	if err != nil || len(result.Pods) == 0 {
		result.Pods = append(result.Pods, s.latest.Load().(Snapshot))
		w.Header().Set("X-Cache", "LOCAL-FALLBACK")
	} else {
		w.Header().Set("X-Cache", "MISS")
		sort.Slice(result.Pods, func(i, j int) bool { return result.Pods[i].Pod < result.Pods[j].Pod })
		if !bypass {
			data, _ := json.Marshal(result)
			s.rdb.Set(ctx, key, data, time.Second)
		}
	}
	jsonResponse(w, 200, result)
}

func instrument(route string, handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			requests.WithLabelValues(route).Inc()
			latency.WithLabelValues(route).Observe(time.Since(start).Seconds())
		}()
		handler(w, r)
	}
}

func (s *service) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /metrics", instrument("ingest", s.ingest))
	mux.HandleFunc("GET /analyze", instrument("analyze", s.analyze))
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if s.rdb.Ping(r.Context()).Err() != nil {
			http.Error(w, "redis unavailable", 503)
			return
		}
		w.Write([]byte("ready"))
	})
	return mux
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := newService(ctx)
	defer s.rdb.Close()
	debug := http.NewServeMux()
	debug.HandleFunc("/debug/pprof/", pprof.Index)
	debug.HandleFunc("/debug/pprof/profile", pprof.Profile)
	server := &http.Server{Addr: ":8080", Handler: s.routes(), ReadHeaderTimeout: 3*time.Second, IdleTimeout: 30*time.Second}
	go func() {
		// Profiling is limited to loopback; never expose pprof through Ingress.
		if env("ENABLE_PPROF", "false") == "true" {
			log.Print(http.ListenAndServe("127.0.0.1:6060", debug))
		}
	}()
	go func() {
		log.Printf("starting pod=%s on :8080", s.pod)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}
