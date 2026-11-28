//go:build integration

package project

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	dockerRuntime "github.com/0ploy/zdev/internal/runtime"
)

// loadMultiMountFixture loads the fixture whose single service declares two
// directory binds, and leaves the project torn down after the test.
func loadMultiMountFixture(t *testing.T, ctx context.Context) *Project {
	t.Helper()

	projectDir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "projects", "mutagen-multi"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}

	proj, err := LoadFromDir(projectDir)
	if err != nil {
		t.Fatalf("LoadFromDir failed: %v", err)
	}
	if !proj.IsMutagenEnabled() {
		t.Skip("Mutagen is not enabled for this project")
	}

	// Clear anything a previous run left behind, and tear down with a fresh
	// context so cleanup isn't aborted by the test's own cancellation.
	_ = proj.Down(ctx, true)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = proj.Down(cleanupCtx, true)
	})

	return proj
}

// containerVolumeMounts maps each mount destination in a running container to
// the name of the Docker volume behind it. Bind mounts map to "".
func containerVolumeMounts(t *testing.T, ctx context.Context, containerName string) map[string]string {
	t.Helper()

	cmd := exec.CommandContext(ctx, "docker", "inspect", containerName,
		"--format", `{{range .Mounts}}{{.Destination}} {{.Name}}{{"\n"}}{{end}}`)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("docker inspect %s: %v", containerName, err)
	}

	mounts := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) == 1 {
			mounts[fields[0]] = ""
			continue
		}
		mounts[fields[0]] = fields[1]
	}
	return mounts
}

