package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/project"
	"github.com/0ploy/zdev/internal/state"
	"github.com/0ploy/zdev/internal/ui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var statusRaw bool

var statusCmd = &cobra.Command{
	Use:     "status",
	Aliases: []string{"info"},
	Short:   "Show the project: URLs, services, volumes, shared services, notes",
	Long: `Show the current project: its URLs, the state of its services, volumes and
network, running agent sandboxes, the shared services it uses with their URLs,
its links and the notes from its config.

Works without Docker too (states then show as unknown), so a project's
config can be inspected when Docker isn't running.

'zdev info' is the same command.`,
	RunE: runStatus,
}

func init() {
	statusCmd.Flags().BoolVar(&statusRaw, "raw", false, "disable markdown rendering for the notes")
	rootCmd.AddCommand(statusCmd)
}

func runStatus(cmd *cobra.Command, args []string) error {
	ctx, cancel := commandContext(30 * time.Second)
	defer cancel()

	proj, err := project.Load()
	if err != nil {
		exitOnRefusal(err)
		return err
	}
	if err := requireDocker(ctx); err != nil {
		fmt.Println("Docker isn't running: this is the project's config, without the state of its containers.")
		fmt.Println()
	}
	if err := showProjectInfo(ctx, proj); err != nil {
		return err
	}
	if cfg, err := config.LoadGlobalConfig(); err == nil {
		hintStaleImagePins(cfg)
	}
	return nil
}

// showProjectInfo prints the project: what `zdev status` shows, and what
// start and restart print when they are done.
func showProjectInfo(ctx context.Context, proj *project.Project) error {
	cfg, _ := config.LoadGlobalConfig()
	plainMode := cfg != nil && ui.PlainMode(cfg.Terminal.Plain)
	globalDomain := config.DefaultDomain
	if cfg != nil && cfg.Domain != "" {
		globalDomain = cfg.Domain
	}
	protocol := schemeFor(cfg)

	// Project header
	fmt.Printf("Project: %s\n", proj.Config.Name)
	fmt.Printf("Path:    %s\n", proj.Dir)
	if proj.Config.Domain != "" {
		projectURL := fmt.Sprintf("%s://%s", protocol, proj.Config.Domain)
		hint := ui.HyperlinkKeyHint(plainMode)
		if hint != "" {
			hint = " " + hint
		}
		fmt.Printf("URL:     %s%s\n", ui.Hyperlink(projectURL, projectURL, plainMode), hint)
	}
	// Additional service-level custom domains
	for _, serviceName := range proj.ServiceNames() {
		svc := proj.Config.Services[serviceName]
		if svc.Routing != nil && svc.Routing.Domain != "" && svc.Routing.Domain != proj.Config.Domain {
			svcURL := fmt.Sprintf("%s://%s", protocol, svc.Routing.Domain)
			fmt.Printf("         %s\n", ui.Hyperlink(svcURL, svcURL, plainMode))
		}
	}
	fmt.Println()

	fmt.Println("Services:")
	for _, serviceName := range proj.ServiceNames() {
		status := proj.ContainerStatus(ctx, proj.ContainerName(serviceName))
		fmt.Printf("  %-15s %-12s %s\n", serviceName, ui.StatusColor(status, plainMode), proj.ServiceImage(serviceName))
	}
	fmt.Println()

	printSandboxes(ctx, proj, plainMode)
	printStaleFileMounts(ctx, proj, plainMode)
	printShadowedJustfiles(os.Stdout, shadowedJustfiles(proj), plainMode)

	if len(proj.NamedVolumes()) > 0 {
		fmt.Println("Volumes:")
		volumes, err := proj.Volumes(ctx)
		if err != nil {
			fmt.Printf("  Error loading volumes: %v\n", err)
		} else {
			for _, vol := range volumes {
				existsStr := "not created"
				if vol.Exists {
					existsStr = "created"
				}
				fmt.Printf("  %-15s %-12s %s\n", vol.Name, existsStr, vol.FullName)
			}
		}
		fmt.Println()
	}

	networkName := proj.NetworkName()
	networkExists, _ := proj.Runtime.NetworkExists(ctx, networkName)
	networkStatus := "not created"
	if networkExists {
		networkStatus = "created"
	}
	fmt.Printf("Network: %s (%s)\n", networkName, networkStatus)
	fmt.Println()

	printSharedServices(ctx, proj, cfg, protocol, globalDomain, plainMode)

	// Links
	if stateMgr, err := state.DefaultManager(); err == nil {
		if links, err := stateMgr.GetLinksForProject(proj.Config.Name); err == nil && len(links) > 0 {
			fmt.Println("Links:")
			linkNames := make([]string, 0, len(links))
			for linkName := range links {
				linkNames = append(linkNames, linkName)
			}
			sort.Strings(linkNames)
			for _, linkName := range linkNames {
				entry := links[linkName]
				// Show other members (not this project)
				var others []string
				for _, m := range entry.Members {
					if m.Project != proj.Config.Name {
						others = append(others, m.String())
					}
				}
				networkExists, _ := proj.Runtime.NetworkExists(ctx, entry.Network)
				netStatus := "active"
				if !networkExists {
					netStatus = "network missing"
				}
				if len(others) > 0 {
					fmt.Printf("  %-15s %-12s linked to: %s\n", linkName, ui.StatusColor(netStatus, plainMode), strings.Join(others, ", "))
				} else {
					fmt.Printf("  %-15s %s\n", linkName, ui.StatusColor(netStatus, plainMode))
				}
			}
			fmt.Println()
		}
	}

	// Notes (info: in the config)
	if proj.Config.Info != "" {
		fmt.Println("Notes:")
		// Markdown only for a terminal, and not in plain mode or with --raw.
		if statusRaw || plainMode || !term.IsTerminal(int(os.Stdout.Fd())) {
			fmt.Println(proj.Config.Info)
		} else {
			fmt.Print(ui.RenderMarkdown(proj.Config.Info, false))
		}
	}

	return nil
}

