package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/project"
	"github.com/0ploy/zdev/internal/ui"
	"github.com/spf13/cobra"
)

var (
	startQuiet          bool
	startBuild          bool
	startNoBuild        bool
	startRefreshSecrets bool
)

var startCmd = &cobra.Command{
	Use:     "start [service]",
	Aliases: []string{"update"},
	Short:   "Start the project, or apply config changes to a running one",
	Long: `Bring the project in line with its config and start it.

Run it to start a project and again after every change to the config: it
creates what is missing, recreates the services whose config changed, starts
what is stopped and removes the containers of services no longer in the
config. Running services whose config is unchanged are left alone.

A service is recreated when its image, environment, volumes, command,
working directory, routing, labels or ports changed, or the Dockerfile of a
dockerfile: image. A recreated container starts from its image again:
anything written outside its volumes is gone.

Changed 1Password secrets (op-env: attachments and op-env:// references)
are NOT detected automatically - pass --refresh-secrets to check
1Password and recreate only the services whose secret values changed.

With a service name, only that service is created, recreated or started
(project-wide setup like network and volumes still runs idempotently).

'zdev update' is the same command.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runStart,
}

func init() {
	startCmd.Flags().BoolVarP(&startQuiet, "quiet", "q", false, "Skip project info display after start")
	startCmd.Flags().BoolVar(&startBuild, "build", false, "Force rebuilding images for services with a dockerfile: config")
	startCmd.Flags().BoolVar(&startNoBuild, "no-build", false, "Never build images; fail if a dockerfile: image is missing")
	startCmd.Flags().BoolVar(&startRefreshSecrets, "refresh-secrets", false, "Re-resolve 1Password secrets and recreate services whose values changed")
	startCmd.MarkFlagsMutuallyExclusive("build", "no-build")
	rootCmd.AddCommand(startCmd)
}

func runStart(cmd *cobra.Command, args []string) error {
	// Check if first-run setup is needed (before we touch Docker)
	if _, err := RunSystemcheckIfNeeded(); err != nil {
		return err
	}

	return withProject(5*time.Minute, func(ctx context.Context, proj *project.Project) error {
		proj.BuildMode = project.BuildModeFromFlags(startBuild, startNoBuild)
		proj.RefreshSecrets = startRefreshSecrets
		return runStartImpl(ctx, proj, args)
	})
}

func runStartImpl(ctx context.Context, proj *project.Project, args []string) error {
	plainMode := false
	gcfg, err := config.LoadGlobalConfig()
	if err == nil && gcfg != nil {
		plainMode = ui.PlainMode(gcfg.Terminal.Plain)
		// If the local DNS fallback is enabled, make sure its container is
		// up before we verify resolution - system DNS resolves through it.
		ensureDNSFallbackRunning(ctx, gcfg)
	}

	// Verify domain DNS resolves to 127.0.0.1
	if _, err := config.VerifyDomainDNS(proj.Config.Domain); err != nil {
		return fmt.Errorf("DNS verification failed: %w", err)
	}

	agentGate(proj)
	warnOutdatedOpCLI(ctx, proj)
	if len(args) == 1 {
		service := args[0]
		ui.StatusStep(fmt.Sprintf("Starting service %s", service), plainMode)
		if err := proj.StartService(ctx, service); err != nil {
			return err
		}
		recordAgentBaseline(ctx, proj)
		return nil
	}

	ui.StatusStep(fmt.Sprintf("Starting project %s", proj.Config.Name), plainMode)

	if err := proj.Start(ctx); err != nil {
		return err
	}
	recordAgentBaseline(ctx, proj)

	updateDocsWithProjects(ctx)

	if startQuiet {
		return nil
	}

	fmt.Println()
	fmt.Println("Project Info:")
	fmt.Println()
	if err := showProjectInfo(ctx, proj); err != nil {
		return err
	}

	_, agentRequest := project.AgentRequest()
	if !agentRequest {
		hintStaleImagePins(gcfg)
	}

	if proj.Config.AutoOpenAtStart && !agentRequest {
		if globalCfg, err := config.LoadGlobalConfig(); err == nil {
			url := fmt.Sprintf("%s://%s", schemeFor(globalCfg), proj.Config.Domain)
			fmt.Printf("\nOpening %s\n", url)
			_ = openBrowser(url)
		}
	}
	return nil
}
