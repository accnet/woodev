package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/database"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/spf13/cobra"
)

func newBackupCommand(resolveSocket socketResolver, panelPortFlag *int) *cobra.Command {
	bkpCmd := &cobra.Command{
		Use:   "backup",
		Short: "Create, list, verify, restore, and delete WooDev site backups",
	}

	// woodev backup list [--site <slug>] [--json]
	var (
		listSite string
		listJSON bool
	)
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List recorded WooDev backup archives",
		RunE: func(cmd *cobra.Command, _ []string) error {
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			resp, err := cli.ListBackups(cmd.Context(), listSite)
			if err != nil {
				return err
			}
			if listJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(resp)
			}
			if len(resp.Backups) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No backups found.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "ID\tSITE\tKIND\tSIZE\tVERIFIED\tCREATED\tFILE")
			for _, b := range resp.Backups {
				ver := "no"
				if b.Verified {
					ver = "yes"
				}
				if b.FileMissing {
					ver = "missing"
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					b.ID, b.SiteSlug, b.Kind, database.FormatBytes(b.SizeBytes), ver, b.CreatedAt, b.FileName)
			}
			_ = tw.Flush()
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "\nTotal: %d backup(s), %s (retention: keep %d/site)\n",
				resp.Stats.TotalCount, database.FormatBytes(resp.Stats.TotalBytes), resp.Stats.RetentionCount)
			return nil
		},
	}
	listCmd.Flags().StringVar(&listSite, "site", "", "Filter backups by site slug")
	listCmd.Flags().BoolVar(&listJSON, "json", false, "Output backups as JSON")

	// woodev backup create <slug> [--kind full|db|files] [--json]
	var (
		createKind string
		createJSON bool
	)
	createCmd := &cobra.Command{
		Use:   "create <slug>",
		Short: "Create a verified backup archive for a website",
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
			jobID, err := cli.CreateBackup(cmd.Context(), strings.TrimSpace(args[0]), backup.Kind(createKind))
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
				if !createJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if createJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(j)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Backup completed for %q (kind=%s, job=%s).\n", args[0], createKind, j.ID)
			return nil
		},
	}
	createCmd.Flags().StringVar(&createKind, "kind", string(backup.KindFull), "Backup kind: full, db, or files")
	createCmd.Flags().BoolVar(&createJSON, "json", false, "Output completed job as JSON")

	// woodev backup verify <backup-id> [--json]
	var verifyJSON bool
	verifyCmd := &cobra.Command{
		Use:   "verify <backup-id>",
		Short: "Verify archive manifest and SHA-256 checksums",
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
			vr, err := cli.VerifyBackup(cmd.Context(), strings.TrimSpace(args[0]))
			if err != nil {
				return err
			}
			if verifyJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(vr)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Backup %s is VALID (%s, %s, %d file entries checked).\n",
				vr.Manifest.BackupID, database.FormatBytes(vr.SizeBytes), vr.ArchiveSHA256, vr.FilesChecked)
			return nil
		},
	}
	verifyCmd.Flags().BoolVar(&verifyJSON, "json", false, "Output verification result as JSON")

	// woodev backup restore <backup-id> [--target <slug> --yes | --new-slug <slug> --new-name <name>]
	var (
		restoreTarget    string
		restoreNewSlug   string
		restoreNewName   string
		restoreSuffix    string
		restoreYes       bool
		restoreJSON      bool
	)
	restoreCmd := &cobra.Command{
		Use:   "restore <backup-id>",
		Short: "Restore a verified backup into an existing site (with safety backup) or a new site",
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
			req := backup.RestoreRequest{
				BackupID:     strings.TrimSpace(args[0]),
				TargetSlug:   strings.TrimSpace(restoreTarget),
				DomainSuffix: strings.TrimSpace(restoreSuffix),
			}
			if restoreNewSlug != "" || restoreNewName != "" {
				req.CreateNewSite = true
				req.NewSiteSlug = strings.TrimSpace(restoreNewSlug)
				req.NewSiteName = strings.TrimSpace(restoreNewName)
			} else {
				if req.TargetSlug == "" {
					// Look up backup's original site slug for confirmation.
					listResp, err := cli.ListBackups(cmd.Context(), "")
					if err != nil {
						return err
					}
					for _, b := range listResp.Backups {
						if b.ID == req.BackupID {
							req.TargetSlug = b.SiteSlug
							break
						}
					}
				}
				if !restoreYes {
					return core.ValidationError("yes", fmt.Sprintf("pass --yes to confirm overwriting existing site %q (a pre-restore safety backup will be created automatically)", req.TargetSlug), "", nil)
				}
				req.ConfirmSlug = req.TargetSlug
			}

			jobID, err := cli.RestoreBackup(cmd.Context(), req)
			if err != nil {
				return err
			}
			j, err := cli.WaitJob(cmd.Context(), jobID, func(cur *jobs.Job) {
				if !restoreJSON {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "[%3d%%] %s (%s)\n", cur.ProgressPct, cur.Type, cur.Status)
				}
			})
			if err != nil {
				return err
			}
			if restoreJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(j)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Restore completed (job=%s).\n", j.ID)
			return nil
		},
	}
	restoreCmd.Flags().StringVar(&restoreTarget, "target", "", "Existing site slug to restore into (defaults to backup's original site)")
	restoreCmd.Flags().StringVar(&restoreNewSlug, "new-slug", "", "Create a new site with this slug and restore into it")
	restoreCmd.Flags().StringVar(&restoreNewName, "new-name", "", "Display name when creating a new site for restore")
	restoreCmd.Flags().StringVar(&restoreSuffix, "suffix", ".localhost", "Domain suffix when creating a new site")
	restoreCmd.Flags().BoolVar(&restoreYes, "yes", false, "Confirm overwriting existing site during restore")
	restoreCmd.Flags().BoolVar(&restoreJSON, "json", false, "Output completed job as JSON")

	// woodev backup delete <backup-id> --yes
	var (
		delYes  bool
		delJSON bool
	)
	deleteCmd := &cobra.Command{
		Use:   "delete <backup-id>",
		Short: "Delete a WooDev backup archive (verifies manifest.json before removing)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !delYes {
				return core.ValidationError("yes", "pass --yes to confirm deleting backup archive", "", nil)
			}
			paths, sock, err := resolveSocket()
			if err != nil {
				return err
			}
			cli, _, err := ensureDaemonClient(cmd.Context(), paths, sock, *panelPortFlag, true)
			if err != nil {
				return err
			}
			if err := cli.DeleteBackup(cmd.Context(), strings.TrimSpace(args[0])); err != nil {
				return err
			}
			if delJSON {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), `{"ok":true}`)
				return nil
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deleted backup %s.\n", args[0])
			return nil
		},
	}
	deleteCmd.Flags().BoolVar(&delYes, "yes", false, "Confirm permanent deletion of backup archive")
	deleteCmd.Flags().BoolVar(&delJSON, "json", false, "Output result as JSON")

	bkpCmd.AddCommand(listCmd, createCmd, verifyCmd, restoreCmd, deleteCmd)
	return bkpCmd
}
