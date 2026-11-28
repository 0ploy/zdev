package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/project"
	runtimePkg "github.com/0ploy/zdev/internal/runtime"
	"github.com/0ploy/zdev/internal/secrets"
	"github.com/0ploy/zdev/internal/services"
	"github.com/0ploy/zdev/internal/state"
	"github.com/0ploy/zdev/internal/ui"
	"github.com/spf13/cobra"
)

// requireDocker checks that Docker is running and returns an error if not.
// Call this at the top of any command that needs Docker.
func requireDocker(ctx context.Context) error {
	docker := runtimePkg.NewDockerCLI()
	return docker.CheckAvailable(ctx)
}

// noTimeout tells withProject / withDocker to run without a deadline, for
// commands that hand the terminal to a user-driven process (`zdev exec app
// bash`, a `pnpm dev` recipe) which may legitimately run for hours.
const noTimeout time.Duration = 0

// commandContext returns a context bounded by timeout, or only cancelable
// when timeout is noTimeout.
func commandContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), timeout)
}

// withProject is the shared bootstrap for commands that need Docker + a
// loaded project. Creates a timeout context, checks Docker availability,
// loads the project from the current directory (or --config override), and
// calls fn. Any error from Docker check or project load is surfaced
// directly - callers don't need to re-wrap with context.
func withProject(timeout time.Duration, fn func(ctx context.Context, proj *project.Project) error) error {
	ctx, cancel := commandContext(timeout)
	defer cancel()

	if err := requireDocker(ctx); err != nil {
		return err
	}

	proj, err := project.Load()
	if err != nil {
		exitOnRefusal(err)
		return err
	}

	return fn(ctx, proj)
}

// withDocker is withProject without the project load, for commands that
// need Docker but operate on state or global resources only (list,
// services, cleanup, etc.).
func withDocker(timeout time.Duration, fn func(ctx context.Context) error) error {
	ctx, cancel := commandContext(timeout)
	defer cancel()

	if err := requireDocker(ctx); err != nil {
		return err
	}

	return fn(ctx)
}

// schemeFor returns the URL scheme zdev serves under: https when SSL is
// enabled in the global config, http otherwise (including nil config).
func schemeFor(cfg *config.GlobalConfig) string {
	if cfg != nil && cfg.SSL.Enabled {
		return "https"
	}
	return "http"
}

// sharedOpenTarget resolves a name `zdev open` takes besides a project's:
// a shared service with a web UI (router, mail, db, redis, logs) or docs,
// the docs page the router serves.
func sharedOpenTarget(name string) (service services.SharedServiceDef, subdomain string, ok bool) {
	for _, def := range services.AllSharedServices() {
		if !def.HasWebUI() {
			continue
		}
		if name == "docs" && def.ContainerName == services.RouterContainerName {
			return def, "docs.shared", true
		}
		if strings.ToLower(def.Name) == name {
			return def, def.Subdomain, true
		}
	}
	return services.SharedServiceDef{}, "", false
}

// sharedOpenTargets lists those names, for help and completion.
func sharedOpenTargets() []string {
	names := []string{"docs"}
	for _, def := range services.AllSharedServices() {
		if def.HasWebUI() {
			names = append(names, strings.ToLower(def.Name))
		}
	}
	return names
}

// openSharedService opens a shared service's web UI in the browser.
func openSharedService(name string) error {
	service, subdomain, ok := sharedOpenTarget(name)
	if !ok {
		return fmt.Errorf("unknown shared service %q (one of: %s)", name, strings.Join(sharedOpenTargets(), ", "))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := config.LoadGlobalConfig()
	if err != nil {
		return fmt.Errorf("failed to load global config: %w", err)
	}

	status, err := service.Status(ctx, services.NewManager(cfg))
	if err != nil {
		return err
	}
	if !status.Running {
		return fmt.Errorf("%s service is not running\n\nStart it with: zdev services start", strings.ToLower(service.Name))
	}

	url := fmt.Sprintf("%s://%s.%s", schemeFor(cfg), subdomain, cfg.Domain)
	fmt.Printf("Opening %s\n", ui.Hyperlink(url, url, ui.PlainMode(cfg.Terminal.Plain)))
	return openBrowser(url)
}

// volumeRemovalPrompt is the confirmation shown before destroying a
// project's volumes. Shared by `zdev down -v` and `zdev remove -v`.
func volumeRemovalPrompt(projectName string) string {
	return fmt.Sprintf("This will remove all containers, networks, and volumes for project %q.\nData stored in volumes will be permanently deleted. Continue? [y/N]: ", projectName)
}

// confirm prompts the user with a message and returns true if they answer y/yes.
func confirm(msg string) bool {
	fmt.Print(msg)
	reader := bufio.NewReader(os.Stdin)
	response, err := reader.ReadString('\n')
	if err != nil {
		fmt.Printf("failed to read response: %v\n", err)
		return false
	}
	response = strings.TrimSpace(strings.ToLower(response))
	return response == "y" || response == "yes"
}

// completeProjectNames provides shell completion for registered project names.
func completeProjectNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	stateMgr, err := state.DefaultManager()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	projects, err := stateMgr.ListProjects()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	var names []string
	for name := range projects {
		names = append(names, name)
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}

// openBrowser opens the given URL in the default browser. Never for a
// request from an agent sandbox: that browser is the developer's.
func openBrowser(url string) error {
	if _, ok := project.AgentRequest(); ok {
		return fmt.Errorf("zdev doesn't open a browser on the developer's machine for an agent sandbox; the URL is %s", url)
	}
	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	default:
		return fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}

	return cmd.Start()
}

// hintStaleImagePins prints the notice for shared-service images an older
// zdev froze in global-config.yaml (see config.StaleImagePins).
func hintStaleImagePins(cfg *config.GlobalConfig) {
	if cfg == nil {
		return
	}
	if hint := cfg.StaleImagePinsHint(); hint != "" {
		fmt.Println()
		fmt.Print(hint)
	}
}

// warnOutdatedOpCLI warns before anything fails when the project pulls
// secrets from 1Password and the local op can't read Environments. Secrets
// resolve only when a container is created, so without this check an op too
// old for them would surface days later, at the next recreate.
func warnOutdatedOpCLI(ctx context.Context, proj *project.Project) {
	if _, agentRequest := project.AgentRequest(); agentRequest || !proj.UsesSecrets() {
		return
	}
	if err := secrets.CheckCLI(ctx); err != nil {
		fmt.Printf("Warning: %v\n\n", err)
	}
}
