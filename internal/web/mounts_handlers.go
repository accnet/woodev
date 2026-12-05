package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/mounts"
)

// MountsService exposes external host repository mount operations to the Mounts tab UI (MNT-03).
type MountsService interface {
	ListMounts(ctx context.Context) ([]mounts.Mount, error)
	ListSiteMounts(ctx context.Context, slug string) ([]mounts.SiteAttachment, error)
	MountImpact(ctx context.Context) mounts.Impact
	AttachSiteMount(ctx context.Context, req mounts.AttachRequest, actor string) (jobs.JobID, error)
	DetachSiteMount(ctx context.Context, slug, mountID, actor string) (jobs.JobID, error)
}

func (s *Server) handleSiteMountAttach(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Mounts == nil {
		http.Error(w, "mounts service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	slug := r.PathValue("slug")
	jobID, err := s.Mounts.AttachSiteMount(ctx, mounts.AttachRequest{
		SiteSlug:   slug,
		HostPath:   strings.TrimSpace(r.FormValue("host_path")),
		Kind:       mounts.Kind(strings.TrimSpace(r.FormValue("kind"))),
		TargetName: strings.TrimSpace(r.FormValue("target_name")),
		Mode:       mounts.Mode(strings.TrimSpace(r.FormValue("mode"))),
		ConfirmACL: r.FormValue("confirm_acl") == "1" || r.FormValue("confirm_acl") == "on" || r.FormValue("confirm_acl") == "true",
	}, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" data-mount-error="true" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleSiteMountDetach(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Mounts == nil {
		http.Error(w, "mounts service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	mountID := r.PathValue("mountID")
	jobID, err := s.Mounts.DetachSiteMount(ctx, slug, mountID, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}
