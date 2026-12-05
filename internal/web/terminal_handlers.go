package web

import (
	"fmt"
	"net/http"
)

// TerminalService handles authenticated per-site WebSocket PTY sessions (TERM-01).
type TerminalService interface {
	ServeSiteWS(w http.ResponseWriter, r *http.Request, slug string, allowedOrigins []string)
}

func (s *Server) handleSiteTerminalWS(w http.ResponseWriter, r *http.Request) {
	if s.Terminal == nil {
		http.Error(w, "terminal service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	allowed := []string{
		fmt.Sprintf("http://127.0.0.1:%d", s.Port),
		fmt.Sprintf("http://localhost:%d", s.Port),
	}
	s.Terminal.ServeSiteWS(w, r, slug, allowed)
}
