package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/virtdock/virtdock/internal/auth"
	"github.com/virtdock/virtdock/internal/node"
	"github.com/virtdock/virtdock/internal/notifications"
)

// WithNotifications serves the notification list (the bell).
func WithNotifications(n *notifications.Store) Option {
	return func(s *Server) { s.notes = n }
}

func (s *Server) notificationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notifications", s.handleNotifications)
	mux.HandleFunc("POST /api/notifications/{id}/dismiss", s.handleDismissNotification)
	mux.HandleFunc("POST /api/notifications/dismiss-all", s.handleDismissAllNotifications)
}

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	list := []notifications.Notification{}
	if s.notes != nil {
		list = s.notes.List()
	}
	writeJSON(w, http.StatusOK, list)
}

// dismissedBy is who dismisses: the signed-in user, or, for a plugin
// dismissing on someone's behalf (the alerts plugin), the name it gives.
func dismissedBy(r *http.Request, asked string) string {
	u := auth.UserFrom(r.Context())
	switch {
	case u == nil:
		return ""
	case u.Provider == "plugin" && asked != "":
		return asked
	case u.Name != "":
		return u.Name
	}
	return u.Login
}

func (s *Server) handleDismissNotification(w http.ResponseWriter, r *http.Request) {
	if s.notes == nil {
		writeError(w, fmt.Errorf("%w: %w", node.ErrNotFound, notifications.ErrNotFound))
		return
	}
	var body struct {
		By string `json:"by"`
	}
	if r.ContentLength > 0 && !decode(w, r, &body) {
		return
	}
	n, err := s.notes.Dismiss(r.PathValue("id"), dismissedBy(r, body.By))
	if errors.Is(err, notifications.ErrNotFound) {
		writeError(w, fmt.Errorf("%w: %w", node.ErrNotFound, err))
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, n)
}

func (s *Server) handleDismissAllNotifications(w http.ResponseWriter, r *http.Request) {
	n := 0
	if s.notes != nil {
		n = s.notes.DismissAll(dismissedBy(r, ""))
	}
	writeJSON(w, http.StatusOK, map[string]int{"dismissed": n})
}
