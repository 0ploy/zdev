package cmd

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/0ploy/zdev/internal/agent"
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