// printStaleFileMounts warns about single-file bind mounts whose host file was
// replaced since the container started. The container keeps the old, unlinked
// inode, so the file reads stale or missing there while looking perfectly fine
// on the host - a failure that is otherwise indistinguishable from a bug in
// the user's own code.
func printStaleFileMounts(ctx context.Context, proj *project.Project, plainMode bool) {
	stale := proj.StaleFileMounts(ctx)
	if len(stale) == 0 {
		return
	}

	// StatusColor only knows container states, so colour the note directly.
	note := "host file was replaced"
	if !plainMode && ui.SupportsColors() {
		note = ui.Color(note, "yellow", false)
	}

	fmt.Println("Stale file mounts:")
	for _, mount := range stale {
		fmt.Printf("  %-15s %-30s %s\n", mount.ServiceName, mount.ContainerPath, note)
	}
	fmt.Println()
	fmt.Println("  These containers hold a deleted copy of the file - the host version is")
	fmt.Println("  fine. Restart the affected services to reattach them.")
	fmt.Println()
}

// shadowedJustfiles returns the names of .zdev/commands/*.just files that a
// built-in command shadows: `zdev <name>` runs the built-in, so the file
// never runs and nothing else says so.
func shadowedJustfiles(proj *project.Project) []string {
	justfiles, err := proj.DiscoverJustfiles()
	if err != nil {
		return nil
	}
	var names []string
	for _, jf := range justfiles {
		if isBuiltinCommand(jf.Name) {
			names = append(names, jf.Name)
		}
	}
	return names
}

func printShadowedJustfiles(w io.Writer, names []string, plainMode bool) {
	if len(names) == 0 {
		return
	}
	note := "never runs"
	if !plainMode && ui.SupportsColors() {
		note = ui.Color(note, "yellow", false)
	}
	fmt.Fprintln(w, "Shadowed commands:")
	for _, name := range names {
		fmt.Fprintf(w, "  %-15s %s: `zdev %s` is a built-in\n", name+".just", note, name)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  Convert them with `zdev run --convert-just` and run them as `zdev run <name>`.")
	fmt.Fprintln(w)
}
