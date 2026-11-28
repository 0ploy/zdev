package cmd

// Agent releases on the host: Claude Code downloads and pi builds. A session
// runs what is here and waits only when nothing is; `zdev agent update` gets
// the newest release.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/0ploy/zdev/internal/agent"
	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/ui"
)

// runClaudeUpdate is `zdev agent update`: asks for the channel's release now
// and downloads it for every libc that already has a build on this engine,
// so the next session doesn't wait and doesn't start with an older version.
func runClaudeUpdate(ctx context.Context) error {
	gcfg, err := config.LoadGlobalConfig()
	if err != nil {
		return err
	}
	plain := ui.PlainMode(gcfg.Terminal.Plain)
	d := agent.NewDocker()
	channel := gcfg.Agent.Claude.Channel
	if channel == "" {
		channel = "stable"
	}
	rel, err := agent.ResolveClaude(ctx, filepath.Join(config.GetZdevHome(), "agent"), channel, 0)
	if err != nil {
		return err
	}
	arch, err := d.ServerArch(ctx)
	if err != nil {
		return err
	}
	var libcs []string
	for _, pair := range agent.InstalledClaudePlatforms(ctx, d) {
		if l, a, _ := strings.Cut(pair, " "); a == arch {
			libcs = append(libcs, l)
		}
	}
	if len(libcs) == 0 {
		fmt.Printf("Claude Code %s is the current %s release. Nothing downloaded yet: `zdev agent setup claude` gets it (in a project, for its image's C library).\n", rel.Version, channel)
		return nil
	}
	for _, libc := range libcs {
		if _, err := agent.EnsureClaude(ctx, d, rel, libc, arch, func(msg string) { ui.StatusStep(msg, plain) }); err != nil {
			return err
		}
	}
	fmt.Printf("Claude Code %s (%s) is ready; new sessions use it, running ones keep their version.\n", rel.Version, channel)
	return nil
}

// runPiUpdate is `zdev agent update [pi]`: asks for pi's newest release now
// and builds it for every architecture that already has a build on this
// engine. Named explicitly (`zdev agent update pi`), it builds for the
// engine's own architecture when nothing is built yet; without an agent
// named it leaves a machine that never used pi alone.
func runPiUpdate(ctx context.Context, explicit bool) error {
	gcfg, err := config.LoadGlobalConfig()
	if err != nil {
		return err
	}
	plain := ui.PlainMode(gcfg.Terminal.Plain)
	d := agent.NewDocker()
	agentDir := filepath.Join(config.GetZdevHome(), "agent")
	archs := agent.InstalledPiArchs(ctx, d)
	if len(archs) == 0 && !explicit {
		return nil
	}
	rel, err := agent.ResolvePi(ctx, agentDir, time.Duration(0))
	if err != nil {
		return err
	}
	if len(archs) == 0 {
		arch, err := d.ServerArch(ctx)
		if err != nil {
			return err
		}
		archs = []string{arch}
	}
	for _, arch := range archs {
		if !agent.PiBuilt(ctx, d, rel.Version, arch) {
			ui.StatusStep(fmt.Sprintf("Building pi %s for linux/%s (a few minutes)", rel.Version, arch), plain)
		}
		if err := buildPiLogged(ctx, d, agentDir, rel, arch, func() { fmt.Println("Waiting for the pi build that's already running...") }); err != nil {
			return err
		}
	}
	fmt.Printf("pi %s is ready; new sessions use it, running ones keep their version.\n", rel.Version)
	return nil
}

// chooseClaude picks the Claude build a session runs: the newest one here.
// The channel's release is checked at most once a day, and a newer one is
// only announced (`zdev agent update` gets it). Without a build for this
// libc, or of a pinned version, the session waits for the download.
func chooseClaude(ctx context.Context, d agent.Docker, agentDir, channel, libc, arch string, plain bool) (version, vol string, err error) {
	pinned := agent.IsPinnedClaude(channel)
	haveVersion, haveVol := "", ""
	if !pinned {
		haveVersion, haveVol = agent.InstalledClaude(ctx, d, libc, arch)
	}
	rel, err := agent.ResolveClaude(ctx, agentDir, channel, agent.ClaudeCheckEvery)
	if err != nil {
		if haveVol != "" {
			return haveVersion, haveVol, nil // offline: what's here
		}
		return "", "", err
	}
	if haveVol == "" {
		vol, err := agent.EnsureClaude(ctx, d, rel, libc, arch, func(msg string) { ui.StatusStep(msg, plain) })
		if err != nil {
			return "", "", err
		}
		return rel.Version, vol, nil
	}
	if agent.CompareVersions(rel.Version, haveVersion) > 0 {
		fmt.Println(ui.Color(fmt.Sprintf("Claude Code %s is out; this session runs %s. `zdev agent update` gets the new version.", rel.Version, haveVersion), "yellow", plain))
	}
	return haveVersion, haveVol, nil
}
