package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
)

// Failed sign-ins on one instance count on the others.
func TestFailedSignInsAreShared(t *testing.T) {
	hub := cluster.NewHub()
	svc := func(id string) *Service {
		s := &Service{limits: newLimiter(3, time.Hour), accountLimits: newLimiter(5, time.Hour)}
		b := hub.Backend()
		c := cluster.New(b, cluster.Member{ID: id}, 300*time.Millisecond)
		s.Connect(c)
		if err := c.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Stop(context.Background()); _ = b.Close() })
		return s
	}
	a, b := svc("a"), svc("b")
	deadline := time.Now().Add(5 * time.Second)
	for (len(a.peers.Members()) < 2 || len(b.peers.Members()) < 2) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	for range 3 {
		a.failed(failedAttempt{Client: []string{"ip:1.2.3.4"}, Account: []string{"user:roger"}})
	}
	for time.Now().Before(deadline) {
		if blocked, _ := b.limits.blocked("ip:1.2.3.4"); blocked {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if blocked, _ := b.limits.blocked("ip:1.2.3.4"); !blocked {
		t.Fatal("b doesn't block the client that failed three times on a")
	}
	if blocked, _ := b.accountLimits.blocked("user:roger"); blocked {
		t.Fatal("the account is blocked after 3 of 5")
	}
	if blocked, _ := a.limits.blocked("ip:5.6.7.8"); blocked {
		t.Fatal("another client is blocked")
	}
}

// Load balancers check health under their own name for the instance; the
// rest of the API still answers only known names.
func TestProbesSkipTheHostCheck(t *testing.T) {
	s := &Service{hostOK: func(string) bool { return false }}
	h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	for path, want := range map[string]int{
		"/api/healthz": http.StatusOK,
		"/api/readyz":  http.StatusOK,
		"/api/nodes":   http.StatusMisdirectedRequest,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://virtdock-1:8080"+path, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}
