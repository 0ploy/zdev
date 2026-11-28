package project

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/0ploy/zdev/internal/runtime"
)

// TestSyncHolderConfig pins what the sync container is: the service's image,
// idle, off every network, holding the service's sync volumes at the
// service's paths and nothing else of the service.
func TestSyncHolderConfig(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock,
		[]string{"src", "plugins/a"},
		[]string{"data:/var/lib/data", "./src:/app", "./plugins/a:/app/plugins/a"})
	mounts := p.GetMutagenSyncMounts()

	cfg := p.syncHolderConfig("app", p.Config.Services["app"], mounts)

	if cfg.Name != "sync.app.shop.zdev" {
		t.Errorf("name = %q", cfg.Name)
	}
	if cfg.Image != "alpine:latest" {
		t.Errorf("image = %q, want the service's", cfg.Image)
	}
	if cfg.NetworkName != "none" || len(cfg.Aliases) != 0 || len(cfg.Ports) != 0 {
		t.Errorf("the sync container must be off the network, got network %q aliases %v ports %v", cfg.NetworkName, cfg.Aliases, cfg.Ports)
	}
	if cfg.Entrypoint != "sh" {
		t.Errorf("entrypoint = %q, want sh (the image's own must not run)", cfg.Entrypoint)
	}
	if _, isService := cfg.Labels["zdev.service"]; isService {
		t.Error("the sync container must not carry zdev.service")
	}
	if cfg.Labels["zdev.project"] != "shop" || cfg.Labels[syncHolderLabel] != "app" {
		t.Errorf("labels = %v", cfg.Labels)
	}
	if cfg.Labels[runtime.ConfigHashLabel] == "" {
		t.Error("no config hash: an image or mount change would go unnoticed")
	}
	var targets []string
	for _, v := range cfg.Volumes {
		targets = append(targets, v.Target)
		if !strings.HasPrefix(v.Source, "sync.") {
			t.Errorf("volume %s -> %s is not a sync volume", v.Source, v.Target)
		}
	}
	if want := []string{"/app", "/app/plugins/a"}; !reflect.DeepEqual(targets, want) {
		t.Errorf("mount targets = %v, want %v", targets, want)
	}
}

// TestEnsureSyncHolder covers its three states: missing (created and
// started), current (left alone, started if stopped) and outdated (replaced).
func TestEnsureSyncHolder(t *testing.T) {
	ctx := context.Background()
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock, []string{"src"}, []string{"./src:/app"})
	mounts := p.GetMutagenSyncMounts()
	name := p.SyncHolderName("app")

	if err := p.ensureSyncHolder(ctx, "app", mounts); err != nil {
		t.Fatal(err)
	}
	if !mock.ContainersRunning[name] {
		t.Fatal("the sync container was not started")
	}

	if err := p.ensureSyncHolder(ctx, "app", mounts); err != nil {
		t.Fatal(err)
	}
	if n := mock.CallCount("CreateContainer"); n != 1 {
		t.Errorf("a current sync container was created again (%d creates)", n)
	}

	mock.ContainersRunning[name] = false
	if err := p.ensureSyncHolder(ctx, "app", mounts); err != nil {
		t.Fatal(err)
	}
	if !mock.ContainersRunning[name] || mock.CallCount("CreateContainer") != 1 {
		t.Error("a stopped, current sync container should be started, not recreated")
	}

	svc := p.Config.Services["app"]
	svc.Image = "alpine:next"
	p.Config.Services["app"] = svc
	if err := p.ensureSyncHolder(ctx, "app", mounts); err != nil {
		t.Fatal(err)
	}
	if mock.CallCount("RemoveContainer") != 1 || mock.Containers[name].Image != "alpine:next" {
		t.Errorf("an image change must replace the sync container, got image %q", mock.Containers[name].Image)
	}
}

