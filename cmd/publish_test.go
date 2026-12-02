package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

// fakeZeroPloy puts a 0ploy on PATH that logs each call as "<dir>|<args>",
// writes the stack file on `stack init` and exits with $FAKE_0PLOY_EXIT.
func fakeZeroPloy(t *testing.T) (logFile string) {
	t.Helper()
	bin := t.TempDir()
	logFile = filepath.Join(t.TempDir(), "calls")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "0ploy v0.8.1"; exit 0; fi
echo "$PWD|$*" >> "` + logFile + `"
if [ "$1 $2" = "stack init" ]; then
  cp "$4" "$PWD/compose-seen.yaml"
  echo "version: 1" > "$PWD/0ploy.stack.yaml"
fi
exit "${FAKE_0PLOY_EXIT:-0}"
`
	if err := os.WriteFile(filepath.Join(bin, "0ploy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ZDEV_DOMAIN", "zdev.test")
	// A fake too old for zdev would make it download the real one: never into a real home.
	t.Setenv("ZDEV_HOME", t.TempDir())
	return logFile
}

func publishProject(t *testing.T, config string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".zdev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".zdev", "config.yaml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// runZdev runs zdev with args and returns 0ploy's calls and the exit code
// zdev ended with.
func runZdev(t *testing.T, logFile string, args ...string) (calls []string, code int, err error) {
	t.Helper()
	resetFlags(publishCmd.Flags())
	publishRegenerate = false
	code = 0
	publishExit = func(c int) { code = c }
	defer func() { publishExit = os.Exit }()
	var out bytes.Buffer
	rootCmd.SetArgs(args)
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	defer func() { rootCmd.SetArgs(nil); rootCmd.SetOut(nil); rootCmd.SetErr(nil) }()
	err = rootCmd.Execute()
	b, _ := os.ReadFile(logFile)
	_ = os.Remove(logFile)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			calls = append(calls, l)
		}
	}
	return calls, code, err
}

func resetFlags(fs *pflag.FlagSet) {
	fs.VisitAll(func(f *pflag.Flag) {
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			_ = sv.Replace(nil)
		} else {
			_ = f.Value.Set(f.DefValue)
		}
		f.Changed = false
	})
}

const appProject = `name: shop
services:
  app:
    image: node:22
    volumes: ["${PROJECTPATH}:/app"]
    environment:
      NODE_ENV: development
      FEATURE_X: "on"
    routing:
      port: 3000
`

const stackProject = `name: shop
services:
  app:
    image: node:22
    volumes: ["${PROJECTPATH}:/app"]
    environment:
      DATABASE_URL: postgres://dev:dev@db:5432/shop
  db:
    image: postgres:17
    volumes: ["pg:/var/lib/postgresql/data"]
`

func TestPublishAppRunsZeroPloyPublishWithItsFlags(t *testing.T) {
	log := fakeZeroPloy(t)
	dir := publishProject(t, appProject)
	calls, code, err := runZdev(t, log, "publish", "--prod", "-q", "-m", "release 1")
	if err != nil || code != 0 {
		t.Fatalf("err %v, code %d", err, code)
	}
	want := dir + "|publish --message=release 1 --quiet=true --prod=true"
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("calls = %q, want [%q]", calls, want)
	}
	if _, err := os.Stat(filepath.Join(dir, stackFile)); err == nil {
		t.Fatal("an app publish wrote a stack file")
	}
}

func TestPublishStackWritesTheFileOnceThenPublishes(t *testing.T) {
	log := fakeZeroPloy(t)
	dir := publishProject(t, stackProject)
	calls, code, err := runZdev(t, log, "publish", "--set", "app__KEY=1", "--set", "app__B=2")
	if err != nil || code != 0 {
		t.Fatalf("err %v, code %d", err, code)
	}
	if len(calls) != 2 || !strings.HasPrefix(calls[0], dir+"|stack init --file ") ||
		calls[1] != dir+"|stack publish --set=app__KEY=1 --set=app__B=2" {
		t.Fatalf("calls = %q", calls)
	}
	seen, err := os.ReadFile(filepath.Join(dir, "compose-seen.yaml"))
	if err != nil || !strings.Contains(string(seen), "postgres:17") || !strings.Contains(string(seen), "context: .") {
		t.Fatalf("compose handed to 0ploy:\n%s", seen)
	}

	// The file is the developer's now: published as it is.
	calls, _, _ = runZdev(t, log, "publish")
	if len(calls) != 1 || calls[0] != dir+"|stack publish" {
		t.Fatalf("second publish calls = %q", calls)
	}
	calls, _, _ = runZdev(t, log, "publish", "--regenerate")
	if len(calls) != 2 || !strings.HasSuffix(calls[0], " --force") {
		t.Fatalf("--regenerate calls = %q", calls)
	}
}

func TestPublishRefusesFlagsOfTheOtherKind(t *testing.T) {
	log := fakeZeroPloy(t)
	publishProject(t, stackProject)
	if calls, _, err := runZdev(t, log, "publish", "--prod"); err == nil || !strings.Contains(err.Error(), "--prod only applies to an app") || len(calls) != 0 {
		t.Fatalf("err %v, calls %q", err, calls)
	}
	publishProject(t, appProject)
	if calls, _, err := runZdev(t, log, "publish", "--remove", "db"); err == nil || !strings.Contains(err.Error(), "--remove only applies to a stack") || len(calls) != 0 {
		t.Fatalf("err %v, calls %q", err, calls)
	}
}

func TestPublishPassesZeroPloysExitCode(t *testing.T) {
	log := fakeZeroPloy(t)
	publishProject(t, appProject)
	t.Setenv("FAKE_0PLOY_EXIT", "5")
	_, code, err := runZdev(t, log, "publish")
	if err != nil || code != 5 {
		t.Fatalf("err %v, code %d, want exit code 5", err, code)
	}
}

func TestPublishStopsWhenStackInitFails(t *testing.T) {
	log := fakeZeroPloy(t)
	publishProject(t, stackProject)
	t.Setenv("FAKE_0PLOY_EXIT", "2")
	calls, code, err := runZdev(t, log, "publish")
	if err != nil || code != 2 || len(calls) != 1 || !strings.Contains(calls[0], "stack init") {
		t.Fatalf("err %v, code %d, calls %q", err, code, calls)
	}
}

func TestZeroPloyPassesArgumentsVerbatim(t *testing.T) {
	log := fakeZeroPloy(t)
	dir := publishProject(t, appProject)
	calls, code, err := runZdev(t, log, "0ploy", "--json", "api", "POST", "/x", "--input", `{"a": "b c"}`, "--config", "y")
	if err != nil || code != 0 {
		t.Fatalf("err %v, code %d", err, code)
	}
	want := dir + `|--json api POST /x --input {"a": "b c"} --config y`
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("calls = %q, want [%q]", calls, want)
	}
}