// TestProject_MultiMountGivesEachBindItsOwnVolumeAndSession is the end-to-end
// regression test for the reported defect. With one sync volume and one
// session name per SERVICE, a service with two directory binds ended up with
// the session on one bind and the volume on the other: the volume was created
// and mounted but never filled by anything, and the bind that did have a
// session was a raw bind of the host directory syncing against itself.
func TestProject_MultiMountGivesEachBindItsOwnVolumeAndSession(t *testing.T) {
	mutagenPath := skipIfMutagenNotAvailable(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	proj := loadMultiMountFixture(t, ctx)
	docker := dockerRuntime.NewDockerCLI()
	containerName := proj.ContainerName("app")

	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// The service command needs content from BOTH binds, so a container that
	// is still running proves the gate opened only after both were filled.
	running, err := docker.IsContainerRunning(ctx, containerName)
	if err != nil {
		t.Fatalf("IsContainerRunning failed: %v", err)
	}
	if !running {
		logs, _ := exec.CommandContext(ctx, "docker", "logs", containerName).CombinedOutput()
		t.Fatalf("container exited instead of starting against synced content; logs: %s", logs)
	}

	mounts := proj.GetMutagenSyncMounts()
	if len(mounts) != 2 {
		t.Fatalf("got %d sync mounts, want 2 (one per directory bind)", len(mounts))
	}

	volumeMounts := containerVolumeMounts(t, ctx, containerName)
	seenVolumes := make(map[string]string)

	for _, mount := range mounts {
		// Each declared mount must have its own session...
		check := exec.CommandContext(ctx, mutagenPath, "sync", "list", mount.SessionName)
		if output, err := check.CombinedOutput(); err != nil {
			t.Errorf("no Mutagen session %s for mount %s: %v (%s)",
				mount.SessionName, mount.ContainerPath, err, output)
		}

		// ...and the sync volume has to be mounted at that same path, or the
		// session is filling a volume nothing reads.
		got := volumeMounts[mount.ContainerPath]
		if got != mount.VolumeName {
			t.Errorf("container path %s is backed by %q, want the sync volume %q",
				mount.ContainerPath, got, mount.VolumeName)
		}
		if prev, dup := seenVolumes[got]; dup {
			t.Errorf("volume %s backs both %s and %s", got, prev, mount.ContainerPath)
		}
		seenVolumes[got] = mount.ContainerPath
	}

	// Both host directories must actually be readable inside the container.
	for path, want := range map[string]string{
		"/app/marker":         "src marker",
		"/opt/etc/app/marker": "etc marker",
	} {
		out, err := exec.CommandContext(ctx, "docker", "exec", containerName, "cat", path).CombinedOutput()
		if err != nil {
			t.Errorf("reading %s in container: %v (%s)", path, err, out)
			continue
		}
		if strings.TrimSpace(string(out)) != want {
			t.Errorf("%s = %q, want %q", path, strings.TrimSpace(string(out)), want)
		}
	}
}

// TestProject_SyncContainerCarriesTheSync pins what the sync container buys.
// The service starts with its own command, no wait in front of it: the
// fixture's command exits when either mount is empty at that moment, so a
// running service proves the files were there first. And the sync belongs to
// the sync container, so a service removed behind zdev's back comes back to a
// directory that kept up with the host meanwhile.
func TestProject_SyncContainerCarriesTheSync(t *testing.T) {
	_ = skipIfMutagenNotAvailable(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	proj := loadMultiMountFixture(t, ctx)
	docker := dockerRuntime.NewDockerCLI()
	containerName := proj.ContainerName("app")
	holderName := proj.SyncHolderName("app")

	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	requireRunning := func(name string) {
		t.Helper()
		running, err := docker.IsContainerRunning(ctx, name)
		if err != nil {
			t.Fatalf("IsContainerRunning(%s) failed: %v", name, err)
		}
		if !running {
			logs, _ := exec.CommandContext(ctx, "docker", "logs", name).CombinedOutput()
			t.Fatalf("%s is not running; logs: %s", name, logs)
		}
	}
	requireRunning(holderName)
	requireRunning(containerName)

	cmdline, err := exec.CommandContext(ctx, "docker", "inspect", containerName,
		"--format", "{{json .Config.Entrypoint}} {{json .Config.Cmd}}").Output()
	if err != nil {
		t.Fatalf("docker inspect: %v", err)
	}
	if strings.Contains(string(cmdline), "sync-ready") {
		t.Errorf("the service still waits for the sync inside the container: %s", cmdline)
	}

	// The sync container mounts the same volumes at the same paths.
	serviceMounts := containerVolumeMounts(t, ctx, containerName)
	holderMounts := containerVolumeMounts(t, ctx, holderName)
	for _, path := range []string{"/app", "/opt/etc/app"} {
		if holderMounts[path] == "" || holderMounts[path] != serviceMounts[path] {
			t.Errorf("%s: sync container has volume %q, service has %q", path, holderMounts[path], serviceMounts[path])
		}
	}

	// Remove the service behind zdev's back and change the host meanwhile.
	if out, err := exec.CommandContext(ctx, "docker", "rm", "-f", containerName).CombinedOutput(); err != nil {
		t.Fatalf("docker rm: %v (%s)", err, out)
	}
	added := filepath.Join(proj.Dir, "src", "added-while-down")
	if err := os.WriteFile(added, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(added) })

	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start after removing the service failed: %v", err)
	}
	requireRunning(containerName)
	if !containerFileExists(ctx, containerName, "/app/added-while-down") {
		t.Error("the recreated service does not see a file added while it was gone")
	}

	// A sync container lost the same way is replaced, and its sessions
	// reconnect to the new one.
	if out, err := exec.CommandContext(ctx, "docker", "rm", "-f", holderName).CombinedOutput(); err != nil {
		t.Fatalf("docker rm: %v (%s)", err, out)
	}
	second := filepath.Join(proj.Dir, "src", "added-without-sync-container")
	if err := os.WriteFile(second, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(second) })
	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start after removing the sync container failed: %v", err)
	}
	requireRunning(holderName)
	if !containerFileExists(ctx, containerName, "/app/added-without-sync-container") {
		t.Error("the sync did not resume against the replaced sync container")
	}

	// Stop takes the sync container down with the project, start brings both back.
	if err := proj.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if running, _ := docker.IsContainerRunning(ctx, holderName); running {
		t.Error("the sync container kept running after zdev stop")
	}
	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start after stop failed: %v", err)
	}
	requireRunning(holderName)
	requireRunning(containerName)

	// And down leaves nothing of it behind.
	if err := proj.Down(ctx, true); err != nil {
		t.Fatalf("Down failed: %v", err)
	}
	if exists, _ := docker.ContainerExists(ctx, holderName); exists {
		t.Error("the sync container survived zdev down")
	}
}

func containerFileExists(ctx context.Context, containerName, path string) bool {
	return exec.CommandContext(ctx, "docker", "exec", containerName, "test", "-f", path).Run() == nil
}

