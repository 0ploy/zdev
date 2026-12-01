package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/0ploy/zdev/internal/config"
	"github.com/0ploy/zdev/internal/project"
	"github.com/0ploy/zdev/internal/publish"
	"github.com/0ploy/zdev/internal/tools"
	"github.com/0ploy/zdev/internal/ui"
)

// stackFile is 0ploy's stack definition; once it exists it is the
// developer's, and `zdev publish` only writes it again with --regenerate.
const stackFile = "0ploy.stack.yaml"

// Which 0ploy command a `zdev publish` flag belongs to. zdev passes them on
// under the same name, so a command line works with either tool.
var (
	publishCommonFlags = []string{"message", "name", "no-wait", "json", "quiet", "yes", "org", "debug", "no-color"}
	publishAppFlags    = []string{"prod", "git", "upload", "no-logs", "force", "timeout", "prebuilt"}
	publishStackFlags  = []string{"set", "remove"}
)

var publishRegenerate bool

var publishCmd = &cobra.Command{
	Use:   "publish [flags]",
	Short: "Publish this project to 0ploy",
	Long: `Publishes the project to 0ploy with the 0ploy CLI, under the same flags.

A project with one service built from its folder is published as an app
(0ploy publish: a preview, or production with --prod). Any other project is a
stack (0ploy stack publish): the first run writes 0ploy.stack.yaml from
.zdev/config.yaml, without what only exists locally (bind mounts, dev images
and commands, dev settings, the local domain and mail catcher, 1Password
values), and lists every change. Commit the file: later runs publish it as it
is, --regenerate writes it again.

The 0ploy CLI on PATH is used when it is recent enough, otherwise zdev's own
copy, downloaded on first use. Sign in with zdev 0ploy login.`,
	Args: cobra.NoArgs,
	RunE: runPublish,
}

var zeroPloyCmd = &cobra.Command{
	Use:   "0ploy [args...]",
	Short: "Run the 0ploy CLI in this project",
	Long: `Runs the 0ploy CLI with these arguments, unchanged, in the project's folder
(or the current one outside a project): its output and exit code are 0ploy's.
zdev itself reads no flag after 0ploy.`,
	DisableFlagParsing: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		dir, err := config.FindProjectDir()
		if err != nil {
			dir = ""
		}
		return exitWith(runZeroPloy(cmd.Context(), dir, args))
	},
}

func init() {
	f := publishCmd.Flags()
	f.StringP("message", "m", "", "shown on the deployment")
	f.String("name", "", "the preview's name (app) or the stack's name on its first publish")
	f.Bool("no-wait", false, "return once the build is queued")
	f.Bool("json", false, "print machine-readable JSON")
	f.BoolP("quiet", "q", false, "print only the result (the URL)")
	f.BoolP("yes", "y", false, "answer every prompt with yes / its default")
	f.String("org", "", "0ploy organization id or slug")
	f.Bool("debug", false, "print every 0ploy API request")
	f.Bool("no-color", false, "no colors")
	f.Bool("prod", false, "app: publish to production")
	f.Bool("git", false, "app: build the pushed HEAD commit instead of uploading the folder")
	f.Bool("upload", false, "app: upload the folder even when it is a clean, pushed checkout")
	f.Bool("no-logs", false, "app: do not print the build log")
	f.BoolP("force", "f", false, "app: publish again even when nothing changed")
	f.String("timeout", "", "app: give up waiting after this long (e.g. 30m)")
	f.Bool("prebuilt", false, "app: publish the image made by `zdev 0ploy build`")
	f.StringArray("set", nil, "stack: a value the definition asks for, <service>__<VARIABLE>=value (repeatable)")
	f.StringArray("remove", nil, "stack: a service left out of the file, confirmed to be deleted with its disks (repeatable)")
	f.BoolVar(&publishRegenerate, "regenerate", false, "write 0ploy.stack.yaml again from .zdev/config.yaml")
	rootCmd.AddCommand(publishCmd, zeroPloyCmd)
}

