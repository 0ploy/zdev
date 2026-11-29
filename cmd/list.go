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
	"github.com/0ploy/zdev/internal/runtime"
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
		states := loadContainerStates(ctx, runtime.NewDockerCLI())
		status := func(_, path string) string { return getProjectStatus(path, states) }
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

	states := loadContainerStates(ctx, runtime.NewDockerCLI())
	fmt.Printf("%-20s %-12s %s\n", "NAME", "STATUS", "PATH")
	fmt.Printf("%-20s %-12s %s\n", "----", "------", "----")

	for _, name := range names {
		entry := projects[name]
		status := getProjectStatus(entry.Path, states)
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
	// stopped, not created, not found (no loadable config at Path), or
	// unknown (the containers could not be listed).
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

// containerStates is which zdev containers exist and which run, from two
// listings for all projects at once: asking per service took two docker
// calls each, seconds for a machine with many projects.
type containerStates struct {
	exists, running map[string]bool
	err             error
}

func loadContainerStates(ctx context.Context, rt runtime.Runtime) containerStates {
	all, err := rt.ListContainers(ctx, "label=zdev.project")
	if err != nil {
		return containerStates{err: err}
	}
	running, err := rt.ListContainers(ctx, "status=running")
	if err != nil {
		return containerStates{err: err}
	}
	st := containerStates{exists: map[string]bool{}, running: map[string]bool{}}
	for _, n := range all {
		st.exists[n] = true
	}
	for _, n := range running {
		st.running[n] = true
	}
	return st
}

// getProjectStatus reports the project at path: running if any of its
// services runs, stopped if one exists, not created if none does, not found
// without a loadable config, unknown if the containers could not be listed.
func getProjectStatus(path string, st containerStates) string {
	proj, err := project.LoadFromDir(path)
	if err != nil {
		return "not found"
	}
	if st.err != nil {
		return "unknown"
	}
	created := false
	for service := range proj.Config.Services {
		name := proj.ContainerName(service)
		if st.running[name] {
			return "running"
		}
		created = created || st.exists[name]
	}
	if created {
		return "stopped"
	}
	return "not created"
}
