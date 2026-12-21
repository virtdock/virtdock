package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/virtdock/virtdock/internal/cluster"
)

// Working with other virtdock instances (see internal/cluster).
//
// Any instance serves any request, with two exceptions that the leader
// handles: runtime plugins (their backends run there) and their
// management. leaderOnly forwards those as they came, cookies included;
// the leader checks the session itself, as it would for the browser.

// forwardedHeader marks a request one instance forwarded to another; it
// names the sender. A forwarded request is never forwarded again.
const forwardedHeader = "X-Virtdock-Forwarded-By"

// WithCluster makes the server one of the instances in c. tlsSkipVerify
// accepts any certificate when forwarding to another instance over HTTPS
// (instances with self-signed certificates).
func WithCluster(c *cluster.Cluster, tlsSkipVerify bool) Option {
	return func(s *Server) {
		s.cl = c
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout = time.Minute
		if tlsSkipVerify {
			tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // #nosec G402 -- explicit opt-in (cluster.tlsSkipVerify)
		}
		s.forward = tr
	}
}

// WithReady sets the readiness check of GET /api/readyz: nil while this
// instance takes requests, otherwise why not (shutting down, no
// database).
func WithReady(f func() error) Option { return func(s *Server) { s.ready = f } }

// leaderOnly runs h on the leader and forwards the request there from the
// other instances.
func (s *Server) leaderOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cl == nil || s.cl.IsLeader() {
			h(w, r)
			return
		}
		s.toLeader(w, r)
	}
}

func (s *Server) toLeader(w http.ResponseWriter, r *http.Request) {
	unavailable := func(msg string) {
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": msg})
	}
	if r.Header.Get(forwardedHeader) != "" {
		unavailable("the virtdock leader changed while this request was on its way; try again")
		return
	}
	leader, ok := s.cl.Leader()
	if !ok || leader.URL == "" {
		unavailable("no virtdock instance leads right now (one just stopped); try again in a few seconds")
		return
	}
	target, err := url.Parse(leader.URL)
	if err != nil {
		unavailable("the leader's address is invalid: " + err.Error())
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host // the leader checks the host name like we did
			pr.Out.Header.Set(forwardedHeader, s.cl.ID())
		},
		Transport:     s.forward,
		FlushInterval: -1, // server-sent events from plugins
		ModifyResponse: func(resp *http.Response) error {
			// The leader sets its own security headers; don't send ours
			// twice.
			for k := range resp.Header {
				w.Header().Del(k)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			unavailable("the virtdock leader didn't answer: " + err.Error())
		},
	}
	rp.ServeHTTP(w, r)
}

func (s *Server) clusterRoutes(mux *http.ServeMux) {
	// Readiness: Kubernetes sends traffic only while this answers 200.
	mux.HandleFunc("GET /api/readyz", func(w http.ResponseWriter, r *http.Request) {
		if s.ready != nil {
			if err := s.ready(); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not ready", "error": err.Error()})
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	// Who's in the cluster, who leads, and which instance polls each node.
	mux.HandleFunc("GET /api/cluster", func(w http.ResponseWriter, r *http.Request) {
		if s.cl == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not part of a cluster"})
			return
		}
		type nodeOwner struct {
			ID    string `json:"id"`
			Owner string `json:"owner"`
		}
		out := struct {
			Backend string           `json:"backend"`
			Self    cluster.Member   `json:"self"`
			Leader  *cluster.Member  `json:"leader,omitempty"`
			Members []cluster.Member `json:"members"`
			Nodes   []nodeOwner      `json:"nodes"`
		}{Backend: s.cl.Backend(), Self: s.cl.Self(), Members: s.cl.Members(), Nodes: []nodeOwner{}}
		if l, ok := s.cl.Leader(); ok {
			out.Leader = &l
		}
		for _, n := range s.nodes.List() {
			out.Nodes = append(out.Nodes, nodeOwner{ID: n.ID, Owner: s.cl.Owner(n.ID)})
		}
		writeJSON(w, http.StatusOK, out)
	})
}
