package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/site"
	"github.com/spf13/cobra"
)

const (
	minSiteUID = 20001
	maxSiteUID = 59999
)

type socketResolver func() (core.Paths, string, error)

func newSiteCommand(resolveSocket socketResolver, panelPortFlag *int) *cobra.Command {
	siteCmd := &cobra.Command{
		Use:   "site",
		Short: "Manage local WordPress & WooCommerce websites (list, create, info, enable, disable, delete)",
	}

	// woodev site list
	var listJSON bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List all managed websites",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			sites, err := cli.ListSites(cmd.Context())
			if err != nil {
				return err
			}
			if listJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(sites)
			}
			if len(sites) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No websites yet. Create one with `woodev site create <name>`.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "SLUG\tNAME\tKIND\tDOMAIN\tRUNTIME\tUID\tSTATUS")
			for _, st := range sites {
				status := string(st.Lifecycle)
				if st.Status != nil && st.Status.DisplayLabel != "" {
					status = st.Status.DisplayLabel
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n",
					st.Slug, st.Name, st.Kind, st.Domain, st.RuntimeID, st.UID, status)
			}
			return tw.Flush()
		},
	}
	listCmd.Flags().BoolVar(&listJSON, "json", false, "Output sites as JSON")

	// woodev site info <slug>
	var infoJSON bool
	infoCmd := &cobra.Command{
		Use:   "info <slug>",
		Short: "Show details for a single website",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			st, err := cli.GetSite(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if infoJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(st)
			}
			statusResp, _ := cli.Status(cmd.Context())
			siteURL := "http://" + st.Domain
			if statusResp != nil && statusResp.HTTPPort > 0 && statusResp.HTTPPort != 80 {
				siteURL = fmt.Sprintf("http://%s:%d", st.Domain, statusResp.HTTPPort)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Slug:       %s\n", st.Slug)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Name:       %s\n", st.Name)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Kind:       %s\n", st.Kind)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "URL:        %s\n", siteURL)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Runtime:    %s\n", st.RuntimeID)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "UID:        %d\n", st.UID)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Database:   %s (user: %s)\n", st.DBName, st.DBUser)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Lifecycle:  %s\n", st.Lifecycle)
			return nil
		},
	}
	infoCmd.Flags().BoolVar(&infoJSON, "json", false, "Output site details as JSON")

	// woodev site create <name>
	var (
		createSlug       string
		createKind       string
		createSuffix     string
		createRuntime    string
		createWPVersion  string
		createAdminUser  string
		createAdminEmail string
		createDebug      bool
		createNoDB       bool
		createJSON       bool
	)
	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new WordPress, WooCommerce, or Blank PHP website",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			resp, err := cli.CreateSite(cmd.Context(), site.CreateRequest{
				Name:         args[0],
				Slug:         createSlug,
				DomainSuffix: createSuffix,
				Kind:         site.Kind(createKind),
				RuntimeID:    createRuntime,
				WPVersion:    createWPVersion,
				AdminUser:    createAdminUser,
				AdminEmail:   createAdminEmail,
				WPDebug:      createDebug,
				SkipDB:       createNoDB,
			})
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), resp.JobID, func(cur *jobs.Job) {
				if !createJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			st, _ := cli.GetSite(cmd.Context(), resp.Slug)
			if createJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]any{
					"site": st,
					"job":  j,
				})
			}
			statusResp, _ := cli.Status(cmd.Context())
			domain := resp.Slug + createSuffix
			if st != nil {
				domain = st.Domain
			}
			siteURL := "http://" + domain
			if statusResp != nil && statusResp.HTTPPort > 0 && statusResp.HTTPPort != 80 {
				siteURL = fmt.Sprintf("http://%s:%d", domain, statusResp.HTTPPort)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Website %q is ready: %s (job=%s)\n", resp.Slug, siteURL, j.ID)
			return nil
		},
	}
	createCmd.Flags().StringVar(&createSlug, "slug", "", "Optional site slug (auto-derived from name if omitted)")
	createCmd.Flags().StringVar(&createKind, "kind", string(site.KindWordPress), "Site kind: wp, woo, or blank")
	createCmd.Flags().StringVar(&createSuffix, "suffix", ".localhost", "Domain suffix (.localhost or .test)")
	createCmd.Flags().StringVar(&createRuntime, "runtime", "php-8.3", "PHP runtime ID (default php-8.3)")
	createCmd.Flags().StringVar(&createWPVersion, "wp-version", "latest", "WordPress version (default latest)")
	createCmd.Flags().StringVar(&createAdminUser, "admin-user", "admin", "WordPress admin username")
	createCmd.Flags().StringVar(&createAdminEmail, "admin-email", "", "WordPress admin email")
	createCmd.Flags().BoolVar(&createDebug, "debug", false, "Enable WP_DEBUG on creation")
	createCmd.Flags().BoolVar(&createNoDB, "no-db", false, "Skip MariaDB provisioning (for --kind blank sites)")
	createCmd.Flags().BoolVar(&createJSON, "json", false, "Output created site and job as JSON")

	// woodev site enable|disable <slug>
	makeToggleCmd := func(action, short string) *cobra.Command {
		var asJSON bool
		c := &cobra.Command{
			Use:   action + " <slug>",
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				paths, sock, err := resolveSocket()
				if err != nil {
					return err
				}
				cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
				if err != nil {
					return err
				}
				var jobID jobs.JobID
				if action == "enable" {
					jobID, err = cli.EnableSite(cmd.Context(), args[0])
				} else {
					jobID, err = cli.DisableSite(cmd.Context(), args[0])
				}
				if err != nil {
					return err
				}
				j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
					if !asJSON {
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
					}
				})
				if err != nil {
					return err
				}
				if asJSON {
					enc := json.NewEncoder(cmd.OutOrStdout())
					enc.SetIndent("", "  ")
					return enc.Encode(j)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Website %q %sd (job=%s).\n", args[0], action, j.ID)
				return nil
			},
		}
		c.Flags().BoolVar(&asJSON, "json", false, "Output completed job as JSON")
		return c
	}

	// woodev site delete <slug>
	var (
		deleteExportDB bool
		deleteYes      bool
		deleteJSON     bool
	)
	deleteCmd := &cobra.Command{
		Use:   "delete <slug>",
		Short: "Permanently delete a website, its files, and its database",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := strings.TrimSpace(args[0])
			if !deleteYes {
				if !isTerminalFile(os.Stdin) {
					return core.ValidationError("yes", "refusing to delete website without confirmation", "Pass --yes to confirm permanent deletion in non-interactive mode.", nil)
				}
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Type %q to permanently delete website files and database: ", slug)
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if strings.TrimSpace(line) != slug {
					return core.ValidationError("confirm", "deletion cancelled (confirmation did not match slug)", "", nil)
				}
			}
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			jobID, err := cli.DeleteSite(cmd.Context(), slug, deleteExportDB)
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
				if !deleteJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if deleteJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(j)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deleted website %q (job=%s).\n", slug, j.ID)
			return nil
		},
	}
	deleteCmd.Flags().BoolVar(&deleteExportDB, "export-db", true, "Export database dump to backups/pre-delete/ before dropping DB")
	deleteCmd.Flags().BoolVar(&deleteYes, "yes", false, "Skip interactive confirmation prompt")
	deleteCmd.Flags().BoolVar(&deleteJSON, "json", false, "Output completed job as JSON")

	// woodev site clone <source-slug> <new-name>
	var (
		cloneNewSlug string
		cloneSuffix  string
		cloneJSON    bool
	)
	cloneCmd := &cobra.Command{
		Use:   "clone <source-slug> <new-name>",
		Short: "Clone an existing website into an isolated new website",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			resp, err := cli.CloneSite(cmd.Context(), site.CloneRequest{
				SourceSlug:   strings.TrimSpace(args[0]),
				NewName:      strings.TrimSpace(args[1]),
				NewSlug:      strings.TrimSpace(cloneNewSlug),
				DomainSuffix: strings.TrimSpace(cloneSuffix),
			})
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), resp.JobID, func(cur *jobs.Job) {
				if !cloneJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if cloneJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]any{"slug": resp.Slug, "job": j})
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Cloned %q -> %q (job=%s).\n", args[0], resp.Slug, j.ID)
			return nil
		},
	}
	cloneCmd.Flags().StringVar(&cloneNewSlug, "slug", "", "Optional target slug for cloned website")
	cloneCmd.Flags().StringVar(&cloneSuffix, "suffix", ".localhost", "Domain suffix (.localhost or .test)")
	cloneCmd.Flags().BoolVar(&cloneJSON, "json", false, "Output clone result as JSON")

	siteCmd.AddCommand(
		listCmd,
		infoCmd,
		createCmd,
		cloneCmd,
		makeToggleCmd("enable", "Enable a disabled website (restore FPM pool and Nginx vhost)"),
		makeToggleCmd("disable", "Disable a website (503 vhost, preserve files and database)"),
		deleteCmd,
	)
	return siteCmd
}

