package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/0ploy/zdev/internal/agent"
	"github.com/0ploy/zdev/internal/project"
	"github.com/0ploy/zdev/internal/state"
	"github.com/spf13/cobra"
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List all registered projects",
	Long:  `Show all projects that have been started with zdev, along with their current status.`,
	RunE:  runList,
}

var listJSON bool

func init() {
	listCmd.Flags().BoolVar(&listJSON, "json", false, "Print projects, their agent sandboxes and links as JSON")
	rootCmd.AddCommand(listCmd)
}

func runList(cmd *cobra.Command, args []string) error {
	return withDocker(30*time.Second, runListImpl)
}

func runListImpl(ctx context.Context) error {
	stateMgr, err := state.DefaultManager()
	if err != nil {
		return fmt.Errorf("failed to load state: %w", err)
	}

	projects, err := stateMgr.ListProjects()
	if err != nil {
		return fmt.Errorf("failed to list projects: %w", err)
	}

	if listJSON {
		links, _ := stateMgr.ListLinks()
		// One docker call for every project's sandboxes. A failure leaves
		// them out, like an unknown status, instead of failing the list.
		boxes, _ := agent.Sandboxes(ctx, agent.NewDocker(), "")
		status := func(name, path string) string { return getProjectStatus(ctx, name, path) }
		return printListJSON(os.Stdout, buildListJSON(projects, links, boxes, status))
	}

	if len(projects) == 0 {
		fmt.Println("No projects registered. Start a project with 'zdev start' to register it.")
		return nil
	}

	// Sort projects by name for consistent output
	names := make([]string, 0, len(projects))
	for name := range projects {
		names = append(names, name)
	}
	sort.Strings(names)

	fmt.Printf("%-20s %-12s %s\n", "NAME", "STATUS", "PATH")
	fmt.Printf("%-20s %-12s %s\n", "----", "------", "----")

	for _, name := range names {
		entry := projects[name]
		status := getProjectStatus(ctx, name, entry.Path)
		fmt.Printf("%-20s %-12s %s\n", name, status, entry.Path)
	}

	// Show links if any exist
	links, err := stateMgr.ListLinks()
	if err == nil && len(links) > 0 {
		fmt.Println()
		fmt.Printf("%-20s %s\n", "LINK", "MEMBERS")
		fmt.Printf("%-20s %s\n", "----", "-------")
		linkNames := make([]string, 0, len(links))
		for name := range links {
			linkNames = append(linkNames, name)
		}
		sort.Strings(linkNames)
		for _, name := range linkNames {
			entry := links[name]
			memberStrs := make([]string, len(entry.Members))
			for i, m := range entry.Members {
				memberStrs[i] = m.String()
			}
			members := "(no members)"
			if len(memberStrs) > 0 {
				members = strings.Join(memberStrs, ", ")
			}
			fmt.Printf("%-20s %s\n", name, members)
		}
	}

	return nil
}

// listJSONOutput is the output of `zdev list --json`. The desktop app reads
// it, so once released it is a contract: add fields, never rename or remove
// them. Lists are always arrays (never null) and sorted by name.
type listJSONOutput struct {
	Projects []listJSONProject `json:"projects"`
	Links    []listJSONLink    `json:"links"`
}

type listJSONProject struct {
	Name string `json:"name"`
	Path string `json:"path"`
	// Status is what the table shows: running (at least one service runs),
	// stopped, not created, or not found (no loadable config at Path).
	Status string `json:"status"`
	// LastStarted is the last `zdev start` (RFC 3339), absent if unknown.
	LastStarted *time.Time        `json:"last_started,omitempty"`
	Sandboxes   []listJSONSandbox `json:"sandboxes"`
}

// listJSONSandbox is an agent sandbox (`zdev claude` / `zdev pi` session).
type listJSONSandbox struct {
	Name    string `json:"name"`    // container name
	Session string `json:"session"` // session ID
	Service string `json:"service"` // service whose image it runs
}

type listJSONLink struct {
	Name    string   `json:"name"`
	Members []string `json:"members"` // "project" or "project.service", as the table shows them
}

// buildListJSON assembles the JSON view from the state, the sandbox
// containers (agent.Sandboxes: name -> labels) and a status lookup.
func buildListJSON(projects map[string]state.ProjectEntry, links map[string]state.LinkEntry,
	boxes map[string]map[string]string, status func(name, path string) string) listJSONOutput {
	out := listJSONOutput{Projects: []listJSONProject{}, Links: []listJSONLink{}}

	byProject := map[string][]listJSONSandbox{}
	for name, labels := range boxes {
		p := labels[agent.LabelProject]
		byProject[p] = append(byProject[p], listJSONSandbox{
			Name: name, Session: labels[agent.LabelSession], Service: labels[agent.LabelService],
		})
	}

	for _, name := range slices.Sorted(maps.Keys(projects)) {
		entry := projects[name]
		p := listJSONProject{Name: name, Path: entry.Path, Status: status(name, entry.Path), Sandboxes: byProject[name]}
		if !entry.LastStarted.IsZero() {
			t := entry.LastStarted
			p.LastStarted = &t
		}
		if p.Sandboxes == nil {
			p.Sandboxes = []listJSONSandbox{}
		}
		sort.Slice(p.Sandboxes, func(i, j int) bool { return p.Sandboxes[i].Name < p.Sandboxes[j].Name })
		out.Projects = append(out.Projects, p)
	}

	for _, name := range slices.Sorted(maps.Keys(links)) {
		l := listJSONLink{Name: name, Members: []string{}}
		for _, m := range links[name].Members {
			l.Members = append(l.Members, m.String())
		}
		out.Links = append(out.Links, l)
	}
	return out
}

func printListJSON(w io.Writer, out listJSONOutput) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// getProjectStatus checks if any containers for the project are running
func getProjectStatus(ctx context.Context, name, path string) string {
	// Try to load project from its path
	proj, err := project.LoadFromDir(path)
	if err != nil {
		return "not found"
	}

	// Check if any service is running
	hasRunning := false
	hasStopped := false
	hasCreated := false

	for serviceName := range proj.Config.Services {
		containerName := proj.ContainerName(serviceName)

		exists, err := proj.Runtime.ContainerExists(ctx, containerName)
		if err != nil {
			continue
		}

		if !exists {
			continue
		}

		hasCreated = true

		running, err := proj.Runtime.IsContainerRunning(ctx, containerName)
		if err != nil {
			continue
		}

		if running {
			hasRunning = true
		} else {
			hasStopped = true
		}
	}

	if hasRunning {
		return "running"
	}
	if hasStopped {
		return "stopped"
	}
	if hasCreated {
		return "stopped"
	}
	return "not created"
}
