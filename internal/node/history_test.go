package node

import (
	"context"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/config"
	"github.com/virtdock/virtdock/internal/history"
	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/storetest"
)

// Just after a restart memory is empty; the first load fills the last
// hour from minute averages, and only before the first live sample.
func TestRecentHistoryBackfills(t *testing.T) {
	ctx := context.Background()
	db := storetest.New(t)
	now := time.Now().Truncate(time.Minute)
	var in []store.Sample
	for i := 1; i <= 90; i++ { // the last hour and a half
		in = append(in, store.Sample{Series: "node/a", Res: store.Minute, T: now.Add(-time.Duration(i) * time.Minute).UnixMilli(), N: 12, Values: map[string]float64{"cpu": 40}})
	}
	if err := db.WriteSamples(ctx, in); err != nil {
		t.Fatal(err)
	}
	n := &Node{cfg: config.NodeConfig{ID: "a"}, histN: 720, poll: 5 * time.Second, rec: history.New(db, 24*time.Hour, 30*24*time.Hour)}
	got := n.RecentHistory(ctx)
	if len(got) < 59 || len(got) > 61 || got[0].CPU != 40 {
		t.Fatalf("after a restart: %d points, first %+v", len(got), got[0])
	}
	live := MetricPoint{T: now.Add(-10 * time.Minute).UnixMilli(), CPU: 5}
	n.history = []MetricPoint{live}
	got = n.RecentHistory(ctx)
	if last := got[len(got)-1]; last != live {
		t.Fatalf("the live sample must come last: %+v", last)
	}
	for _, p := range got[:len(got)-1] {
		if p.T+60000 > live.T {
			t.Fatalf("an average overlaps the live samples: %+v", p)
		}
	}
	n.rec = nil
	if got := n.RecentHistory(ctx); len(got) != 1 {
		t.Fatalf("history off: %d points", len(got))
	}
}