// TestEnsureSyncHolder_FailedPullKeepsTheOldOne: the image is fetched before
// the old sync container is removed.
func TestEnsureSyncHolder_FailedPullKeepsTheOldOne(t *testing.T) {
	ctx := context.Background()
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock, []string{"src"}, []string{"./src:/app"})
	mounts := p.GetMutagenSyncMounts()
	if err := p.ensureSyncHolder(ctx, "app", mounts); err != nil {
		t.Fatal(err)
	}

	svc := p.Config.Services["app"]
	svc.Image = "alpine:typo"
	p.Config.Services["app"] = svc
	mock.ImagesExist["alpine:typo"] = false
	mock.Errors["PullImage"] = errors.New("manifest unknown")

	if err := p.ensureSyncHolder(ctx, "app", mounts); err == nil {
		t.Fatal("expected the pull error")
	}
	if mock.CallCount("RemoveContainer") != 0 {
		t.Error("the old sync container was removed although its replacement's image could not be pulled")
	}
}

// TestBuildContainerConfig_SyncedServiceStartsUnwrapped: the sync is done
// before the container exists, so its command and entrypoint are the
// service's own.
func TestBuildContainerConfig_SyncedServiceStartsUnwrapped(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock, []string{"src"}, []string{"./src:/app"})
	mounts := NewMutagenMounts(p.GetMutagenSyncMounts())

	cfg := p.buildContainerConfig("app", p.Config.Services["app"], true, mounts)
	if want := []string{"sh", "-c", "sleep infinity"}; !reflect.DeepEqual(cfg.Command, want) {
		t.Errorf("command = %v, want %v", cfg.Command, want)
	}
	if cfg.Entrypoint != "" {
		t.Errorf("entrypoint = %q, want the image's own", cfg.Entrypoint)
	}
	if cfg.Labels[syncedLabel] != syncedLabelValue {
		t.Error("a synced service's container must carry the sync label")
	}

	plain := p.buildContainerConfig("app", p.Config.Services["app"], false, nil)
	if _, has := plain.Labels[syncedLabel]; has {
		t.Error("without Mutagen the label must be absent, or every container's hash changes")
	}
}

// TestStartService_RecreatesContainerFromBeforeTheSyncContainer: such a
// container's command waits for a flag in /tmp that nothing raises anymore,
// so starting it would hang it for good.
func TestStartService_RecreatesContainerFromBeforeTheSyncContainer(t *testing.T) {
	ctx := context.Background()
	for _, legacy := range []bool{true, false} {
		mock := runtime.NewMockRuntime()
		p := newSyncTestProject(t, mock, []string{"src"}, []string{"./src:/app"})
		mounts := NewMutagenMounts(p.GetMutagenSyncMounts())
		name := p.ContainerName("app")
		mock.ContainersExist[name] = true
		mock.ContainerLabels[name] = map[string]string{"zdev.project": "shop"}
		if !legacy {
			mock.ContainerLabels[name][syncedLabel] = syncedLabelValue
		}

		if err := p.startServiceWithMutagen(ctx, "app", p.Config.Services["app"], true, mounts); err != nil {
			t.Fatal(err)
		}
		if recreated := mock.CallCount("RemoveContainer") == 1 && mock.CallCount("CreateContainer") == 1; recreated != legacy {
			t.Errorf("legacy=%v: recreated = %v", legacy, recreated)
		}
		if !mock.ContainersRunning[name] {
			t.Errorf("legacy=%v: the service was not started", legacy)
		}
	}
}

// A running container from before is past its gate: start leaves it alone
// (`zdev update` replaces it, on the config hash).
func TestStartService_KeepsRunningContainerFromBeforeTheSyncContainer(t *testing.T) {
	mock := runtime.NewMockRuntime()
	p := newSyncTestProject(t, mock, []string{"src"}, []string{"./src:/app"})
	mounts := NewMutagenMounts(p.GetMutagenSyncMounts())
	name := p.ContainerName("app")
	mock.ContainersExist[name] = true
	mock.ContainersRunning[name] = true
	mock.ContainerLabels[name] = map[string]string{"zdev.project": "shop"}

	if err := p.startServiceWithMutagen(context.Background(), "app", p.Config.Services["app"], true, mounts); err != nil {
		t.Fatal(err)
	}
	if mock.CallCount("RemoveContainer") != 0 {
		t.Error("start removed a running container")
	}
}

func TestBlockedError(t *testing.T) {
	if err := blockedError(map[string]error{}); err != nil {
		t.Errorf("nothing blocked, got %v", err)
	}
	err := blockedError(map[string]error{"web": errors.New("w"), "app": errors.New("a")})
	if err == nil || !strings.HasSuffix(err.Error(), "a; w") {
		t.Errorf("want both reasons in service order, got %v", err)
	}
}
