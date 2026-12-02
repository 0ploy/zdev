package tools

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"

	"github.com/0ploy/zdev/internal/config"
)

// ZeroPloyMinVersion is the oldest 0ploy on PATH that `zdev publish` and
// `zdev 0ploy` use; an older one is passed over for zdev's pinned copy.
const ZeroPloyMinVersion = "0.8.1"

// ZeroPloyTool returns the ToolInfo for the 0ploy CLI.
func ZeroPloyTool() ToolInfo {
	return ToolInfo{
		ToolRelease: config.ZeroPloy,
		BinaryName:  "0ploy",
		ArchiveType: "tar.gz",
		VersionArgs: []string{"--version"},
	}
}

// ZeroPloy returns the 0ploy CLI to run: the one on PATH when it is at least
// ZeroPloyMinVersion, otherwise zdev's pinned copy in ~/.zdev/bin, downloaded
// on first use. managed reports the latter, whose own update notices zdev
// turns off (zdev updates it).
func ZeroPloy(ctx context.Context) (path string, managed bool, err error) {
	tool := ZeroPloyTool()
	if p, ok := FindInPath(tool.BinaryName); ok {
		if out, err := RunTool(ctx, p, tool.VersionArgs...); err == nil && versionAtLeast(out, ZeroPloyMinVersion) {
			return p, false, nil
		}
	}
	m, err := NewManager()
	if err != nil {
		return "", false, err
	}
	if !m.ToolExists(tool) {
		fmt.Fprintf(os.Stderr, "Downloading 0ploy %s...\n", tool.Version)
	}
	p, err := m.EnsureManaged(ctx, tool)
	if err != nil {
		return "", false, err
	}
	return p, true, nil
}

var semver = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// versionAtLeast reports whether the first x.y.z in out is at least min.
func versionAtLeast(out, min string) bool {
	have := semver.FindStringSubmatch(out)
	want := semver.FindStringSubmatch(min)
	if have == nil || want == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		h, _ := strconv.Atoi(have[i])
		w, _ := strconv.Atoi(want[i])
		if h != w {
			return h > w
		}
	}
	return true
}
