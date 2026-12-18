package history

import (
	"context"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

func TestRecorderAverages(t *testing.T) {
	db := storetest.New(t)
	r := New(db, 24*time.Hour, 30*24*time.Hour)
	base := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	clock := base
	r.now = func() time.Time { return clock }
	ctx, cancel := context.WithCancel(context.Background())
	go r.Run(ctx)

	// Minute 0: cpu 10 and 20; minute 1: cpu 60. The second minute closes
	// the first; the second is closed at shutdown.
	r.Add("node/a", base.Add(5*time.Second), map[string]float64{"cpu": 10})
	r.Add("node/a", base.Add(10*time.Second), map[string]float64{"cpu": 20})
	r.Add("node/a", base.Add(70*time.Second), map[string]float64{"cpu": 60})
	cancel()
	r.Wait()

	got, err := db.ReadSamples(context.Background(), "node/a", store.Minute, base, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Values["cpu"] != 15 || got[0].N != 2 || got[1].Values["cpu"] != 60 {
		t.Fatalf("minutes: %+v", got)
	}
	hours, _ := db.ReadSamples(context.Background(), "node/a", store.Hour, base, base.Add(time.Hour))
	// Weighted by measurements: (10+20+60)/3.
	if len(hours) != 1 || hours[0].Values["cpu"] != 30 || hours[0].N != 3 {
		t.Fatalf("hour: %+v", hours)
	}
}

func TestRecorderClosesStaleMinutes(t *testing.T) {
	db := storetest.New(t)
	r := New(db, 24*time.Hour, 30*24*time.Hour)
	base := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return base.Add(3 * time.Minute) }
	r.Add("vm/x", base, map[string]float64{"cpu": 1})
	r.closeStale()
	select {
	case batch := <-r.q:
		if len(batch) != 1 || batch[0].Series != "vm/x" {
			t.Fatalf("batch %+v", batch)
		}
	default:
		t.Fatal("a minute nothing came in for was not closed")
	}
}

func TestQueryPicksResolution(t *testing.T) {
	ctx := context.Background()
	db := storetest.New(t)
	now := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	r := New(db, 2*24*time.Hour, 365*24*time.Hour)
	r.now = func() time.Time { return now }
	var in []store.Sample
	for i := range 3 * 24 * 60 { // three days of minutes
		t0 := now.Add(-time.Duration(i+1) * time.Minute)
		in = append(in, store.Sample{Series: "s", Res: store.Minute, T: t0.UnixMilli(), N: 12, Values: map[string]float64{"cpu": 1}})
	}
	for i := range 30 * 24 {
		t0 := now.Add(-time.Duration(i+1) * time.Hour)
		in = append(in, store.Sample{Series: "s", Res: store.Hour, T: t0.UnixMilli(), N: 720, Values: map[string]float64{"cpu": 2}})
	}
	if err := db.WriteSamples(ctx, in); err != nil {
		t.Fatal(err)
	}
	// Six hours: minutes, 360 of them.
	got, err := r.Query(ctx, "s", now.Add(-6*time.Hour), now, 500)
	if err != nil || len(got) != 360 || got[0].Values["cpu"] != 1 {
		t.Fatalf("6h: %d samples, %v", len(got), err)
	}
	// Six hours in 100 points: merged into 4-minute buckets.
	got, _ = r.Query(ctx, "s", now.Add(-6*time.Hour), now, 100)
	if len(got) != 90 || got[0].N != 48 || got[0].Res != 4*time.Minute {
		t.Fatalf("6h/100: %d samples, first %+v", len(got), got[0])
	}
	// Three days reach past the minutes' retention: hours.
	got, _ = r.Query(ctx, "s", now.Add(-72*time.Hour), now, 500)
	if len(got) != 72 || got[0].Values["cpu"] != 2 {
		t.Fatalf("3d: %d samples", len(got))
	}
	// Thirty days in 200 points: hours merged into 4-hour buckets.
	got, _ = r.Query(ctx, "s", now.Add(-30*24*time.Hour), now, 200)
	if len(got) != 180 {
		t.Fatalf("30d/200: %d samples", len(got))
	}
}

func TestNilRecorder(t *testing.T) {
	var r *Recorder
	r.Add("x", time.Now(), nil) // no panic
	r.Wait()
	if r.Enabled() {
		t.Fatal("nil recorder enabled")
	}
}
