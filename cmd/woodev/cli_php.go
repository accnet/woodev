package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/spf13/cobra"
)

func newPHPCommand(resolveSocket socketResolver, panelPortFlag *int) *cobra.Command {
	phpCmd := &cobra.Command{
		Use:   "php [list|install|remove|default|set | <slug> -- <php args...>]",
		Short: "Manage PHP runtimes (list, install, remove, set) or run PHP CLI inside a site container as its non-root UID",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			slug := strings.TrimSpace(args[0])
			phpArgs := args[1:]
			if len(phpArgs) == 0 {
				phpArgs = []string{"-v"}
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
					fmt.Sprintf("website %q is %s (must be ready to run PHP CLI)", slug, st.Lifecycle),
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
			execArgs, err := buildPHPExecArgs(cid, st, hasTTY, phpArgs)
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
				return core.ExternalError("docker", "failed to execute php inside site container", "Ensure Docker and the site's PHP runtime container are running.", err)
			}
			return nil
		},
	}

	// woodev php list
	var listJSON bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List installed and available PHP runtimes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			resp, err := cli.ListRuntimes(cmd.Context())
			if err != nil {
				return err
			}
			if listJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(resp)
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "RUNTIME\tVERSION\tINSTALLED\tSTATUS\tDEFAULT\tSITES")
			for _, c := range resp.Catalog {
				inst := "no"
				st := "-"
				def := ""
				if c.Installed {
					inst = "yes"
					st = c.Status
				}
				if c.IsDefault {
					def = "*"
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\n",
					c.RuntimeID, c.Version, inst, st, def, c.SiteCount)
			}
			return tw.Flush()
		},
	}
	listCmd.Flags().BoolVar(&listJSON, "json", false, "Output runtimes and catalog as JSON")

	// woodev php install <version>
	var installJSON bool
	installCmd := &cobra.Command{
		Use:   "install <version>",
		Short: "Build and start an additional PHP runtime (8.1, 8.2, 8.3, 8.4)",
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
			jobID, err := cli.InstallRuntime(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
				if !installJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if installJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(j)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Installed PHP runtime %s (job=%s).\n", site.NormalizeRuntimeID(args[0]), j.ID)
			return nil
		},
	}
	installCmd.Flags().BoolVar(&installJSON, "json", false, "Output completed job as JSON")

	// woodev php remove <version|runtime-id>
	var removeJSON bool
	removeCmd := &cobra.Command{
		Use:   "remove <version>",
		Short: "Remove an unused PHP runtime without deleting other runtime images",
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
			rtID := site.NormalizeRuntimeID(args[0])
			jobID, err := cli.RemoveRuntime(cmd.Context(), rtID)
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
				if !removeJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if removeJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(j)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Removed PHP runtime %s (job=%s).\n", rtID, j.ID)
			return nil
		},
	}
	removeCmd.Flags().BoolVar(&removeJSON, "json", false, "Output completed job as JSON")

	// woodev php default <version>
	defaultCmd := &cobra.Command{
		Use:   "default <version>",
		Short: "Set the default PHP runtime for newly created websites",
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
			rtID := site.NormalizeRuntimeID(args[0])
			if err := cli.SetDefaultRuntime(cmd.Context(), rtID); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Set default PHP runtime to %s.\n", rtID)
			return nil
		},
	}

	// woodev php set <slug> <version>
	var setJSON bool
	setCmd := &cobra.Command{
		Use:   "set <slug> <version>",
		Short: "Switch a website's PHP version with automatic health probe rollback",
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
			slug := strings.TrimSpace(args[0])
			rtID := site.NormalizeRuntimeID(args[1])
			jobID, err := cli.SwitchSiteRuntime(cmd.Context(), slug, rtID)
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
				if !setJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if setJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(j)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Switched website %q to %s (job=%s).\n", slug, rtID, j.ID)
			return nil
		},
	}
	setCmd.Flags().BoolVar(&setJSON, "json", false, "Output completed job as JSON")

	phpCmd.AddCommand(listCmd, installCmd, removeCmd, defaultCmd, setCmd)
	return phpCmd
}

// buildPHPExecArgs builds discrete `docker exec` args invoking `php` strictly under the non-root site UID:GID.
func buildPHPExecArgs(containerID string, s *site.Site, hasTTY bool, phpArgs []string) ([]string, error) {
	if strings.TrimSpace(containerID) == "" {
		return nil, core.ValidationError("container", "empty runtime container ID", "", nil)
	}
	if s == nil || strings.TrimSpace(s.Slug) == "" {
		return nil, core.ValidationError("site", "invalid site specification", "", nil)
	}
	if s.UID < minSiteUID || s.UID > maxSiteUID {
		return nil, core.PreconditionError(
			fmt.Sprintf("refusing to exec php with out-of-range UID %d (must be %d..%d)", s.UID, minSiteUID, maxSiteUID),
			"PHP CLI never runs as root inside runtime containers.",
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
		containerID,
		"php",
	)
	args = append(args, phpArgs...)
	return args, nil
}
