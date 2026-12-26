package main

import (
	"math"
	"time"
)

const WindowSize = 50
const ZThreshold = 2.0

type Sample struct {
	Timestamp time.Time `json:"timestamp"`
	CPU       float64   `json:"cpu"`
	RPS       float64   `json:"rps"`
}

type Snapshot struct {
	Pod         string    `json:"pod"`
	Updated     time.Time `json:"updated_at"`
	Count       uint64    `json:"events"`
	Anomalies   uint64    `json:"anomalies"`
	Window      int       `json:"window"`
	Warm        bool      `json:"baseline_ready"`
	Forecast    float64   `json:"forecast_rps"`
	Mean        float64   `json:"rolling_rps"`
	MeanCPU     float64   `json:"rolling_cpu"`
	Sigma       float64   `json:"sigma"`
	ZScore      *float64  `json:"z_score"`
	Anomaly     bool      `json:"anomaly"`
}

type Window struct {
	data                 [WindowSize]Sample
	next, size           int
	sum, squares, cpuSum float64
	count, anomalies     uint64
}

func (w *Window) Update(s Sample) Snapshot {
	r := Snapshot{Updated: time.Now().UTC(), Warm: w.size == WindowSize}
	if w.size > 0 {
		n := float64(w.size)
		r.Forecast = w.sum / n
		r.Sigma = math.Sqrt(math.Max(0, w.squares/n-r.Forecast*r.Forecast))
		if r.Warm {
			if r.Sigma > 1e-9 {
				z := (s.RPS - r.Forecast) / r.Sigma
				r.ZScore = &z
				r.Anomaly = math.Abs(z) > ZThreshold
			} else {
				r.Anomaly = math.Abs(s.RPS-r.Forecast) > 1e-9
			}
		}
	}
	if w.size == WindowSize {
		old := w.data[w.next]
		w.sum -= old.RPS
		w.squares -= old.RPS * old.RPS
		w.cpuSum -= old.CPU
	} else {
		w.size++
	}
	w.data[w.next] = s
	w.next = (w.next + 1) % WindowSize
	w.sum += s.RPS
	w.squares += s.RPS * s.RPS
	w.cpuSum += s.CPU
	w.count++
	if r.Anomaly {
		w.anomalies++
	}
	r.Count, r.Anomalies, r.Window = w.count, w.anomalies, w.size
	r.Mean = w.sum / float64(w.size)
	r.MeanCPU = w.cpuSum / float64(w.size)
	return r
}
