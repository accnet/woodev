package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

func (s *Server) siteCreateDefaults(ctx context.Context) (defaultSuffix, defaultRuntime string, httpPort int, runtimes []string, stackReady bool, stackReason string) {
	defaultSuffix = ".localhost"
	defaultRuntime = "php-8.3"
	httpPort = 8080
	runtimes = []string{"php-8.3"}

	if s.Settings != nil {
		if cfg, err := s.Settings.LoadSettings(ctx); err == nil {
			if cfg.DomainSuffix != "" {
				defaultSuffix = cfg.DomainSuffix
			}
			if cfg.DefaultRuntimeID != "" {
				defaultRuntime = cfg.DefaultRuntimeID
			}
			if cfg.HTTPPort > 0 {
				httpPort = cfg.HTTPPort
			}
		}
	}
	if s.Stack == nil {
		stackReady = true
		return
	}
	if !s.Stack.IsInitialized(ctx) {
		stackReady = false
		stackReason = "Complete first-run onboarding to initialize your workspace and shared LEMP stack."
		return
	}
	snap := s.Stack.Snapshot(ctx)
	if !snap.DockerReachable {
		stackReady = false
		stackReason = "Docker daemon is not reachable. Verify Docker Engine is running."
		return
	}
	var stopped []string
	var detectedRuntimes []string
	for _, svc := range snap.Services {
		if strings.HasPrefix(svc.Name, "php-") {
			detectedRuntimes = append(detectedRuntimes, svc.Name)
		}
		if (svc.Name == "nginx" || svc.Name == "mariadb" || svc.Name == defaultRuntime) && svc.Observed != "running" {
			stopped = append(stopped, svc.Name)
		}
	}
	if len(detectedRuntimes) > 0 {
		runtimes = detectedRuntimes
	}
	if len(stopped) > 0 {
		stackReady = false
		stackReason = fmt.Sprintf("Required shared services are stopped: %s.", strings.Join(stopped, ", "))
		return
	}
	stackReady = true
	return
}

func (s *Server) buildSiteCreatePageProps(ctx context.Context, vals site.CreateRequest, fieldErrs map[string]string, formErr string) views.SiteCreatePageProps {
	defaultSuffix, defaultRuntime, httpPort, runtimes, stackReady, stackReason := s.siteCreateDefaults(ctx)
	if vals.DomainSuffix == "" {
		vals.DomainSuffix = defaultSuffix
	}
	if vals.RuntimeID == "" {
		vals.RuntimeID = defaultRuntime
	}
	if vals.Kind == "" {
		vals.Kind = site.KindWordPress
	}
	if vals.WPVersion == "" {
		vals.WPVersion = "latest"
	}
	if vals.AdminUser == "" {
		vals.AdminUser = "admin"
	}
	if fieldErrs == nil {
		fieldErrs = map[string]string{}
	}

	preview := ""
	if vals.Slug != "" {
		if norm, dom, err := site.NormalizeCreateRequest(vals, defaultSuffix, defaultRuntime); err == nil {
			_ = norm
			preview = formatSiteURL(dom, httpPort)
		}
	}

	tone, label, shellPort, activeCount := s.stackShellMeta(ctx)
	return views.SiteCreatePageProps{
		Shell: components.ShellProps{
			Title:           "Create Website",
			ActiveNav:       "websites",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        shellPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Values:        vals,
		DefaultSuffix: defaultSuffix,
		HTTPPort:      httpPort,
		Runtimes:      runtimes,
		StackReady:    stackReady,
		StackReason:   stackReason,
		FieldErrors:   fieldErrs,
		FormError:     formErr,
		DomainPreview: preview,
	}
}

func (s *Server) handleSiteCreatePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Onboarding != nil && !s.Onboarding.IsInitialized(ctx) {
		http.Redirect(w, r, "/onboarding", http.StatusFound)
		return
	}
	props := s.buildSiteCreatePageProps(ctx, site.CreateRequest{}, nil, "")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.SiteCreateContent(props).Render(ctx, w)
		return
	}
	_ = views.SiteCreatePage(props).Render(ctx, w)
}

func (s *Server) handleSiteValidate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_ = r.ParseForm()
	defaultSuffix, defaultRuntime, httpPort, _, _, _ := s.siteCreateDefaults(ctx)

	name := strings.TrimSpace(r.FormValue("name"))
	slug := strings.TrimSpace(r.FormValue("slug"))
	suffix := strings.TrimSpace(r.FormValue("domain_suffix"))
	if suffix == "" {
		suffix = defaultSuffix
	}
	if slug == "" && name != "" {
		slug = site.Slugify(name)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if slug == "" {
		return
	}
	if err := site.ValidateSlug(slug); err != nil {
		_ = views.DomainFeedback(false, "", err.Error()).Render(ctx, w)
		return
	}
	domain := slug + suffix
	if err := site.ValidateDomain(domain); err != nil {
		_ = views.DomainFeedback(false, "", err.Error()).Render(ctx, w)
		return
	}
	if s.Sites != nil {
		if _, err := s.Sites.Get(ctx, slug); err == nil {
			_ = views.DomainFeedback(false, "", fmt.Sprintf("Slug %q is already in use.", slug)).Render(ctx, w)
			return
		}
		if list, err := s.Sites.List(ctx, site.ListFilter{}); err == nil {
			for _, existing := range list {
				if strings.EqualFold(existing.Domain, domain) {
					_ = views.DomainFeedback(false, "", fmt.Sprintf("Domain %q is already assigned to %s.", domain, existing.Slug)).Render(ctx, w)
					return
				}
			}
		}
	}
	_ = defaultRuntime
	_ = views.DomainFeedback(true, formatSiteURL(domain, httpPort), "Ready to provision").Render(ctx, w)
}

