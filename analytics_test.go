package main

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

func TestWindow(t *testing.T) {
	var w Window
	var r Snapshot
	for i := 1; i <= 55; i++ {
		r = w.Update(Sample{Timestamp: time.Now(), CPU: 50, RPS: float64(i)})
	}
	if r.Window != 50 || math.Abs(r.Mean-30.5) > 1e-9 ||
		math.Abs(r.Forecast-29.5) > 1e-9 || !r.Warm {
		t.Fatalf("unexpected sliding window: %+v", r)
	}
}

func TestSyntheticAccuracy(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	var w Window
	var tp, tn, fp, fn, predictions, correct int
	for i := 0; i < 2500; i++ {
		actual := 500 + rng.NormFloat64()*12
		isAnomaly := i > 50 && i%67 == 0
		if isAnomaly {
			actual += 180
		}
		r := w.Update(Sample{Timestamp: time.Now(), CPU: 40, RPS: actual})
		if !r.Warm {
			continue
		}
		predictions++
		if math.Abs(r.Forecast-actual)/actual <= 0.1 {
			correct++
		}
		switch {
		case isAnomaly && r.Anomaly:
			tp++
		case isAnomaly && !r.Anomaly:
			fn++
		case !isAnomaly && r.Anomaly:
			fp++
		default:
			tn++
		}
	}
	accuracy := float64(tp+tn)/float64(tp+tn+fp+fn)
	predAccuracy := float64(correct)/float64(predictions)
	falsePositive := float64(fp)/float64(fp+tn)
	recall := float64(tp)/float64(tp+fn)
	t.Logf("TP=%d TN=%d FP=%d FN=%d", tp, tn, fp, fn)
	t.Logf("forecast within 10%%=%.2f%%; classifier accuracy=%.2f%%; FPR=%.2f%%; recall=%.2f%%",
		predAccuracy*100, accuracy*100, falsePositive*100, recall*100)
	if predAccuracy <= .70 || accuracy <= .70 || falsePositive >= .10 || recall < .70 {
		t.Fatal("quality target not met")
	}
}

func TestConstantBaseline(t *testing.T) {
	var w Window
	for i := 0; i < WindowSize; i++ {
		w.Update(Sample{CPU: 45, RPS: 500})
	}
	r := w.Update(Sample{CPU: 45, RPS: 800})
	if !r.Warm || !r.Anomaly || r.ZScore != nil {
		t.Fatalf("unexpected constant baseline result: %+v", r)
	}
}