func newWPCommand(resolveSocket socketResolver, panelPortFlag *int) *cobra.Command {
	wpCmd := &cobra.Command{
		Use:   "wp <slug> -- <wp-cli args...>",
		Short: "Run WP-CLI inside a website's PHP container strictly as the non-root site UID",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := strings.TrimSpace(args[0])
			wpArgs := args[1:]
			if len(wpArgs) == 0 {
				wpArgs = []string{"--info"}
			}
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			st, err := cli.GetSite(cmd.Context(), slug)
			if err != nil {
				return err
			}
			if st.Lifecycle != site.LifecycleReady {
				return core.PreconditionError(
					fmt.Sprintf("website %q is %s (must be ready to run WP-CLI)", slug, st.Lifecycle),
					"Enable the website first with `woodev site enable "+slug+"`.",
					nil,
				)
			}
			statusResp, err := cli.Status(cmd.Context())
			if err != nil {
				return err
			}
			project := statusResp.ProjectName
			if project == "" {
				project = "woodev"
			}
			cid, err := findRunningRuntimeContainer(cmd.Context(), project, st.RuntimeID)
			if err != nil {
				return err
			}
			hasTTY := isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout)
			execArgs, err := buildWPExecArgs(cid, st, hasTTY, wpArgs)
			if err != nil {
				return err
			}

			c := exec.CommandContext(cmd.Context(), "docker", execArgs...)
			c.Stdin = cmd.InOrStdin()
			c.Stdout = cmd.OutOrStdout()
			c.Stderr = cmd.ErrOrStderr()
			if err := c.Run(); err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					os.Exit(exitErr.ExitCode())
				}
				return core.ExternalError("docker", "failed to execute WP-CLI in site container", "Ensure Docker and the site's PHP runtime container are running.", err)
			}
			return nil
		},
	}
	return wpCmd
}

