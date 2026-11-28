package cmd

import (
	"context"
	"sort"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/project"
	"github.com/0ploy/zdev/internal/state"
)

// updateDocsWithProjects updates the docs page with current project information
// This should be called after any project state change (start, stop, down)
func updateDocsWithProjects(ctx context.Context) {
	cfg, err := config.LoadGlobalConfig()
	if err != nil {
		return
	}

	stateMgr, err := state.DefaultManager()
	if err != nil {
		return
	}

	projects, err := stateMgr.ListProjects()
	if err != nil {
		return
	}

	var projectInfos []config.ProjectInfo

	names := make([]string, 0, len(projects))
	for name := range projects {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		entry := projects[name]

		proj, err := project.LoadFromDir(entry.Path)
		if err != nil {
			continue
		}

		running := isProjectRunning(ctx, proj)

		projectInfos = append(projectInfos, config.ProjectInfo{
			Name:    name,
			Domain:  proj.Config.Domain,
			Path:    entry.Path,
			Running: running,
		})
	}

	_ = config.UpdateDocsProjects(cfg.Domain, cfg.SSL.Enabled, projectInfos)
}

// isProjectRunning checks if any container for the project is running
func isProjectRunning(ctx context.Context, proj *project.Project) bool {
	for serviceName := range proj.Config.Services {
		containerName := proj.ContainerName(serviceName)
		running, err := proj.Runtime.IsContainerRunning(ctx, containerName)
		if err == nil && running {
			return true
		}
	}
	return false
}
