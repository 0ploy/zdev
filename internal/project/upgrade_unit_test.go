package project

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/state"
)

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	done := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	fn()
	_ = w.Close()
	return <-done
}

// A project registered by a zdev that didn't record hosts must become
// reachable by URL as soon as ANY project starts, without being restarted.
func TestBackfillRoutedHosts_FromConfigOnDisk(t *testing.T) {
	defer setupTestEnv(t)()
	stateMgr, err := state.DefaultManager()
	if err != nil {
		t.Fatal(err)
	}

	legacyDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(legacyDir, ".zdev"), 0755); err != nil {
		t.Fatal(err)
	}
	cfg := "name: legacy\nservices:\n  app:\n    image: nginx\n    routing:\n      port: 80\n" +
		"  api:\n    image: node\n    routing:\n      port: 3000\n      domain: api.legacy.0ploy.dev\n"
	if err := os.WriteFile(filepath.Join(legacyDir, ".zdev", "config.yaml"), []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	_ = stateMgr.RegisterProject("legacy", legacyDir)
	_ = stateMgr.RegisterProject("gone", filepath.Join(t.TempDir(), "missing"))

	backfillRoutedHosts(stateMgr)

	entry, err := stateMgr.GetProject("legacy")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadProject(legacyDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"api.legacy.0ploy.dev", loaded.Domain}
	if !entry.HostsRecorded || len(entry.Hosts) != 2 || entry.Hosts[0] != want[0] || entry.Hosts[1] != want[1] {
		t.Errorf("legacy entry = %+v, want recorded hosts %v", entry, want)
	}

	// An unloadable project stays pending and is retried next time.
	pending, _ := stateMgr.ProjectsWithoutHosts()
	if _, ok := pending["gone"]; !ok || len(pending) != 1 {
		t.Errorf("pending = %v, want only gone", pending)
	}
}

func TestWarnOutdatedServices(t *testing.T) {
	p, _ := seedRunningService(t, nil)
	ctx := context.Background()

	if out := captureStdout(t, func() { p.warnOutdatedServices(ctx, nil) }); out != "" {
		t.Errorf("up-to-date container warned: %q", out)
	}

	svc := p.Config.Services["app"]
	svc.Environment = map[string]string{"NEW": "1"}
	p.Config.Services["app"] = svc

	out := captureStdout(t, func() { p.warnOutdatedServices(ctx, nil) })
	if !strings.Contains(out, "Service app runs with an outdated config") || !strings.Contains(out, "zdev start") {
		t.Errorf("drifted container: output %q, want a hint at zdev start", out)
	}
	if out := captureStdout(t, func() { p.warnOutdatedServices(ctx, map[string]bool{"other": true}) }); out != "" {
		t.Errorf("filtered-out service warned: %q", out)
	}
}

// zdev start converges: a running container whose config changed is
// recreated, one that still matches is left alone, and a single-service
// start leaves the other services' drift for their own start.
func TestStart_RecreatesDriftedRunningContainer(t *testing.T) {
	p, mock := seedRunningService(t, nil)
	ctx := context.Background()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if n := mock.CallCount("RemoveContainer"); n != 0 {
		t.Fatalf("an unchanged running container was removed (%d removals)", n)
	}

	svc := p.Config.Services["app"]
	svc.Environment = map[string]string{"NEW": "1"}
	p.Config.Services["app"] = svc

	if err := p.StartService(ctx, "other"); err == nil {
		t.Fatal("StartService accepted an unknown service")
	}
	if n := mock.CallCount("RemoveContainer"); n != 0 {
		t.Fatalf("a failed single-service start touched another container (%d removals)", n)
	}

	changed, err := p.Update(ctx)
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	name := p.ContainerName("app")
	if !changed || mock.CallCount("RemoveContainer") != 1 {
		t.Fatalf("changed = %v, removals = %d, want the drifted container recreated", changed, mock.CallCount("RemoveContainer"))
	}
	if mock.Containers[name].Env["NEW"] != "1" || !mock.ContainersRunning[name] {
		t.Errorf("the recreated container does not run the new config: %+v", mock.Containers[name].Env)
	}

	if err := p.Start(ctx); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if n := mock.CallCount("RemoveContainer"); n != 1 {
		t.Errorf("a converged project was recreated again (%d removals)", n)
	}
}
