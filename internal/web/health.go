// Health-/Ready-Endpoints: einfache JSON-Antworten zur Überwachung.
package web

import (
	"encoding/json"
	"net/http"
	"os"
)

// handleHealthz meldet „alive“, unabhängig von externen Abhängigkeiten.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": "alive",
	})
}

// handleReadyz prüft minimale Readiness (Templates geladen, Root erreichbar).
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	errs := make([]string, 0, 2)

	if s.tpl == nil {
		errs = append(errs, "templates not loaded")
	}
	if _, err := os.Stat(s.cfg.Server.Root); err != nil {
		errs = append(errs, "root not accessible: "+err.Error())
	}

	if len(errs) > 0 {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok":     false,
			"status": "degraded",
			"errors": errs,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": "ready",
	})
}

// writeJSON schreibt JSON mit Statuscode und Content-Type.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
