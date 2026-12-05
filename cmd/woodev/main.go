package main

import (
	"fmt"
	"os"
	"runtime"

	"github.com/accnet/woodev/internal/core"
	webassets "github.com/accnet/woodev/web"
	"github.com/spf13/cobra"
)

var (
	version = "0.1.0-dev"
	commit  = "dev"
	date    = "unknown"
)

func main() {
	var workspaceFlag string

	rootCmd := &cobra.Command{
		Use:   "woodev",
		Short: "WooDev — Local WordPress/WooCommerce Shared LEMP Development Panel",
		SilenceUsage: true,
	}
	rootCmd.PersistentFlags().StringVar(&workspaceFlag, "workspace", "", "Override WooDev workspace directory (default ~/WooDev or $WOODEV_WORKSPACE)")

	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Print WooDev version and build metadata",
		Run: func(cmd *cobra.Command, args []string) {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "woodev %s (commit=%s built=%s go=%s %s/%s assets=%s)\n",
				version, commit, date, runtime.Version(), runtime.GOOS, runtime.GOARCH, webassets.AssetsHash()[:12])
		},
	}

	rootCmd.AddCommand(versionCmd)

	if err := rootCmd.Execute(); err != nil {
		os.Exit(core.CLIExitCode(err))
	}
}