func runPublish(cmd *cobra.Command, _ []string) error {
	proj, err := project.Load()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	_, statErr := os.Stat(filepath.Join(proj.Dir, stackFile))
	hasStack := statErr == nil

	var plan *publish.Plan
	if !hasStack || publishRegenerate {
		if plan, err = publish.Convert(proj.Config, proj.Dir, config.GetZdevDomain()); err != nil {
			return err
		}
	}
	asApp := !hasStack && !publishRegenerate && plan.App != ""

	var stackOnly, appOnly []string
	cmd.Flags().VisitAll(func(fl *pflag.Flag) {
		switch {
		case !fl.Changed:
		case containsString(publishStackFlags, fl.Name):
			stackOnly = append(stackOnly, "--"+fl.Name)
		case containsString(publishAppFlags, fl.Name):
			appOnly = append(appOnly, "--"+fl.Name)
		}
	})
	if asApp && len(stackOnly) > 0 {
		return fmt.Errorf("%s only applies to a stack, and this project publishes as an app (one service built from its folder)", strings.Join(stackOnly, ", "))
	}
	if !asApp && len(appOnly) > 0 {
		return fmt.Errorf("%s only applies to an app, and this project publishes as a stack (0ploy stack publish has no such flag)", strings.Join(appOnly, ", "))
	}
	quiet, _ := cmd.Flags().GetBool("quiet")
	jsonOut, _ := cmd.Flags().GetBool("json")
	talk := !quiet && !jsonOut

	if plan != nil && talk {
		printPublishNotes(plan)
	}

	if !asApp && (!hasStack || publishRegenerate) {
		if talk {
			publishStep("Writing " + stackFile)
		}
		code, err := writeStackFile(ctx, proj.Dir, plan.Compose, publishRegenerate, cmd.Flags())
		if err != nil || code != 0 {
			return exitWith(code, err)
		}
	}

	args := []string{"publish"}
	if !asApp {
		args = []string{"stack", "publish"}
	} else if talk && len(plan.AppEnv) > 0 {
		fmt.Fprintf(os.Stderr, "Not sent when publishing (set them once with `zdev 0ploy env add <NAME>`): %s\n", strings.Join(plan.AppEnv, ", "))
	}
	args = append(args, passThroughFlags(cmd.Flags())...)
	if talk {
		publishStep("Publishing to 0ploy")
	}
	return exitWith(runZeroPloy(ctx, proj.Dir, args))
}

// writeStackFile hands the converted project to `0ploy stack init`, which
// maps it to 0ploy's services and writes the stack file.
func writeStackFile(ctx context.Context, dir string, compose []byte, force bool, flags *pflag.FlagSet) (int, error) {
	// 0ploy names the file in its output ("Wrote ... from <name>"), so it
	// gets a fixed name in a folder of its own.
	tmpDir, err := os.MkdirTemp("", "zdev-publish-")
	if err != nil {
		return 1, err
	}
	defer os.RemoveAll(tmpDir)
	composePath := filepath.Join(tmpDir, "zdev-config.yaml")
	if err := os.WriteFile(composePath, compose, 0o600); err != nil {
		return 1, err
	}
	args := []string{"stack", "init", "--file", composePath}
	if force {
		args = append(args, "--force")
	}
	for _, name := range []string{"org", "debug", "no-color", "quiet"} {
		if fl := flags.Lookup(name); fl != nil && fl.Changed {
			args = append(args, "--"+name+"="+fl.Value.String())
		}
	}
	return runZeroPloy(ctx, dir, args)
}

// passThroughFlags rebuilds the flags the developer gave, for 0ploy.
func passThroughFlags(flags *pflag.FlagSet) []string {
	var out []string
	all := append(append(append([]string{}, publishCommonFlags...), publishAppFlags...), publishStackFlags...)
	for _, name := range all {
		fl := flags.Lookup(name)
		if fl == nil || !fl.Changed {
			continue
		}
		if sa, ok := fl.Value.(pflag.SliceValue); ok {
			for _, v := range sa.GetSlice() {
				out = append(out, "--"+name+"="+v)
			}
			continue
		}
		out = append(out, "--"+name+"="+fl.Value.String())
	}
	return out
}

func printPublishNotes(plan *publish.Plan) {
	if len(plan.Notes) == 0 {
		return
	}
	publishStep("Converting .zdev/config.yaml for 0ploy")
	byService := map[string][]string{}
	var services []string
	for _, n := range plan.Notes {
		if _, ok := byService[n.Service]; !ok {
			services = append(services, n.Service)
		}
		byService[n.Service] = append(byService[n.Service], n.Message)
	}
	sort.Strings(services)
	for _, s := range services {
		fmt.Fprintf(os.Stderr, "  %s\n", s)
		for _, m := range byService[s] {
			fmt.Fprintf(os.Stderr, "    - %s\n", m)
		}
	}
}

// runZeroPloy runs the 0ploy CLI in dir ("" for the current folder) with
// this process's stdio and returns its exit code. Ctrl+C reaches 0ploy
// itself (same process group), which ends on its own terms; zdev waits for
// it instead of dying first and losing the code.
func runZeroPloy(ctx context.Context, dir string, args []string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	bin, managed, err := tools.ZeroPloy(ctx)
	if err != nil {
		return 1, fmt.Errorf("the 0ploy CLI: %w", err)
	}
	c := exec.Command(bin, args...)
	c.Dir = dir
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = os.Environ()
	if managed {
		c.Env = append(c.Env, "ZEROPLOY_NO_UPDATE_CHECK=1")
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	err = c.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

// exitWith ends zdev with 0ploy's exit code, without cobra adding an
// "Error:" line to what 0ploy already printed.
func exitWith(code int, err error) error {
	if err != nil {
		return err
	}
	if code != 0 {
		publishExit(code)
	}
	return nil
}

// publishExit is os.Exit; tests record the code instead.
var publishExit = os.Exit

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// publishStep is ui.StatusStep on stderr: stdout carries only what 0ploy
// prints, so URL=$(zdev publish) holds the URL as with 0ploy itself.
func publishStep(message string) {
	if ui.SupportsColors() {
		fmt.Fprintf(os.Stderr, "\n\n\x1b[1;36m▶ %s\x1b[0m\n\n", message)
		return
	}
	fmt.Fprintf(os.Stderr, "\n\n▶ %s\n\n", message)
}