func (s *Server) handleSiteCreateSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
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
		SkipDB:       r.FormValue("skip_db") == "on" || r.FormValue("skip_db") == "true" || r.FormValue("skip_db") == "1",
	}

	jobID, slug, err := s.Sites.Create(ctx, req, "web")
	if err != nil {
		status := core.HTTPStatus(err)
		fieldErrs := map[string]string{}
		formErr := ""
		var ae *core.AppError
		if errors.As(err, &ae) {
			if ae.Field != "" {
				fieldErrs[ae.Field] = ae.Message
			} else if ae.Kind == core.KindConflict {
				fieldErrs["slug"] = ae.Message
			} else {
				formErr = ae.Message
			}
		} else {
			formErr = err.Error()
		}
		props := s.buildSiteCreatePageProps(ctx, req, fieldErrs, formErr)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_ = views.SiteCreateContent(props).Render(ctx, w)
		return
	}

	trig, _ := json.Marshal(map[string]any{
		"woodev:jobs-refresh": true,
		"woodev:toast": map[string]string{
			"tone":    "info",
			"title":   "Creating website",
			"message": fmt.Sprintf("Provisioning %s (job %s)...", slug, jobID),
		},
	})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("HX-Trigger", string(trig))

	progressProps := s.buildSiteCreateProgressProps(ctx, jobID, slug)
	_ = views.SiteCreateProgressPanel(progressProps).Render(ctx, w)
}

func (s *Server) handleSiteCreateJobPanel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	jobID := jobs.JobID(r.PathValue("id"))
	slug := strings.TrimSpace(r.URL.Query().Get("slug"))
	progressProps := s.buildSiteCreateProgressProps(ctx, jobID, slug)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.SiteCreateProgressPanel(progressProps).Render(ctx, w)
}

func (s *Server) buildSiteCreateProgressProps(ctx context.Context, jobID jobs.JobID, slug string) views.SiteCreateProgressProps {
	out := views.SiteCreateProgressProps{
		JobID: string(jobID),
		Slug:  slug,
		Job: components.JobProgressProps{
			JobID:  string(jobID),
			Title:  "site.create · " + slug,
			Status: "queued",
		},
	}
	if s.Jobs == nil {
		return out
	}
	j, err := s.Jobs.Get(ctx, jobID)
	if err != nil {
		return out
	}
	out.Job = jobToProgressProps(j)
	if slug == "" {
		slug = j.TargetID
		out.Slug = slug
	}

	switch j.Status {
	case jobs.StatusSucceeded:
		if s.Sites != nil && slug != "" {
			if st, sErr := s.Sites.Get(ctx, slug); sErr == nil {
				_, _, httpPort, _, _, _ := s.siteCreateDefaults(ctx)
				siteURL := formatSiteURL(st.Domain, httpPort)
				adminUser, _ := s.Sites.RevealSecret(ctx, slug, site.SecretWPAdminUser)
				adminPass, _ := s.Sites.RevealSecret(ctx, slug, site.SecretWPAdminPassword)
				out.Summary = &views.SiteCreatedSummary{
					Slug:      st.Slug,
					Name:      st.Name,
					SiteURL:   siteURL,
					AdminURL:  siteURL + "/wp-admin/",
					Kind:      st.Kind,
					AdminUser: adminUser,
					AdminPass: adminPass,
					RuntimeID: st.RuntimeID,
					DBName:    st.DBName,
				}
			}
		}
	case jobs.StatusFailed, jobs.StatusRolledBack, jobs.StatusFailedRollback, jobs.StatusCancelled:
		out.RolledBack = j.Status == jobs.StatusRolledBack
		out.ErrorMsg = j.ErrorMessage
		if out.ErrorMsg == "" {
			out.ErrorMsg = fmt.Sprintf("Job ended with status %s.", j.Status)
		}
		for _, step := range j.Steps {
			if step.Status == jobs.StepFailed {
				out.FailedStep = step.Name
				break
			}
		}
	}
	return out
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
	w.Header().Set("HX-Trigger", `{"woodev:jobs-refresh":true,"woodev:sites-refresh":true,"woodev:modal-close":true}`)
	_ = components.JobProgress(components.JobProgressProps{
		JobID:  string(id),
		Title:  "site.delete · " + slug,
		Status: "queued",
	}).Render(r.Context(), w)
}

