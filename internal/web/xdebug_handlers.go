package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/runtime"
)

// XdebugService exposes per-site Xdebug status and toggle (XDB-01 / ADR-011).
type XdebugService interface {
	GetSiteXdebugInfo(ctx context.Context, slug string) (runtime.XdebugInfo, error)
	ToggleSiteXdebug(ctx context.Context, slug string, enable bool, clientHost string, clientPort int, actor string) (jobs.JobID, error)
}

func (s *Server) handleSiteXdebugToggle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Xdebug == nil {
		http.Error(w, "xdebug service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	slug := r.PathValue("slug")
	enable := r.FormValue("enable") == "1" || r.FormValue("enable") == "true" || r.FormValue("enable") == "on"
	clientHost := strings.TrimSpace(r.FormValue("client_host"))
	clientPort := 9003
	if p, err := strconv.Atoi(strings.TrimSpace(r.FormValue("client_port"))); err == nil && p > 0 && p <= 65535 {
		clientPort = p
	}
	jobID, err := s.Xdebug.ToggleSiteXdebug(ctx, slug, enable, clientHost, clientPort, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}
