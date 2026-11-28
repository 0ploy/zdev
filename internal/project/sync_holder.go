package project

// The sync container: what a service's Mutagen sessions connect to.
//
// Mutagen's docker:// transport needs a running container to write into a
// volume. That used to be the service's own container, which therefore had to
// start before its files were there and be held back by a wrapper until the
// initial sync was done. Now every synced service has a second, idle container
// from the same image that mounts only the service's sync volumes. zdev brings
// it up, syncs, and only then creates and starts the service, which finds its
// files in place whatever its entrypoint is. A service that crashes, restarts
// or is recreated no longer takes its sync sessions with it.
//
// It runs the service's image so the owner names of mutagen.user/group and the
// image's default user resolve as they do in the service.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/mutagen"
	"github.com/0ploy/zdev/internal/runtime"
)

const (
	// syncHolderLabel marks a sync container; its value is the service.
	syncHolderLabel = "zdev.sync-holder"

	// syncedLabel marks a service container created to start after its sync.
	// A synced service's container without it was created by a zdev whose
	// start waited inside the container for a signal nobody sends anymore.
	// `zdev start` recreates such a container anyway (its config hash
	// differs); `zdev restart <service>`, which reuses the container, refuses.
	syncedLabel      = "zdev.sync"
	syncedLabelValue = "holder"

	// legacySyncReadyFlag is what template entrypoints were documented to
	// wait on themselves. The sync is complete before a service starts now,
	// so zdev touches it right after every start of a synced service, as
	// root and best effort. Nothing in zdev reads it.
	legacySyncReadyFlag = "/.zdev-sync-ready"

	// syncHolderScript idles and exits at once on `docker stop`: PID 1
	// ignores signals it doesn't handle, and `sleep infinity` isn't portable
	// to older busybox. The list covers the stop signals images declare
	// (nginx and php-fpm QUIT, httpd WINCH), since the container inherits
	// its image's.
	syncHolderScript = "trap 'exit 0' TERM INT QUIT HUP WINCH USR1 USR2; while :; do sleep 3600 & wait $!; done"

	// initialSyncTimeout bounds the wait for the sync before services start.
	initialSyncTimeout = 60 * time.Second
)

// SyncHolderNameFor builds a service's sync container name without a loaded
// Project: sync.<service>.<project>.zdev.
func SyncHolderNameFor(service, projectName string) string {
	return "sync." + runtime.ScopedName(service, projectName)
}

// SyncHolderName returns the name of a service's sync container.
func (p *Project) SyncHolderName(service string) string {
	return SyncHolderNameFor(service, p.Config.Name)
}

// syncHolderNames lists the sync containers the current config calls for
// (none when Mutagen is disabled).
func (p *Project) syncHolderNames() []string {
	if !p.IsMutagenEnabled() {
		return nil
	}
	var names []string
	for service := range NewMutagenMounts(p.GetMutagenSyncMounts()) {
		names = append(names, p.SyncHolderName(service))
	}
	sort.Strings(names)
	return names
}

// syncHolderConfig is the sync container of one service: its image, idle, on
// no network, with the service's sync volumes at the service's paths.
func (p *Project) syncHolderConfig(service string, svc config.ServiceConfig, mounts []MutagenSyncMount) runtime.ContainerConfig {
	cfg := runtime.ContainerConfig{
		Name:        p.SyncHolderName(service),
		Image:       p.serviceImage(service, svc),
		NetworkName: "none",
		Entrypoint:  "sh",
		Command:     []string{"-c", syncHolderScript},
		Labels: map[string]string{
			"zdev.managed":  "true",
			"zdev.project":  p.Config.Name,
			syncHolderLabel: service,
		},
	}
	for _, mount := range mounts {
		cfg.Volumes = append(cfg.Volumes, runtime.VolumeMount{Source: mount.VolumeName, Target: mount.ContainerPath})
	}
	runtime.StampConfigHash(&cfg)
	return cfg
}

// ensureSyncHolder makes sure a service's sync container runs with the
// current image and mounts, recreating it when either changed.
func (p *Project) ensureSyncHolder(ctx context.Context, service string, mounts []MutagenSyncMount) error {
	svc := p.Config.Services[service]
	cfg := p.syncHolderConfig(service, svc, mounts)

	exists, err := p.Runtime.ContainerExists(ctx, cfg.Name)
	if err != nil {
		return err
	}
	if exists {
		labels, err := p.Runtime.GetContainerLabels(ctx, cfg.Name)
		if err != nil {
			return fmt.Errorf("reading labels for %s: %w", cfg.Name, err)
		}
		if labels[runtime.ConfigHashLabel] == cfg.Labels[runtime.ConfigHashLabel] {
			running, err := p.Runtime.IsContainerRunning(ctx, cfg.Name)
			if err != nil || running {
				return err
			}
			return p.Runtime.StartContainer(ctx, cfg.Name)
		}
	}

	// Before the old one goes: a failed build or pull keeps it.
	if err := p.ensureServiceImage(ctx, service, svc); err != nil {
		return err
	}
	if exists {
		if err := p.removeContainer(ctx, cfg.Name); err != nil {
			return err
		}
	}
	if _, err := p.Runtime.CreateContainer(ctx, cfg); err != nil {
		return err
	}
	if err := p.Runtime.StartContainer(ctx, cfg.Name); err != nil {
		return fmt.Errorf("%w (the sync container idles in the service's image and needs sh there; a directory listed in services.%s.mutagen.no_sync is mounted directly instead)", err, service)
	}
	return nil
}

