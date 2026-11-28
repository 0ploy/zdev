package cmd

import (
	"fmt"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/project"
	"github.com/0ploy/zdev/internal/state"
	"github.com/0ploy/zdev/internal/ui"
	"github.com/spf13/cobra"
)

var openCmd = &cobra.Command{
	Use:   "open [project|docs|router|mail|db|redis|logs]",
	Short: "Open the project, or a shared service's UI, in the browser",
	Long: `Open a URL in the default browser.

  zdev open            the current project (based on the working directory)
  zdev open my-app     another registered project
  zdev open mail       Mailpit, which catches the mail projects send
  zdev open db         Adminer, the database UI
  zdev open redis      Redis Insight
  zdev open logs       Dozzle, the log viewer
  zdev open router     the Traefik dashboard
  zdev open docs       the zdev docs page with links to all of these

A shared service's name wins over a project of the same name.`,
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: completeOpenTargets,
	RunE:              runOpen,
}

func init() {
	rootCmd.AddCommand(openCmd)

	// The former commands of their own, for one more release.
	for _, name := range []string{"mail", "db", "redis", "docs"} {
		name := name
		rootCmd.AddCommand(&cobra.Command{
			Use:        name,
			Short:      "Open a shared service's UI (use: zdev open " + name + ")",
			Hidden:     true,
			Deprecated: "use 'zdev open " + name + "'",
			Args:       cobra.NoArgs,
			RunE:       func(*cobra.Command, []string) error { return openSharedService(name) },
		})
	}
}

// completeOpenTargets completes registered projects and shared services.
func completeOpenTargets(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	names, directive := completeProjectNames(cmd, args, toComplete)
	if len(args) == 0 {
		names = append(names, sharedOpenTargets()...)
	}
	return names, directive
}

func runOpen(cmd *cobra.Command, args []string) error {
	if len(args) == 1 {
		if _, _, ok := sharedOpenTarget(args[0]); ok {
			return openSharedService(args[0])
		}
	}
	domain, err := resolveOpenDomain(args)
	if err != nil {
		return err
	}
	if domain == "" {
		return fmt.Errorf("project has no domain configured")
	}

	gcfg, err := config.LoadGlobalConfig()
	if err != nil {
		return fmt.Errorf("failed to load global config: %w", err)
	}

	url := fmt.Sprintf("%s://%s", schemeFor(gcfg), domain)

	plainMode := false
	if gcfg != nil {
		plainMode = ui.PlainMode(gcfg.Terminal.Plain)
	}
	fmt.Printf("Opening %s\n", ui.Hyperlink(url, url, plainMode))

	return openBrowser(url)
}

func resolveOpenDomain(args []string) (string, error) {
	if len(args) == 0 {
		proj, err := project.Load()
		if err != nil {
			return "", err
		}
		return proj.Config.Domain, nil
	}

	stateMgr, err := state.DefaultManager()
	if err != nil {
		return "", fmt.Errorf("failed to load state: %w", err)
	}
	entry, err := stateMgr.GetProject(args[0])
	if err != nil {
		return "", fmt.Errorf("failed to get project: %w", err)
	}
	if entry == nil {
		return "", fmt.Errorf("project %q not found in registry", args[0])
	}
	proj, err := project.LoadFromDir(entry.Path)
	if err != nil {
		return "", fmt.Errorf("failed to load project from %s: %w", entry.Path, err)
	}
	return proj.Config.Domain, nil
}
