package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/accnet/woodev/internal/api"
	"github.com/accnet/woodev/internal/app"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/dns"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/platform"
	webassets "github.com/accnet/woodev/web"
	"github.com/spf13/cobra"
)

var (
	version = "0.1.0-dev"
	commit  = "dev"
	date    = "unknown"
)

func main() {
	var (
		workspaceFlag string
		socketFlag    string
		panelPortFlag int
	)

	rootCmd := &cobra.Command{
		Use:          "woodev",
		Short:        "WooDev — Local WordPress/WooCommerce Shared LEMP Development Panel",
		SilenceUsage: true,
	}
	rootCmd.PersistentFlags().StringVar(&workspaceFlag, "workspace", "", "Override WooDev workspace directory (default ~/WooDev or $WOODEV_WORKSPACE)")
	rootCmd.PersistentFlags().StringVar(&socketFlag, "socket", "", "Override daemon Unix socket path (default $WOODEV_SOCKET or $XDG_RUNTIME_DIR/woodev.sock)")
	rootCmd.PersistentFlags().IntVar(&panelPortFlag, "port", app.DefaultPanelPort, "Panel HTTP port on 127.0.0.1")

	resolveSocket := func() (core.Paths, string, error) {
		paths, err := core.ResolvePaths(workspaceFlag)
		if err != nil {
			return core.Paths{}, "", err
		}
		sock := socketFlag
		if sock == "" {
			sock = paths.SocketPath()
		}
		return paths, sock, nil
	}

	// woodev version
	var showDaemonVer bool
	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Print WooDev version and build metadata",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "woodev %s (commit=%s built=%s go=%s %s/%s assets=%s)\n",
				version, commit, date, runtime.Version(), runtime.GOOS, runtime.GOARCH, webassets.AssetsHash()[:12])
			if showDaemonVer {
				_, sock, err := resolveSocket()
				if err != nil {
					return err
				}
				cli := api.NewClient(sock, version)
				ver, err := cli.Version(cmd.Context())
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "daemon %s (commit=%s api=%s pid=%d panel=%s)\n",
					ver.Version, ver.Commit, ver.APIVersion, ver.PID, ver.PanelURL)
				if warn := api.CheckVersionCompat(version, ver.Version); warn != "" {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", warn)
				}
			}
			return nil
		},
	}
	versionCmd.Flags().BoolVar(&showDaemonVer, "daemon", false, "Also query running daemon version via Unix socket")

	// woodev serve
	var devRoutes bool
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the WooDev background daemon (single-instance flock, panel UI + /api/v1 Unix socket)",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
				return err
			}
			logger, closeLog, err := core.NewLogger(os.Stderr, paths.LogFilePath(), slog.LevelInfo)
			if err != nil {
				return err
			}
			defer func() { _ = closeLog() }()

			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			d, err := app.StartDaemon(ctx, app.DaemonConfig{
				Paths:      paths,
				Port:       panelPortFlag,
				SocketPath: sock,
				Version:    version,
				Commit:     commit,
				DevRoutes:  devRoutes,
				Logger:     logger,
			})
			if err != nil {
				return err
			}
			return d.Run(ctx)
		},
	}
	serveCmd.Flags().BoolVar(&devRoutes, "dev", false, "Enable dev-only showcase routes (/_components, /_jobs-demo)")

	// woodev status
	var (
		statusJSON        bool
		statusNoAutostart bool
	)
	statusCmd := &cobra.Command{
		Use:   "status",
		Short: "Show WooDev daemon, shared stack, and websites status",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, ver, err := ensureDaemonClient(cmd.Context(), paths, sock, panelPortFlag, !statusNoAutostart)
			if err != nil {
				return err
			}
			if warn := api.CheckVersionCompat(version, ver.Version); warn != "" {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", warn)
			}
			st, err := cli.Status(cmd.Context())
			if err != nil {
				return err
			}
			if statusJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(st)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "WooDev daemon: running (PID %d)\n", st.PID)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Panel URL:     %s\n", st.PanelURL)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Workspace:     %s\n", st.Workspace)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Initialized:   %v\n", st.Initialized)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Docker:        %v\n", st.DockerReachable)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Stack health:  %s\n", st.StackHealth)
			if len(st.Services) > 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Services:")
				for _, svc := range st.Services {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "  %-14s observed=%-8s health=%-10s desired=%s\n",
						svc.Name, svc.Observed, svc.Health, svc.Desired)
				}
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Sites:         %d total (%d ready, %d disabled, %d error)\n",
				st.SitesSummary.Total, st.SitesSummary.Ready, st.SitesSummary.Disabled, st.SitesSummary.Error)
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Active jobs:   %d\n", st.ActiveJobs)
			return nil
		},
	}
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "Output status as JSON")
	statusCmd.Flags().BoolVar(&statusNoAutostart, "no-autostart", false, "Fail instead of auto-starting the daemon if not running")

	// woodev open
	var openNoBrowser bool
	openCmd := &cobra.Command{
		Use:   "open",
		Short: "Start daemon if needed and open the authenticated WooDev panel URL",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			_, ver, err := ensureDaemonClient(cmd.Context(), paths, sock, panelPortFlag, true)
			if err != nil {
				return err
			}
			if warn := api.CheckVersionCompat(version, ver.Version); warn != "" {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", warn)
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), ver.BootstrapURL)
			if !openNoBrowser {
				tryOpenBrowser(ver.BootstrapURL)
			}
			return nil
		},
	}
	openCmd.Flags().BoolVar(&openNoBrowser, "no-browser", false, "Print the bootstrap login URL without launching a browser")

	// woodev doctor
	var doctorJSON bool
	doctorCmd := &cobra.Command{
		Use:   "doctor",
		Short: "Run host environment preflight checks (Docker, Compose, ACL, disk, ports, SELinux, systemd)",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := core.ResolvePaths(workspaceFlag)
			if err != nil {
				return err
			}
			rep := platform.RunPreflight(cmd.Context(), paths.Root, docker.NewClient(""), docker.NewComposeRunner())
			if doctorJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(rep)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "WooDev Preflight Report (%s %s, WSL%d)\n\n",
				rep.Platform.DistroPretty, rep.Platform.Arch, rep.Platform.WSLVersion)
			for _, c := range rep.Checks {
				badge := "[OK]     "
				switch c.Severity {
				case platform.SeverityBlocker:
					badge = "[BLOCKER]"
				case platform.SeverityWarn:
					badge = "[WARN]   "
				case platform.SeverityInfo:
					badge = "[INFO]   "
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %-22s %s\n", badge, c.ID, c.Summary)
				if c.Hint != "" {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "          hint: %s\n", c.Hint)
				}
			}
			if rep.HasBlockers {
				return core.PreconditionError("preflight found blocking issues", "Resolve all [BLOCKER] items above and re-run `woodev doctor`.", nil)
			}
			return nil
		},
	}
	doctorCmd.Flags().BoolVar(&doctorJSON, "json", false, "Output preflight report as JSON")

	// woodev init
	var (
		initHTTPPort    int
		initHTTPSPort   int
		initMailpitPort int
		initSuffix      string
		initPHP         string
		initProject     string
		initAutoStart   bool
		initNoStart     bool
		initJSON        bool
	)
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize WooDev workspace, validate compose.yaml, and start the shared LEMP stack",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, panelPortFlag, true)
			if err != nil {
				return err
			}
			jobID, err := cli.Init(cmd.Context(), api.InitRequest{
				WorkspacePath:    paths.Root,
				ProjectName:      initProject,
				HTTPPort:         initHTTPPort,
				HTTPSPort:        initHTTPSPort,
				MailpitPort:      initMailpitPort,
				DomainSuffix:     initSuffix,
				DefaultRuntimeID: initPHP,
				AutoStart:        initAutoStart,
				SkipStackStart:   initNoStart,
			})
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
				if !initJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if initJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(j)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "WooDev workspace initialized cleanly (job=%s).\n", j.ID)
			return nil
		},
	}
	initCmd.Flags().IntVar(&initHTTPPort, "http-port", 8080, "HTTP port for Nginx (default 8080)")
	initCmd.Flags().IntVar(&initHTTPSPort, "https-port", 8443, "HTTPS port for Nginx (default 8443)")
	initCmd.Flags().IntVar(&initMailpitPort, "mailpit-port", 8025, "Mailpit UI port (default 8025)")
	initCmd.Flags().StringVar(&initSuffix, "domain-suffix", ".localhost", "Default site domain suffix (.localhost or .test)")
	initCmd.Flags().StringVar(&initPHP, "php", "php-8.3", "Default PHP runtime ID")
	initCmd.Flags().StringVar(&initProject, "project", "", "Override Docker Compose project name (default woodev)")
	initCmd.Flags().BoolVar(&initAutoStart, "auto-start", true, "Enable daemon & stack auto-start")
	initCmd.Flags().BoolVar(&initNoStart, "no-start", false, "Initialize workspace and compose.yaml without starting containers yet")
	initCmd.Flags().BoolVar(&initJSON, "json", false, "Output completed job JSON")

	makeLifecycleCmd := func(action, short string) *cobra.Command {
		var asJSON bool
		c := &cobra.Command{
			Use:   action + " [service]",
			Short: short,
			Args:  cobra.MaximumNArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				paths, sock, err := resolveSocket()
				if err != nil {
					return err
				}
				cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, panelPortFlag, true)
				if err != nil {
					return err
				}
				var jobID jobs.JobID
				if len(args) == 1 {
					jobID, err = cli.ServiceAction(cmd.Context(), args[0], action)
				} else {
					jobID, err = cli.StackAction(cmd.Context(), action)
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
				target := "shared stack"
				if len(args) == 1 {
					target = "service " + args[0]
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Completed %s for %s (job=%s).\n", action, target, j.ID)
				return nil
			},
		}
		c.Flags().BoolVar(&asJSON, "json", false, "Output completed job JSON")
		return c
	}

	startCmd := makeLifecycleCmd("start", "Start the shared LEMP stack (or a single service)")
	stopCmd := makeLifecycleCmd("stop", "Stop the shared LEMP stack (or a single service) preserving volumes")
	restartCmd := makeLifecycleCmd("restart", "Restart the shared LEMP stack (or a single service)")

	// woodev autostart [status|install|uninstall]
	autostartCmd := &cobra.Command{
		Use:   "autostart [status|install|uninstall]",
		Short: "Manage user-level systemd autostart (~/.config/systemd/user/woodev.service)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			action := "status"
			if len(args) == 1 {
				action = args[0]
			}
			paths, err := core.ResolvePaths(workspaceFlag)
			if err != nil {
				return err
			}
			unitDir, err := platform.DefaultUserSystemdDir()
			if err != nil {
				return err
			}
			_, statErr := os.Stat("/run/systemd/system")
			systemdActive := statErr == nil

			switch action {
			case "status":
				info := platform.InspectAutostart(unitDir, systemdActive)
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Systemd active: %v\nInstalled:      %v\nUnit path:      %s\n",
					info.SystemdActive, info.Installed, info.UnitPath)
				if info.FallbackHint != "" {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Note:           %s\n", info.FallbackHint)
				}
				return nil
			case "install":
				exe, err := os.Executable()
				if err != nil {
					return err
				}
				info, err := platform.InstallUserSystemdUnit(cmd.Context(), unitDir, exe, paths.Root, panelPortFlag, systemdActive, true)
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Installed and enabled user service: %s\n", info.UnitPath)
				return nil
			case "uninstall":
				if err := platform.UninstallUserSystemdUnit(cmd.Context(), unitDir, systemdActive, true); err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Removed user systemd service woodev.service.")
				return nil
			default:
				return core.ValidationError("action", "unsupported autostart action "+action, "Use status, install, or uninstall.", nil)
			}
		},
	}

	// woodev hosts [render|ps1|apply] — explicit opt-in helper for .test domains (DNS-01; never auto-elevates)
	var (
		hostsFileFlag    string
		hostsDomainsFlag []string
	)
	hostsCmd := &cobra.Command{
		Use:   "hosts [render|ps1|apply]",
		Short: "Render or apply managed # woodev begin/end hosts entries for optional .test domains",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			action := "render"
			if len(args) == 1 {
				action = args[0]
			}
			switch action {
			case "render":
				_, _ = fmt.Fprint(cmd.OutOrStdout(), dns.RenderHostsBlock(hostsDomainsFlag))
				return nil
			case "ps1":
				_, _ = fmt.Fprint(cmd.OutOrStdout(), dns.RenderWindowsHostsHelperPS1(hostsDomainsFlag))
				return nil
			case "apply":
				if err := dns.ApplyHostsBlockToFile(hostsFileFlag, hostsDomainsFlag); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Updated managed WooDev block in %s.\n", hostsFileFlag)
				return nil
			default:
				return core.ValidationError("action", "unsupported hosts action "+action, "Use render, ps1, or apply.", nil)
			}
		},
	}
	hostsCmd.Flags().StringVar(&hostsFileFlag, "file", "/etc/hosts", "Target hosts file for apply")
	hostsCmd.Flags().StringSliceVar(&hostsDomainsFlag, "domain", nil, ".test domains to include in managed block")

	siteCmd := newSiteCommand(resolveSocket, &panelPortFlag)
	wpCmd := newWPCommand(resolveSocket, &panelPortFlag)
	composerCmd := newComposerCommand(resolveSocket, &panelPortFlag)
	logsCmd := newLogsCommand(resolveSocket, &panelPortFlag)
	phpCmd := newPHPCommand(resolveSocket, &panelPortFlag)
	backupCmd := newBackupCommand(resolveSocket, &panelPortFlag)

	rootCmd.AddCommand(versionCmd, serveCmd, statusCmd, openCmd, doctorCmd, initCmd, startCmd, stopCmd, restartCmd, autostartCmd, hostsCmd, siteCmd, wpCmd, composerCmd, logsCmd, phpCmd, backupCmd)

	if err := rootCmd.Execute(); err != nil {
		os.Exit(core.CLIExitCode(err))
	}
}