// stopSyncHolders stops the project's running sync containers.
func (p *Project) stopSyncHolders(ctx context.Context) {
	for _, name := range p.syncHolderNames() {
		if running, err := p.Runtime.IsContainerRunning(ctx, name); err != nil || !running {
			continue
		}
		if err := p.Runtime.StopContainer(ctx, name); err != nil {
			fmt.Printf("Warning: could not stop sync container %s: %v\n", name, err)
		}
	}
}

// syncMounts brings the given mounts in sync before their services start:
// sync containers up, sessions created or resumed, the initial sync awaited
// and verified. It returns, per service, why that service must not be started
// - empty when every mount is usable. Safe with a nil daemon or no mounts.
//
// A service whose sync failed is not started: against an empty or stale
// directory it would exit, or worse, run. Leaving it down is the safe state,
// and a later `zdev start` picks up where this one stopped.
//
// For sessions freshly (re)created here, the synced tree is chowned to the
// configured owner/group after the flush. Mutagen's --default-*-beta flags
// only stamp NEW files, so files already in the volume would keep their
// previous owner and the service's process (www-data) still couldn't read
// them.
func (p *Project) syncMounts(ctx context.Context, m *mutagen.Mutagen, mounts []MutagenSyncMount) map[string]error {
	blocked := map[string]error{}
	if m == nil || len(mounts) == 0 {
		return blocked
	}
	byService := NewMutagenMounts(mounts)
	services := make([]string, 0, len(byService))
	for service := range byService {
		services = append(services, service)
	}
	sort.Strings(services)

	var ready []MutagenSyncMount
	for _, service := range services {
		if err := p.ensureSyncHolder(ctx, service, byService[service]); err != nil {
			blocked[service] = fmt.Errorf("sync container for %s: %w", service, err)
			continue
		}
		ready = append(ready, byService[service]...)
	}

	recreated, failed := p.startMutagenSessions(ctx, m, ready)
	var flushable []MutagenSyncMount
	for _, mount := range ready {
		if _, bad := failed[mount.SessionName]; !bad {
			flushable = append(flushable, mount)
		}
	}
	for session, reason := range p.waitForInitialSync(ctx, m, flushable, initialSyncTimeout) {
		failed[session] = reason
	}
	p.applyPostSyncOwnership(ctx, ready, recreated, failed)

	for _, service := range services {
		var stuck []string
		for _, mount := range byService[service] {
			if reason, bad := failed[mount.SessionName]; bad {
				stuck = append(stuck, fmt.Sprintf("%s (%s)", mount.ContainerPath, reason))
			}
		}
		if len(stuck) > 0 {
			blocked[service] = fmt.Errorf(
				"sync for %s did not complete at %s - the service is left as it is instead of starting against an empty directory; check 'zdev mutagen status'",
				service, strings.Join(stuck, ", "))
		}
	}
	return blocked
}

// blockedError joins the reasons of syncMounts in service order.
func blockedError(blocked map[string]error) error {
	if len(blocked) == 0 {
		return nil
	}
	services := make([]string, 0, len(blocked))
	for service := range blocked {
		services = append(services, service)
	}
	sort.Strings(services)
	msgs := make([]string, 0, len(services))
	for _, service := range services {
		msgs = append(msgs, blocked[service].Error())
	}
	return fmt.Errorf("Mutagen sync did not complete: %s", strings.Join(msgs, "; "))
}

// serviceSynced reports whether a service has directories synced by Mutagen.
func (p *Project) serviceSynced(name string) bool {
	return len(p.serviceMutagenMounts(name)) > 0
}

// legacyGated reports whether a synced service's container predates the sync
// container: its command waits for a signal that no longer comes.
func (p *Project) legacyGated(ctx context.Context, name string) bool {
	labels, err := p.Runtime.GetContainerLabels(ctx, p.ContainerName(name))
	return err == nil && labels[syncedLabel] != syncedLabelValue
}

// touchLegacySyncFlag raises the flag older template entrypoints wait on.
func (p *Project) touchLegacySyncFlag(ctx context.Context, name string) {
	if !p.serviceSynced(name) {
		return
	}
	_ = p.Runtime.Exec(ctx, p.ContainerName(name),
		[]string{"touch", legacySyncReadyFlag}, false, runtime.ExecOptions{User: "root"})
}
