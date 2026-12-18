// Package storetest has a database for tests (sqlite in a temp dir) and
// the conformance tests every store driver must pass.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/store"
	"github.com/virtdock/virtdock/internal/store/sqlstore"
)

// New returns an empty sqlite database in t's temp dir, closed when the
// test ends.
func New(t testing.TB) store.Store {
	t.Helper()
	return Open(t, filepath.Join(t.TempDir(), "virtdock.db"))
}

// Open opens (or reopens) the sqlite database at path, closed when the
// test ends.
func Open(t testing.TB, path string) store.Store {
	t.Helper()
	st, err := sqlstore.OpenSQLite(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// Conformance runs the driver conformance tests. open must return an
// empty database each time.
func Conformance(t *testing.T, open func(t *testing.T) store.Store) {
	ctx := context.Background()

	t.Run("docs", func(t *testing.T) {
		st := open(t)
		if _, err := st.Get(ctx, "c", "x"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Get missing = %v, want ErrNotFound", err)
		}
		for _, id := range []string{"b", "a", "c"} {
			if err := st.Put(ctx, "c", id, []byte(`{"id":"`+id+`"}`)); err != nil {
				t.Fatal(err)
			}
		}
		// Replacing keeps the place.
		if err := st.Put(ctx, "c", "b", []byte(`{"id":"b","v":2}`)); err != nil {
			t.Fatal(err)
		}
		if err := st.Put(ctx, "other", "z", []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		docs, err := st.List(ctx, "c")
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, d := range docs {
			ids = append(ids, d.ID)
		}
		if fmt.Sprint(ids) != "[b a c]" {
			t.Fatalf("List order = %v, want [b a c]", ids)
		}
		type v struct {
			ID string `json:"id"`
			V  int    `json:"v"`
		}
		got, err := store.GetJSON[v](ctx, st, "c", "b")
		if err != nil || got.V != 2 {
			t.Fatalf("GetJSON = %+v, %v", got, err)
		}
		if err := st.Delete(ctx, "c", "a"); err != nil {
			t.Fatal(err)
		}
		if err := st.Delete(ctx, "c", "nope"); err != nil {
			t.Fatalf("Delete missing = %v", err)
		}
		if docs, _ := st.List(ctx, "c"); len(docs) != 2 {
			t.Fatalf("after delete: %d docs", len(docs))
		}
		colls, err := st.Collections(ctx)
		if err != nil || fmt.Sprint(colls) != "[c other]" {
			t.Fatalf("Collections = %v, %v", colls, err)
		}
		if err := st.Put(ctx, "c", "bad", []byte(`{not json`)); err == nil {
			t.Fatal("Put accepted invalid JSON")
		}
	})

	t.Run("tx", func(t *testing.T) {
		st := open(t)
		boom := errors.New("boom")
		err := st.Tx(ctx, "c", func(tx store.Docs) error {
			if err := tx.Put(ctx, "c", "x", []byte(`{}`)); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatalf("Tx = %v", err)
		}
		if _, err := st.Get(ctx, "c", "x"); !errors.Is(err, store.ErrNotFound) {
			t.Fatal("a failed transaction was committed")
		}
		// Read-modify-write under Tx doesn't lose updates.
		if err := store.PutJSON(ctx, st, "c", "n", 0); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 20)
		for range 20 {
			wg.Go(func() {
				errs <- st.Tx(ctx, "c", func(tx store.Docs) error {
					n, err := store.GetJSON[int](ctx, tx, "c", "n")
					if err != nil {
						return err
					}
					return store.PutJSON(ctx, tx, "c", "n", n+1)
				})
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		if n, _ := store.GetJSON[int](ctx, st, "c", "n"); n != 20 {
			t.Fatalf("counter = %d, want 20", n)
		}
	})

	t.Run("samples", func(t *testing.T) {
		st := open(t)
		base := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
		var in []store.Sample
		for i := range 5 {
			in = append(in, store.Sample{Series: "node/a", Res: store.Minute, T: base.Add(time.Duration(i) * time.Minute).UnixMilli(), N: 12, Values: map[string]float64{"cpu": float64(i)}})
		}
		in = append(in, store.Sample{Series: "node/a", Res: store.Hour, T: base.UnixMilli(), N: 60, Values: map[string]float64{"cpu": 9}})
		in = append(in, store.Sample{Series: "node/b", Res: store.Minute, T: base.UnixMilli(), N: 1, Values: map[string]float64{"cpu": 7}})
		if err := st.WriteSamples(ctx, in); err != nil {
			t.Fatal(err)
		}
		// Upsert.
		if err := st.WriteSamples(ctx, []store.Sample{{Series: "node/a", Res: store.Minute, T: base.UnixMilli(), N: 3, Values: map[string]float64{"cpu": 42.5}}}); err != nil {
			t.Fatal(err)
		}
		got, err := st.ReadSamples(ctx, "node/a", store.Minute, base, base.Add(3*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 || got[0].Values["cpu"] != 42.5 || got[0].N != 3 || got[2].Values["cpu"] != 2 {
			t.Fatalf("ReadSamples = %+v", got)
		}
		if got[0].Series != "node/a" || got[0].Res != store.Minute {
			t.Fatalf("sample identity = %q %v", got[0].Series, got[0].Res)
		}
		n, err := st.PruneSamples(ctx, store.Minute, base.Add(2*time.Minute))
		if err != nil || n != 3 { // node/a 0, 1 and node/b 0
			t.Fatalf("PruneSamples = %d, %v", n, err)
		}
		count := 0
		if err := st.ScanSamples(ctx, func(store.Sample) error { count++; return nil }); err != nil {
			t.Fatal(err)
		}
		if count != 4 { // node/a minutes 2..4 + hour
			t.Fatalf("ScanSamples saw %d", count)
		}
	})

	t.Run("copy", func(t *testing.T) {
		src, dst := open(t), open(t)
		_ = src.Put(ctx, "users", "u1", []byte(`{"id":"u1"}`))
		_ = src.Put(ctx, "nodes", "n2", []byte(`{"id":"n2"}`))
		_ = src.Put(ctx, "nodes", "n1", []byte(`{"id":"n1"}`))
		_ = src.WriteSamples(ctx, []store.Sample{{Series: "s", Res: store.Minute, T: 1000, N: 1, Values: map[string]float64{"x": 1}}})
		rep, err := store.Copy(ctx, src, dst, false)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Docs["nodes"] != 2 || rep.Samples != 1 {
			t.Fatalf("Copy = %+v", rep)
		}
		docs, _ := dst.List(ctx, "nodes")
		if len(docs) != 2 || docs[0].ID != "n2" {
			t.Fatalf("copied nodes = %+v (order must be kept)", docs)
		}
		if _, err := store.Copy(ctx, src, dst, false); err == nil {
			t.Fatal("Copy into a database with data must need overwrite")
		}
	})
}
