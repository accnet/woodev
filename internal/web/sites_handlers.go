package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web/components"
)

func (s *Server) handleSiteCreateSubmit(w http.ResponseWriter, r *http.Request) {
	if s.Sites == nil {
		http.Error(w, "site service unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form submission", http.StatusBadRequest)
		return
	}

	req := site.CreateRequest{
		Name:         strings.TrimSpace(r.FormValue("name")),
		Slug:         strings.TrimSpace(r.FormValue("slug")),
		DomainSuffix: strings.TrimSpace(r.FormValue("domain_suffix")),
		Kind:         site.Kind(strings.TrimSpace(r.FormValue("kind"))),
		RuntimeID:    strings.TrimSpace(r.FormValue("runtime_id")),
		WPVersion:    strings.TrimSpace(r.FormValue("wp_version")),
		AdminUser:    strings.TrimSpace(r.FormValue("admin_user")),
		AdminEmail:   strings.TrimSpace(r.FormValue("admin_email")),
		WPDebug:      r.FormValue("wp_debug") == "on" || r.FormValue("wp_debug") == "true" || r.FormValue("wp_debug") == "1",
	}

	jobID, _, err := s.Sites.Create(r.Context(), req, "web")
	if err != nil {
		status := core.HTTPStatus(err)
		title := "Cannot create website"
		hint := ""
		var ae *core.AppError
		if errors.As(err, &ae) && ae.Hint != "" {
			hint = ae.Hint
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_ = components.ErrorBanner(title, err.Error(), hint, nil).Render(r.Context(), w)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("HX-Trigger", `{"woodev:jobs-refresh":true}`)
	if s.Jobs != nil {
		if j, gErr := s.Jobs.Get(r.Context(), jobID); gErr == nil {
			_ = components.JobProgress(jobToProgressProps(j)).Render(r.Context(), w)
			return
		}
	}
	_ = components.JobProgress(components.JobProgressProps{
		JobID:  string(jobID),
		Title:  "site.create",
		Status: "queued",
	}).Render(r.Context(), w)
}

func (s *Server) handleSiteToggle(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Sites == nil {
			http.Error(w, "site service unavailable", http.StatusServiceUnavailable)
			return
		}
		slug := r.PathValue("slug")
		var (
			idStr string
			err   error
		)
		if action == "enable" {
			id, e := s.Sites.Enable(r.Context(), slug, "web")
			idStr, err = string(id), e
		} else {
			id, e := s.Sites.Disable(r.Context(), slug, "web")
			idStr, err = string(id), e
		}
		if err != nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(core.HTTPStatus(err))
			_ = components.ErrorBanner("Site action failed", err.Error(), "", nil).Render(r.Context(), w)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("HX-Trigger", `{"woodev:jobs-refresh":true,"woodev:sites-refresh":true}`)
		_ = components.JobProgress(components.JobProgressProps{
			JobID:  idStr,
			Title:  "site." + action + " · " + slug,
			Status: "queued",
		}).Render(r.Context(), w)
	}
}

func (s *Server) handleSiteDelete(w http.ResponseWriter, r *http.Request) {
	if s.Sites == nil {
		http.Error(w, "site service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	_ = r.ParseForm()
	confirm := strings.TrimSpace(r.FormValue("confirm_slug"))
	if confirm == "" {
		confirm = strings.TrimSpace(r.FormValue("confirm_text"))
	}
	if confirm != slug {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = components.ErrorBanner(
			"Confirmation required",
			"Type the exact site slug \""+slug+"\" to confirm permanent deletion.",
			"",
			nil,
		).Render(r.Context(), w)
		return
	}
	exportDB := r.FormValue("export_db") == "on" || r.FormValue("export_db") == "true" || r.FormValue("export_db") == "1"
	id, err := s.Sites.Delete(r.Context(), slug, exportDB, "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_ = components.ErrorBanner("Site deletion failed", err.Error(), "", nil).Render(r.Context(), w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("HX-Trigger", `{"woodev:jobs-refresh":true,"woodev:sites-refresh":true}`)
	_ = components.JobProgress(components.JobProgressProps{
		JobID:  string(id),
		Title:  "site.delete · " + slug,
		Status: "queued",
	}).Render(r.Context(), w)
}