func newComposerCommand(resolveSocket socketResolver, panelPortFlag *int) *cobra.Command {
	composerCmd := &cobra.Command{
		Use:   "composer <slug> -- <composer args...>",
		Short: "Run Composer inside a website's PHP container strictly as the non-root site UID",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := strings.TrimSpace(args[0])
			composerArgs := args[1:]
			if len(composerArgs) == 0 {
				composerArgs = []string{"--version"}
			}
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			st, err := cli.GetSite(cmd.Context(), slug)
			if err != nil {
				return err
			}
			if st.Lifecycle != site.LifecycleReady {
				return core.PreconditionError(
					fmt.Sprintf("website %q is %s (must be ready to run Composer)", slug, st.Lifecycle),
					"Enable the website first with `woodev site enable "+slug+"`.",
					nil,
				)
			}
			statusResp, err := cli.Status(cmd.Context())
			if err != nil {
				return err
			}
			project := statusResp.ProjectName
			if project == "" {
				project = "woodev"
			}
			cid, err := findRunningRuntimeContainer(cmd.Context(), project, st.RuntimeID)
			if err != nil {
				return err
			}
			hasTTY := isTerminalFile(os.Stdin) && isTerminalFile(os.Stdout)
			execArgs, err := buildComposerExecArgs(cid, st, hasTTY, composerArgs)
			if err != nil {
				return err
			}

			c := exec.CommandContext(cmd.Context(), "docker", execArgs...)
			c.Stdin = cmd.InOrStdin()
			c.Stdout = cmd.OutOrStdout()
			c.Stderr = cmd.ErrOrStderr()
			if err := c.Run(); err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					os.Exit(exitErr.ExitCode())
				}
				return core.ExternalError("docker", "failed to execute Composer in site container", "Ensure Docker and the site's PHP runtime container are running.", err)
			}
			return nil
		},
	}
	return composerCmd
}

