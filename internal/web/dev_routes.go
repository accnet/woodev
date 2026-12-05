package web

import (
	"net/http"

	"github.com/accnet/woodev/internal/web/components"
)

// RegisterDevRoutes registers dev-only showcase routes like /_components (FND-10).
func (s *Server) RegisterDevRoutes() {
	s.Mux.HandleFunc("GET /_components", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = components.ShowcasePage(CSRFTokenFromContext(r.Context())).Render(r.Context(), w)
	})
}
