package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/runtime"
	"github.com/0ploy/zdev/internal/secrets"
)

// newSyncTestProject builds a project whose service declares the given volume
// entries, creating every relative directory source on disk so the mount
// discovery (which stats the host path) sees them as directories.
func newSyncTestProject(t *testing.T, mock *runtime.MockRuntime, dirs []string, volumes []string) *Project {
	t.Helper()

	tmpDir := t.TempDir()
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(tmpDir, dir), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	return &Project{
		Dir: tmpDir,
		Config: &config.ProjectConfig{
			Name: "shop",
			Services: map[string]config.ServiceConfig{
				"app": {
					Image:   "alpine:latest",
					Command: "sleep infinity",
					Volumes: volumes,
				},
			},
		},
		Runtime: mock,
		Secrets: &secrets.Mock{},
	}
}

// TestGetMutagenSyncMounts_SingleBindKeepsLegacyNames pins the compatibility
// half of the naming rule: a service with one directory bind must keep the
// names it had before sync became per-mount, so upgrading doesn't strand its
// sync volume (and everything at an ignored path inside it) behind a new name.
func TestGetMutagenSyncMounts_SingleBindKeepsLegacyNames(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock,
		[]string{"src"},
		[]string{"./src:/app", "db_data:/var/lib/data"})

	mounts := p.GetMutagenSyncMounts()
	if len(mounts) != 1 {
		t.Fatalf("got %d mounts, want 1", len(mounts))
	}
	if got, want := mounts[0].VolumeName, "sync.app.shop.zdev"; got != want {
		t.Errorf("VolumeName = %q, want %q", got, want)
	}
	if got, want := mounts[0].SessionName, "zdev-shop-app"; got != want {
		t.Errorf("SessionName = %q, want %q", got, want)
	}
}

// TestGetMutagenSyncMounts_MultipleBindsGetOwnNames is the regression test for
// the reported defect: a service with two directory binds used to produce two
// mounts sharing one session name and one volume name. The shared session name
// made the second mount's session silently skipped (the existence check found
// its sibling), and the shared volume name meant only one bind could be backed
// by the sync volume while the other degraded to a raw bind mount.
func TestGetMutagenSyncMounts_MultipleBindsGetOwnNames(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock,
		[]string{"src", "etc/app"},
		[]string{"./etc/app:/opt/etc/app", "./src:/app"})

	mounts := p.GetMutagenSyncMounts()
	if len(mounts) != 2 {
		t.Fatalf("got %d mounts, want 2", len(mounts))
	}

	byPath := make(map[string]MutagenSyncMount, len(mounts))
	for _, mount := range mounts {
		byPath[mount.ContainerPath] = mount
	}

	app, ok := byPath["/app"]
	if !ok {
		t.Fatal("no sync mount produced for /app")
	}
	etc, ok := byPath["/opt/etc/app"]
	if !ok {
		t.Fatal("no sync mount produced for /opt/etc/app")
	}

	if app.SessionName == etc.SessionName {
		t.Errorf("both mounts share session name %q - the second one would never be created", app.SessionName)
	}
	if app.VolumeName == etc.VolumeName {
		t.Errorf("both mounts share volume name %q - only one bind could be backed by it", app.VolumeName)
	}
	if got, want := app.VolumeName, "sync.app-app.shop.zdev"; got != want {
		t.Errorf("/app VolumeName = %q, want %q", got, want)
	}
	if got, want := app.SessionName, "zdev-shop-app-app"; got != want {
		t.Errorf("/app SessionName = %q, want %q", got, want)
	}
	if got, want := etc.VolumeName, "sync.app-opt-etc-app.shop.zdev"; got != want {
		t.Errorf("/opt/etc/app VolumeName = %q, want %q", got, want)
	}
}