func parseSiteListFilter(r *http.Request) site.ListFilter {
	q := r.URL.Query()
	f := site.ListFilter{
		Query:     strings.TrimSpace(q.Get("q")),
		Status:    strings.TrimSpace(q.Get("status")),
		RuntimeID: strings.TrimSpace(q.Get("runtime_id")),
		SortBy:    "created_at",
		SortDir:   "desc",
	}
	switch q.Get("sort") {
	case "name_asc":
		f.SortBy = "name"
		f.SortDir = "asc"
	case "domain_asc":
		f.SortBy = "domain"
		f.SortDir = "asc"
	case "status_asc":
		f.SortBy = "lifecycle"
		f.SortDir = "asc"
	}
	return f
}

func (s *Server) buildSitesListProps(ctx context.Context, r *http.Request) views.SitesListPageProps {
	filter := parseSiteListFilter(r)
	_, _, httpPort, runtimes, _, _ := s.siteCreateDefaults(ctx)
	tone, label, shellPort, activeCount := s.stackShellMeta(ctx)

	dockerReachable := true
	dockerErr := ""
	if s.Stack != nil && s.Stack.IsInitialized(ctx) {
		snap := s.Stack.Snapshot(ctx)
		dockerReachable = snap.DockerReachable
		dockerErr = snap.DockerError
	}

	var items []views.SiteListItem
	totalCount := 0
	if s.Sites != nil {
		if all, err := s.Sites.List(ctx, site.ListFilter{}); err == nil {
			totalCount = len(all)
		}
		if filtered, err := s.Sites.List(ctx, filter); err == nil {
			items = make([]views.SiteListItem, 0, len(filtered))
			for _, st := range filtered {
				siteURL := formatSiteURL(st.Domain, httpPort)
				var sv site.StatusView
				if st.Status != nil {
					sv = *st.Status
				} else {
					sv = site.ComputeStatusView(st, true, true, s.currentStackSnapshot(ctx))
				}
				items = append(items, views.SiteListItem{
					Site:     st,
					SiteURL:  siteURL,
					AdminURL: siteURL + "/wp-admin/",
					Status:   sv,
					Busy:     st.Lifecycle == site.LifecycleProvisioning || st.Lifecycle == site.LifecycleDeleting,
				})
			}
		}
	}

	return views.SitesListPageProps{
		Shell: components.ShellProps{
			Title:           "Websites",
			ActiveNav:       "websites",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        shellPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Sites:           items,
		TotalCount:      totalCount,
		Filter:          filter,
		Runtimes:        runtimes,
		DockerReachable: dockerReachable,
		DockerError:     dockerErr,
	}
}

func (s *Server) currentStackSnapshot(ctx context.Context) stack.Snapshot {
	if s.Stack == nil {
		return stack.Snapshot{DockerReachable: true, StackHealth: "healthy"}
	}
	return s.Stack.Snapshot(ctx)
}

func (s *Server) handleSitesListPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Onboarding != nil && !s.Onboarding.IsInitialized(ctx) {
		http.Redirect(w, r, "/onboarding", http.StatusFound)
		return
	}
	props := s.buildSitesListProps(ctx, r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.SitesListContent(props).Render(ctx, w)
		return
	}
	_ = views.SitesListPage(props).Render(ctx, w)
}

func (s *Server) handleSitesTable(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	props := s.buildSitesListProps(ctx, r)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.SitesTableRegion(props).Render(ctx, w)
}

func (s *Server) handleSiteDeleteDialog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Sites == nil {
		http.Error(w, "site service unavailable", http.StatusServiceUnavailable)
		return
	}
	slug := r.PathValue("slug")
	st, err := s.Sites.Get(ctx, slug)
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = components.ConfirmDestructive(components.ConfirmDestructiveProps{
		ID:      "delete-site-" + st.Slug,
		Title:   fmt.Sprintf("Delete website %q?", st.Name),
		Summary: "This permanently removes the website directory, MariaDB database, PHP-FPM pool, and Nginx virtual host.",
		WillDelete: []string{
			"sites/" + st.Slug + "/ (files, logs, configs)",
			fmt.Sprintf("MariaDB database %s & user %s", st.DBName, st.DBUser),
			"Nginx vhost & PHP-FPM pool (" + st.RuntimeID + ")",
		},
		WillKeep: []string{
			"External mounted plugin/theme repositories outside workspace (symlinks unlinked safely)",
			"Existing backups in backups/ (plus optional pre-delete SQL export below)",
		},
		ConfirmToken:  st.Slug,
		ExtraCheckID:  "export_db",
		ExtraCheckLbl: "Export database SQL (.sql.gz) to backups/pre-delete/ before deleting",
		ExtraChecked:  true,
		ActionLabel:   "Delete Website",
		PostURL:       "/sites/" + st.Slug + "/delete",
		Target:        "#sites-active-job",
	}).Render(ctx, w)
}

func formatSiteURL(domain string, httpPort int) string {
	if httpPort <= 0 || httpPort == 80 {
		return "http://" + domain
	}
	return fmt.Sprintf("http://%s:%d", domain, httpPort)
}