// TestProject_StartRecoversContainerPinnedToRemovedNetwork covers a failure
// that is easy to walk into and impossible to read: a project network removed
// while its containers are merely stopped (a cleanup, a prune, another
// project's teardown) leaves those containers pinned to a network ID that no
// longer exists. Docker then refuses to start them, naming only that ID, and
// `zdev start` could never fix it because it reused the existing container.
func TestProject_StartRecoversContainerPinnedToRemovedNetwork(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	projectDir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "projects", "minimal"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	proj, err := LoadFromDir(projectDir)
	if err != nil {
		t.Fatalf("LoadFromDir failed: %v", err)
	}

	_ = proj.Down(ctx, true)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cleanupCancel()
		_ = proj.Down(cleanupCtx, true)
	})

	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Stop the containers, then pull the network out from under them. Docker
	// allows this precisely because no container is running.
	if err := proj.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	networkName := proj.NetworkName()
	// The shared services keep endpoints on the project network; detach them
	// the way a teardown would, so the network can actually be removed.
	detachSharedEndpoints(t, ctx, networkName)
	if out, err := exec.CommandContext(ctx, "docker", "network", "rm", networkName).CombinedOutput(); err != nil {
		t.Fatalf("docker network rm %s: %v (%s)", networkName, err, out)
	}

	// Plain docker cannot recover from this - confirm the trap is real before
	// asserting that zdev gets out of it.
	if out, err := exec.CommandContext(ctx, "docker", "network", "create", networkName).CombinedOutput(); err != nil {
		t.Fatalf("docker network create: %v (%s)", err, out)
	}
	containerName := proj.ContainerName("app")
	if out, err := exec.CommandContext(ctx, "docker", "start", containerName).CombinedOutput(); err == nil {
		t.Fatalf("expected a plain docker start to fail on the stale network, but it worked: %s", out)
	}

	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start did not recover the container: %v", err)
	}

	running, err := dockerRuntime.NewDockerCLI().IsContainerRunning(ctx, containerName)
	if err != nil {
		t.Fatalf("IsContainerRunning failed: %v", err)
	}
	if !running {
		t.Error("container is not running after recovery")
	}
}

// detachSharedEndpoints disconnects every container still attached to a
// network so it can be removed.
func detachSharedEndpoints(t *testing.T, ctx context.Context, networkName string) {
	t.Helper()

	out, err := exec.CommandContext(ctx, "docker", "network", "inspect", networkName,
		"--format", `{{range .Containers}}{{.Name}} {{end}}`).Output()
	if err != nil {
		return
	}
	for _, name := range strings.Fields(string(out)) {
		_ = exec.CommandContext(ctx, "docker", "network", "disconnect", "-f", networkName, name).Run()
	}
}

// TestProject_NoSyncKeepsABindNative pins the escape hatch from sync:
// no_sync has to keep the mount native end to end.
func TestProject_NoSyncKeepsABindNative(t *testing.T) {
	_ = skipIfMutagenNotAvailable(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	projectDir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "projects", "mutagen-nosync"))
	if err != nil {
		t.Fatalf("failed to get absolute path: %v", err)
	}
	proj, err := LoadFromDir(projectDir)
	if err != nil {
		t.Fatalf("LoadFromDir failed: %v", err)
	}
	if !proj.IsMutagenEnabled() {
		t.Skip("Mutagen is not enabled for this project")
	}

	_ = proj.Down(ctx, true)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cleanupCancel()
		_ = proj.Down(cleanupCtx, true)
	})

	if err := proj.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	mounts := proj.GetMutagenSyncMounts()
	if len(mounts) != 1 || mounts[0].ContainerPath != "/app" {
		t.Fatalf("sync mounts = %v, want only /app", mounts)
	}

	containerName := proj.ContainerName("app")
	types := containerMountTypes(t, ctx, containerName)
	if got := types["/docker-entrypoint-initdb.d"]; got != "bind" {
		t.Errorf("/docker-entrypoint-initdb.d is a %q mount, want a native bind", got)
	}
	if got := types["/app"]; got != "volume" {
		t.Errorf("/app is a %q mount, want the sync volume", got)
	}

	// Both are readable; no_sync changes the mechanism, not the content.
	for path, want := range map[string]string{
		"/docker-entrypoint-initdb.d/01-schema.sql": "01-schema",
		"/app/marker": "src marker",
	} {
		out, err := exec.CommandContext(ctx, "docker", "exec", containerName, "cat", path).CombinedOutput()
		if err != nil {
			t.Errorf("reading %s: %v (%s)", path, err, out)
			continue
		}
		if strings.TrimSpace(string(out)) != want {
			t.Errorf("%s = %q, want %q", path, strings.TrimSpace(string(out)), want)
		}
	}
}

// containerMountTypes maps each mount destination to its Docker mount type.
func containerMountTypes(t *testing.T, ctx context.Context, containerName string) map[string]string {
	t.Helper()

	cmd := exec.CommandContext(ctx, "docker", "inspect", containerName,
		"--format", `{{range .Mounts}}{{.Destination}} {{.Type}}{{"\n"}}{{end}}`)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("docker inspect %s: %v", containerName, err)
	}

	types := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			types[fields[0]] = fields[1]
		}
	}
	return types
}