// TestTransformVolumesForMutagen_EveryDirBindGetsItsOwnVolume pins the other
// half of the defect: the container config used to look the sync mount up by
// service name alone, so whichever mount happened to be last won the volume and
// every other directory bind fell through to a raw bind of the host directory.
func TestTransformVolumesForMutagen_EveryDirBindGetsItsOwnVolume(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock,
		[]string{"src", "etc/app"},
		[]string{"./etc/app:/opt/etc/app", "./src:/app"})

	volumes := []string{"./etc/app:/opt/etc/app", "./src:/app"}
	result := p.transformVolumesForMutagen("app", volumes, NewMutagenMounts(p.GetMutagenSyncMounts()))

	if len(result) != 2 {
		t.Fatalf("got %d volumes, want 2", len(result))
	}
	for _, vol := range result {
		if !strings.HasPrefix(vol.Source, "sync.") {
			t.Errorf("mount at %s uses source %q - it degraded to a raw bind mount", vol.Target, vol.Source)
		}
	}
	if result[0].Source == result[1].Source {
		t.Errorf("both mounts got the same volume %q", result[0].Source)
	}
}

// TestValidateMountNames_DetectsCollision covers the paths that slug to the
// same token. Letting them through would silently reintroduce the shared-name
// bug for those two mounts.
func TestValidateMountNames_DetectsCollision(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock,
		[]string{"one", "two"},
		[]string{"./one:/app/x", "./two:/app-x"})

	mounts := p.GetMutagenSyncMounts()
	if len(mounts) != 2 {
		t.Fatalf("got %d mounts, want 2", len(mounts))
	}
	err := validateMountNames(mounts)
	if err == nil {
		t.Fatal("expected a collision error for /app/x and /app-x")
	}
	if !strings.Contains(err.Error(), "/app/x") || !strings.Contains(err.Error(), "/app-x") {
		t.Errorf("error should name both mount paths, got: %v", err)
	}
}

func TestValidateMountNames_AcceptsDistinctMounts(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock,
		[]string{"src", "etc/app"},
		[]string{"./etc/app:/opt/etc/app", "./src:/app"})

	if err := validateMountNames(p.GetMutagenSyncMounts()); err != nil {
		t.Fatalf("validateMountNames returned %v, want nil", err)
	}
}

// TestGetMutagenSyncMounts_NoSyncKeepsABindNative covers mutagen.no_sync: a
// listed directory stays a plain bind of the host directory.
func TestGetMutagenSyncMounts_NoSyncKeepsABindNative(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock,
		[]string{"src", "initdb"},
		[]string{"./initdb:/docker-entrypoint-initdb.d", "./src:/app"})

	svc := p.Config.Services["app"]
	svc.Mutagen.NoSync = []string{"/docker-entrypoint-initdb.d"}
	p.Config.Services["app"] = svc

	mounts := p.GetMutagenSyncMounts()
	if len(mounts) != 1 {
		t.Fatalf("got %d sync mounts (%v), want only /app", len(mounts), mounts)
	}
	if mounts[0].ContainerPath != "/app" {
		t.Errorf("synced mount = %q, want /app", mounts[0].ContainerPath)
	}
	// With the excluded bind gone the service is down to a single sync mount,
	// so it keeps the historic names rather than gaining a slug.
	if mounts[0].VolumeName != "sync.app.shop.zdev" {
		t.Errorf("VolumeName = %q, want the single-mount name", mounts[0].VolumeName)
	}

	// And the excluded path must reach the container as a plain bind.
	volumes := []string{"./initdb:/docker-entrypoint-initdb.d", "./src:/app"}
	result := p.transformVolumesForMutagen("app", volumes, NewMutagenMounts(mounts))
	if len(result) != 2 {
		t.Fatalf("got %d volumes, want 2", len(result))
	}
	for _, vol := range result {
		isSync := strings.HasPrefix(vol.Source, "sync.")
		if vol.Target == "/docker-entrypoint-initdb.d" && isSync {
			t.Errorf("%s was converted to a sync volume despite no_sync", vol.Target)
		}
		if vol.Target == "/app" && !isSync {
			t.Errorf("/app should still be synced, got source %q", vol.Source)
		}
	}
}
