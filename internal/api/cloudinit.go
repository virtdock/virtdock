package api

import (
	"net/http"

	"github.com/virtdock/virtdock/internal/cloudinit"
)

// cloudInitRoutes serve the create wizard's cloud-init step: checking
// what's typed as it's typed, and showing what the simple settings make.
// Both only compute; operators use them (they create VMs).
func (s *Server) cloudInitRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/cloud-init/validate", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			UserData      string `json:"userData"`
			NetworkConfig string `json:"networkConfig"`
		}
		if !decode(w, r, &body) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"userData":      cloudinit.ValidateUserData(body.UserData),
			"networkConfig": cloudinit.ValidateNetworkConfig(body.NetworkConfig),
			"schemaVersion": cloudinit.SchemaVersion,
		})
	})
	mux.HandleFunc("POST /api/cloud-init/render", func(w http.ResponseWriter, r *http.Request) {
		var simple cloudinit.Simple
		if !decode(w, r, &simple) {
			return
		}
		ud, nc, err := simple.Render()
		if err != nil {
			writeError(w, err)
			return
		}
		fields := simple.Check()
		if fields == nil {
			fields = []cloudinit.FieldError{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"userData": ud, "networkConfig": nc, "fields": fields})
	})
}
