package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/notifications"
)

func notesServer() (*Server, *http.ServeMux, notifications.Notification) {
	st := notifications.New(nil, nil, time.Now)
	n := st.Raise(notifications.Input{Kind: "vm-crashed", Severity: notifications.Error, Node: "virt2", Subject: notifications.Subject{Type: "vm", Name: "web"}, Title: "VM web crashed"})
	s := &Server{notes: st}
	mux := http.NewServeMux()
	s.notificationRoutes(mux)
	return s, mux, n
}

func call(mux *http.ServeMux, method, path, body string, u *auth.User) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r = r.WithContext(auth.WithUser(r.Context(), u))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestNotificationsDismiss(t *testing.T) {
	roger := &auth.User{Login: "roger", Name: "Roger", Role: auth.RoleOperator}
	alerts := &auth.User{Login: "alerts", Name: "Alerts", Provider: "plugin", Role: auth.RoleAdmin}
	for _, c := range []struct {
		name, body string
		user       *auth.User
		want       string
	}{
		{"operator", "", roger, "Roger"},
		{"operator can't claim another name", `{"by":"x"}`, roger, "Roger"},
		{"plugin on someone's behalf", `{"by":"Roger"}`, alerts, "Roger"},
		{"plugin without a name", `{}`, alerts, "Alerts"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, mux, n := notesServer()
			w := call(mux, "POST", "/api/notifications/"+n.ID+"/dismiss", c.body, c.user)
			var got notifications.Notification
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.DismissedBy != c.want || got.State != notifications.Dismissed {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
	_, mux, _ := notesServer()
	if w := call(mux, "POST", "/api/notifications/nope/dismiss", "", roger); w.Code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", w.Code)
	}
}

func TestNotificationsList(t *testing.T) {
	_, mux, n := notesServer()
	w := call(mux, "GET", "/api/notifications", "", &auth.User{Role: auth.RoleViewer})
	var got []notifications.Notification
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != 1 || got[0].ID != n.ID {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	empty := &Server{}
	m2 := http.NewServeMux()
	empty.notificationRoutes(m2)
	if w := call(m2, "GET", "/api/notifications", "", nil); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("no store: %s", w.Body)
	}
	w = call(mux, "POST", "/api/notifications/dismiss-all", "", &auth.User{Name: "Roger", Role: auth.RoleOperator})
	if !strings.Contains(w.Body.String(), `"dismissed":1`) {
		t.Fatalf("dismiss all: %s", w.Body)
	}
}
