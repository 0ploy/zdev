package cmd

import (
	"reflect"
	"testing"
)

// A bootstrap session in a directory the agent shares read-only mounts it
// at the same path: the session's mount stays, the shared one goes.
func TestWithoutMountTargets(t *testing.T) {
	first := []string{"type=bind,src=/h/.pi/agent/extensions,dst=/h/.pi/agent/extensions"}
	mounts := []string{
		"type=bind,src=/h/.pi/agent/extensions,dst=/h/.pi/agent/extensions,readonly",
		"type=bind,src=/h/.pi/agent/skills,dst=/h/.pi/agent/skills,readonly",
	}
	got := withoutMountTargets(mounts, first)
	want := []string{"type=bind,src=/h/.pi/agent/skills,dst=/h/.pi/agent/skills,readonly"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("withoutMountTargets = %v, want %v", got, want)
	}
}
