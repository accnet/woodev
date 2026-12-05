package web

import (
	"context"
	"fmt"
	"net/http"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	woodevtls "github.com/accnet/woodev/internal/tls"
)

// TLSService exposes Local Root CA status, rootCA.crt download, and per-site HTTPS toggle (TLS-01..03).
type TLSService interface {
	GetTLSStatus(ctx context.Context) (woodevtls.Status, error)
	RootCACertBytes(ctx context.Context) ([]byte, error)
	ToggleSiteHTTPS(ctx context.Context, slug string, enable bool, redirectHTTP bool, actor string) (jobs.JobID, error)
}

func (s *Server) handleDownloadRootCA(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil {
		http.Error(w, "TLS service unavailable", http.StatusServiceUnavailable)
		return
	}
	pemBytes, err := s.TLS.RootCACertBytes(r.Context())
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="woodev-root-ca.crt"`)
	_, _ = w.Write(pemBytes)
}

func (s *Server) handleSiteHTTPSToggle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.TLS == nil {
		http.Error(w, "TLS service unavailable", http.StatusServiceUnavailable)
		return
	}
	_ = r.ParseForm()
	slug := r.PathValue("slug")
	enable := r.FormValue("enable") == "1" || r.FormValue("enable") == "true" || r.FormValue("enable") == "on"
	redirect := r.FormValue("redirect_http") == "1" || r.FormValue("redirect_http") == "true" || r.FormValue("redirect_http") == "on"

	jobID, err := s.TLS.ToggleSiteHTTPS(ctx, slug, enable, redirect, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}