func ensureDaemonClient(ctx context.Context, paths core.Paths, socketPath string, panelPort int, autostart bool) (*api.Client, *api.VersionResponse, error) {
	cli := api.NewClient(socketPath, version)
	if ver, err := cli.Version(ctx); err == nil {
		return cli, ver, nil
	} else if !autostart {
		return nil, nil, err
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, nil, core.ExternalError("os", "cannot locate woodev executable for auto-start", "Run `woodev serve` manually.", err)
	}

	if err := os.MkdirAll(paths.StateDir(), 0o700); err != nil {
		return nil, nil, err
	}
	logFile, err := os.OpenFile(paths.LogFilePath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, nil, err
	}

	args := []string{
		"serve",
		"--workspace", paths.Root,
		"--socket", socketPath,
		"--port", strconv.Itoa(panelPort),
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, nil, core.ExternalError("os", "failed to auto-start woodev daemon", "Run `woodev serve` manually to inspect errors.", err)
	}
	_ = logFile.Close()
	_ = cmd.Process.Release()

	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		ver, err := cli.Version(ctx)
		if err == nil {
			return cli, ver, nil
		}
		lastErr = err
		time.Sleep(80 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = errors.New("timed out waiting for daemon socket")
	}
	return nil, nil, core.ExternalError("daemon", "auto-started daemon did not become ready in time", "Inspect "+paths.LogFilePath(), lastErr)
}

func tryOpenBrowser(url string) {
	// Prefer wslview on WSL2, fallback to xdg-open on Linux desktop. Best-effort, never fails command.
	for _, bin := range []string{"wslview", "xdg-open"} {
		if path, err := exec.LookPath(bin); err == nil {
			c := exec.Command(path, url)
			_ = c.Start()
			return
		}
	}
}
