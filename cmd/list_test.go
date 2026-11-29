package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/0ploy/zdev/internal/agent"
	"github.com/0ploy/zdev/internal/project"
	"github.com/0ploy/zdev/internal/runtime"
	"github.com/0ploy/zdev/internal/state"
)

func TestBuildListJSON(t *testing.T) {
	started := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	projects := map[string]state.ProjectEntry{
		"shop": {Path: "/work/shop", LastStarted: started},
		"api":  {Path: "/work/my api"},
	}
	links := map[string]state.LinkEntry{
		"team": {Members: []state.LinkMember{{Project: "shop", Service: "app"}, {Project: "api"}}},
	}
	boxes := map[string]map[string]string{
		"sandbox-2.shop.zdev": {agent.LabelSandbox: "true", agent.LabelProject: "shop", agent.LabelSession: "s2", agent.LabelService: "app"},
		"sandbox-1.shop.zdev": {agent.LabelSandbox: "true", agent.LabelProject: "shop", agent.LabelSession: "s1", agent.LabelService: "app"},
		// A sandbox of a project that is no longer registered is left out.
		"sandbox-1.gone.zdev": {agent.LabelSandbox: "true", agent.LabelProject: "gone", agent.LabelSession: "s3", agent.LabelService: "app"},
	}
	status := func(name, path string) string {
		if name == "shop" && path == "/work/shop" {
			return "running"
		}
		return "stopped"
	}

	var buf bytes.Buffer
	if err := printListJSON(&buf, buildListJSON(projects, links, boxes, status)); err != nil {
		t.Fatal(err)
	}
	want := `{
  "projects": [
    {
      "name": "api",
      "path": "/work/my api",
      "status": "stopped",
      "sandboxes": []
    },
    {
      "name": "shop",
      "path": "/work/shop",
      "status": "running",
      "last_started": "2026-11-29T10:00:00Z",
      "sandboxes": [
        {
          "name": "sandbox-1.shop.zdev",
          "session": "s1",
          "service": "app"
        },
        {
          "name": "sandbox-2.shop.zdev",
          "session": "s2",
          "service": "app"
        }
      ]
    }
  ],
  "links": [
    {
      "name": "team",
      "members": [
        "shop.app",
        "api"
      ]
    }
  ]
}
`
	if buf.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", buf.String(), want)
	}
}

// Nothing registered: empty arrays, never null, so readers need no null checks.
func TestBuildListJSONEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := printListJSON(&buf, buildListJSON(nil, nil, nil, nil)); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"projects", "links"} {
		if arr, ok := got[key].([]any); !ok || len(arr) != 0 {
			t.Errorf("%s = %#v, want []", key, got[key])
		}
	}
}

func TestGetProjectStatus(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".zdev"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "name: shop\nservices:\n  app:\n    image: alpine\n  db:\n    image: postgres\n"
	if err := os.WriteFile(filepath.Join(dir, ".zdev", "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	app, db := project.ContainerNameFor("app", "shop"), project.ContainerNameFor("db", "shop")
	holder := "sync.app.shop.zdev"

	cases := []struct {
		name            string
		exists, running []string
		listErr         error
		path            string
		want            string
	}{
		{name: "nothing created", want: "not created"},
		{name: "one stopped", exists: []string{db}, want: "stopped"},
		{name: "one of two runs", exists: []string{app, db}, running: []string{app}, want: "running"},
		// The sync container is no service: running alone, the project is stopped.
		{name: "only the sync container runs", exists: []string{app, holder}, running: []string{holder}, want: "stopped"},
		{name: "listing failed", listErr: errors.New("daemon gone"), want: "unknown"},
		{name: "no config", path: filepath.Join(dir, "gone"), want: "not found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rt := runtime.NewMockRuntime()
			for _, n := range c.exists {
				rt.ContainersExist[n] = true
				rt.ContainerLabels[n] = map[string]string{"zdev.project": "shop"}
			}
			for _, n := range c.running {
				rt.ContainersRunning[n] = true
			}
			if c.listErr != nil {
				rt.Errors["ListContainers"] = c.listErr
			}
			path := dir
			if c.path != "" {
				path = c.path
			}
			if got := getProjectStatus(path, loadContainerStates(context.Background(), rt)); got != c.want {
				t.Errorf("status = %q, want %q", got, c.want)
			}
			// Two listings for all projects, however many services they have.
			if c.listErr == nil && rt.CallCount("ListContainers") != 2 {
				t.Errorf("ListContainers calls = %d", rt.CallCount("ListContainers"))
			}
		})
	}
}
