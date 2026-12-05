package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web/components"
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
		fmt.Sprintf("http://[::1]:%d", s.Port),
	}
	s.Terminal.ServeSiteWS(w, r, slug, allowed)
}

// handleTerminalDrawer renders the multi-tab xterm.js workspace inside the Bottom Drawer (TERM-02).
func (s *Server) handleTerminalDrawer(w http.ResponseWriter, r *http.Request) {
	reqSlug := strings.TrimSpace(r.URL.Query().Get("slug"))
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	if mode != "wp" {
		mode = "shell"
	}

	var opts []components.TerminalSiteOption
	if s.Sites != nil {
		if sites, err := s.Sites.List(r.Context(), site.ListFilter{}); err == nil {
			for _, st := range sites {
				if st.Lifecycle != site.LifecycleReady {
					continue
				}
				opts = append(opts, components.TerminalSiteOption{
					Slug:      st.Slug,
					Name:      st.Name,
					Domain:    st.Domain,
					RuntimeID: st.RuntimeID,
					Kind:      string(st.Kind),
				})
			}
		}
	}

	defaultSlug := reqSlug
	autoOpen := reqSlug != ""
	if defaultSlug == "" && len(opts) > 0 {
		defaultSlug = opts[0].Slug
	}
	if autoOpen {
		// Only auto-open if the requested slug is actually among ready sites.
		found := false
		for _, opt := range opts {
			if opt.Slug == defaultSlug {
				found = true
				break
			}
		}
		if !found {
			autoOpen = false
			if len(opts) > 0 {
				defaultSlug = opts[0].Slug
			}
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = components.TerminalDrawer(components.TerminalDrawerProps{
		Sites:       opts,
		DefaultSlug: defaultSlug,
		InitialMode: mode,
		AutoOpen:    autoOpen,
	}).Render(r.Context(), w)
}