func newLogsCommand(resolveSocket socketResolver, panelPortFlag *int) *cobra.Command {
	var (
		sourceFlag string
		followFlag bool
		levelFlag  string
		queryFlag  string
		tailFlag   int
		listFlag   bool
		jsonFlag   bool
	)
	logsCmd := &cobra.Command{
		Use:   "logs [slug|service]",
		Short: "View or follow live logs for a website, shared service, or the WooDev daemon",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			sources, err := cli.ListLogSources(cmd.Context(), "")
			if err != nil {
				return err
			}
			if listFlag || len(args) == 0 {
				if jsonFlag {
					enc := json.NewEncoder(cmd.OutOrStdout())
					enc.SetIndent("", "  ")
					return enc.Encode(sources)
				}
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
				_, _ = fmt.Fprintln(tw, "ID\tGROUP\tTARGET\tLABEL")
				for _, src := range sources {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", src.ID, src.Group, src.Target, src.Label)
				}
				return tw.Flush()
			}

			sourceID, err := resolveLogSourceID(args[0], sourceFlag, sources)
			if err != nil {
				return err
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			enc := json.NewEncoder(cmd.OutOrStdout())
			err = cli.StreamLogs(ctx, sourceID, logs.Filter{
				Level:  levelFlag,
				Query:  queryFlag,
				Tail:   tailFlag,
				Follow: followFlag,
			}, func(e logs.LogEntry) error {
				if jsonFlag {
					return enc.Encode(e)
				}
				_, wErr := fmt.Fprintln(cmd.OutOrStdout(), e.Text)
				return wErr
			})
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
	logsCmd.Flags().StringVar(&sourceFlag, "source", "php-error", "Site log type when targeting a site slug: php-error, php-slow, nginx-error, nginx-access, wp-debug")
	logsCmd.Flags().BoolVarP(&followFlag, "follow", "f", false, "Follow live log output until Ctrl+C")
	logsCmd.Flags().StringVar(&levelFlag, "level", "all", "Minimum log level: all, warn, error")
	logsCmd.Flags().StringVar(&queryFlag, "q", "", "Case-insensitive substring filter")
	logsCmd.Flags().IntVar(&tailFlag, "tail", 100, "Number of recent lines to display")
	logsCmd.Flags().BoolVar(&listFlag, "list", false, "List all available log sources")
	logsCmd.Flags().BoolVar(&jsonFlag, "json", false, "Output log entries (or sources) as JSON / NDJSON")
	return logsCmd
}

// buildWPExecArgs constructs shell-free discrete `docker exec` arguments strictly under the non-root site UID:GID.
func buildWPExecArgs(containerID string, s *site.Site, hasTTY bool, wpArgs []string) ([]string, error) {
	if strings.TrimSpace(containerID) == "" {
		return nil, core.ValidationError("container", "empty runtime container ID", "", nil)
	}
	if s == nil || strings.TrimSpace(s.Slug) == "" {
		return nil, core.ValidationError("site", "invalid site specification", "", nil)
	}
	if s.UID < minSiteUID || s.UID > maxSiteUID {
		return nil, core.PreconditionError(
			fmt.Sprintf("refusing to exec WP-CLI with out-of-range UID %d (must be %d..%d)", s.UID, minSiteUID, maxSiteUID),
			"WP-CLI never runs as root inside runtime containers.",
			nil,
		)
	}
	userSpec := fmt.Sprintf("%d:%d", s.UID, s.UID)
	workDir := fmt.Sprintf("/srv/sites/%s/public", s.Slug)
	homeDir := fmt.Sprintf("/srv/sites/%s/tmp", s.Slug)

	args := []string{"exec", "-i"}
	if hasTTY {
		args = append(args, "-t")
	}
	args = append(args,
		"--user", userSpec,
		"--workdir", workDir,
		"-e", "HOME="+homeDir,
		"-e", "WP_CLI_CACHE_DIR="+homeDir+"/.wp-cli/cache",
		containerID,
		"wp",
	)
	args = append(args, wpArgs...)
	return args, nil
}

// buildComposerExecArgs constructs shell-free discrete `docker exec` arguments for Composer under non-root site UID:GID (WP-10).
func buildComposerExecArgs(containerID string, s *site.Site, hasTTY bool, composerArgs []string) ([]string, error) {
	if strings.TrimSpace(containerID) == "" {
		return nil, core.ValidationError("container", "empty runtime container ID", "", nil)
	}
	if s == nil || strings.TrimSpace(s.Slug) == "" {
		return nil, core.ValidationError("site", "invalid site specification", "", nil)
	}
	if s.UID < minSiteUID || s.UID > maxSiteUID {
		return nil, core.PreconditionError(
			fmt.Sprintf("refusing to exec Composer with out-of-range UID %d (must be %d..%d)", s.UID, minSiteUID, maxSiteUID),
			"Composer never runs as root inside runtime containers.",
			nil,
		)
	}
	userSpec := fmt.Sprintf("%d:%d", s.UID, s.UID)
	workDir := fmt.Sprintf("/srv/sites/%s/public", s.Slug)
	homeDir := fmt.Sprintf("/srv/sites/%s/tmp", s.Slug)

	args := []string{"exec", "-i"}
	if hasTTY {
		args = append(args, "-t")
	}
	args = append(args,
		"--user", userSpec,
		"--workdir", workDir,
		"-e", "HOME="+homeDir,
		"-e", "COMPOSER_HOME="+homeDir+"/.composer",
		containerID,
		"composer",
	)
	args = append(args, composerArgs...)
	return args, nil
}

func findRunningRuntimeContainer(ctx context.Context, project, runtimeID string) (string, error) {
	dock := docker.NewClient("")
	containers, err := dock.ListContainers(ctx, project)
	if err != nil {
		return "", err
	}
	for _, c := range containers {
		if c.Labels["com.docker.compose.service"] == runtimeID && c.State == "running" {
			return c.ID, nil
		}
	}
	return "", core.PreconditionError(
		fmt.Sprintf("runtime container %q is not running for project %q", runtimeID, project),
		"Start the stack with `woodev start` first.",
		nil,
	)
}

func resolveLogSourceID(target, siteSource string, sources []logs.Source) (string, error) {
	target = strings.TrimSpace(target)
	siteSource = strings.TrimSpace(siteSource)
	if siteSource == "" {
		siteSource = "php-error"
	}
	// 1. Exact ID match (e.g. "site:myshop:nginx-error", "service:nginx", "daemon:woodev")
	for _, s := range sources {
		if s.ID == target {
			return s.ID, nil
		}
	}
	// 2. Daemon shorthand
	if target == "daemon" || target == "woodev" {
		for _, s := range sources {
			if s.Group == "daemon" {
				return s.ID, nil
			}
		}
	}
	// 3. Shared service shorthand (e.g. "nginx", "mariadb", "php-8.3")
	svcCandidate := "service:" + target
	for _, s := range sources {
		if s.ID == svcCandidate {
			return s.ID, nil
		}
	}
	// 4. Site slug + requested source kind (e.g. "myshop" + "php-error" -> "site:myshop:php-error")
	siteCandidate := fmt.Sprintf("site:%s:%s", target, siteSource)
	for _, s := range sources {
		if s.ID == siteCandidate {
			return s.ID, nil
		}
	}
	// 5. Fallback: any first source whose Target matches site slug
	for _, s := range sources {
		if s.Target == target {
			return s.ID, nil
		}
	}
	return "", core.NotFoundError(
		fmt.Sprintf("unknown log target %q (source=%q)", target, siteSource),
		"Run `woodev logs --list` to inspect available site, service, and daemon log sources.",
		nil,
	)
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
