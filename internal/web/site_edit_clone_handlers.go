package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
)

// SiteManageService exposes CloneSite and EditSite operations to Site Settings UI (SITE-20/SITE-21).
type SiteManageService interface {
	CloneSite(ctx context.Context, req site.CloneRequest, actor string) (jobs.JobID, string, error)
	EditSite(ctx context.Context, slug string, req site.EditRequest, actor string) (jobs.JobID, error)
}

func (s *Server) handleSiteCloneSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.SiteManage == nil {
		http.Error(w, "clone service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	slug := r.PathValue("slug")
	jobID, _, err := s.SiteManage.CloneSite(ctx, site.CloneRequest{
		SourceSlug:   slug,
		NewName:      strings.TrimSpace(r.FormValue("new_name")),
		NewSlug:      strings.TrimSpace(r.FormValue("new_slug")),
		DomainSuffix: strings.TrimSpace(r.FormValue("domain_suffix")),
	}, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleSiteEditSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.SiteManage == nil {
		http.Error(w, "edit service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	slug := r.PathValue("slug")
	jobID, err := s.SiteManage.EditSite(ctx, slug, site.EditRequest{
		Name:      strings.TrimSpace(r.FormValue("name")),
		Domain:    strings.TrimSpace(r.FormValue("domain")),
		WPEnvType: strings.TrimSpace(r.FormValue("wp_env_type")),
	}, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}
