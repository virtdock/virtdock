package auth

import (
	"encoding/json"
	"log/slog"

	"github.com/virtdock/virtdock/internal/cluster"
)

// topicFailed carries failed sign-ins to the other instances, so the
// limits hold for the whole cluster: a guesser spread over the instances
// behind a load balancer is blocked after as many attempts as on one.
// Best effort, like all cluster messages; each instance still counts its
// own attempts.
const topicFailed = "auth.failed"

type failedAttempt struct {
	Client  []string `json:"client,omitempty"`  // keys for the per-client limiter
	Account []string `json:"account,omitempty"` // keys for the per-account limiter
}

// Connect shares failed sign-ins with the other instances in c.
func (s *Service) Connect(c *cluster.Cluster) {
	s.peers = c
	c.Handle(topicFailed, func(m cluster.Message) {
		var f failedAttempt
		if err := json.Unmarshal(m.Data, &f); err != nil {
			slog.Warn("auth: a bad message from another instance", "from", m.From, "err", err)
			return
		}
		s.limits.fail(f.Client...)
		s.accountLimits.fail(f.Account...)
	})
}

// failed records a failed attempt here and on the other instances.
func (s *Service) failed(f failedAttempt) {
	s.limits.fail(f.Client...)
	s.accountLimits.fail(f.Account...)
	if s.peers != nil {
		s.peers.Send(topicFailed, f)
	}
}
