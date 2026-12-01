// Package publish turns a zdev project into what the 0ploy CLI publishes.
//
// zdev only takes out what belongs to the local environment: bind mounts of
// the source (0ploy builds it), dev images and commands, dev modes, values
// that point at the zdev domain or the local mail catcher, and secrets that
// must never be resolved into a file. The rest goes to 0ploy as a compose
// file, and 0ploy's own converter (`0ploy stack init`) maps databases to
// managed services, rewrites addresses to the stack's services and generates
// secrets, so those rules live in one place.
package publish

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/0ploy/zdev/internal/config"
)

// Note is something the conversion changed or left out, for the developer.
type Note struct {
	Service string
	Message string
}

// Plan is a project ready for 0ploy.
type Plan struct {
	// Compose is the compose file for `0ploy stack init`.
	Compose []byte
	Notes   []Note
	// App names the project's only service when it is built from the
	// project folder itself with nothing else attached: such a project is
	// published as an app (`0ploy publish`, with previews and --prod), not
	// as a stack.
	App string
	// AppEnv are the variables of that app's service after the conversion:
	// `0ploy publish` does not send them, so the developer is told.
	AppEnv []string
}

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

type composeService struct {
	Image       string             `yaml:"image,omitempty"`
	Build       *composeBuild      `yaml:"build,omitempty"`
	Command     string             `yaml:"command,omitempty"`
	Ports       []string           `yaml:"ports,omitempty"`
	Volumes     []string           `yaml:"volumes,omitempty"`
	Environment map[string]*string `yaml:"environment,omitempty"`
}

type composeBuild struct {
	Context    string `yaml:"context"`
	Dockerfile string `yaml:"dockerfile,omitempty"`
}

// devModes are variables whose dev value must not reach a deployment.
var devModes = map[string]bool{
	"NODE_ENV": true, "APP_ENV": true, "RAILS_ENV": true, "RACK_ENV": true, "FLASK_ENV": true,
	"MIX_ENV": true, "GO_ENV": true, "ASPNETCORE_ENVIRONMENT": true,
}

var devModeValues = map[string]bool{"development": true, "dev": true, "local": true, "debug": true}

var debugFlags = map[string]bool{"APP_DEBUG": true, "DEBUG": true, "FLASK_DEBUG": true, "DJANGO_DEBUG": true}

var truthy = map[string]bool{"1": true, "true": true, "yes": true, "on": true}

// localMailHost matches an address of zdev's shared mail catcher.
var localMailHost = regexp.MustCompile(`(^|//|@)mail(pit)?(:\d+)?(/|$)`)

// mailCatcherPort is Mailpit's SMTP port.
const mailCatcherPort = "1025"

// Convert builds the plan for cfg, the project in projectDir after
// config.LoadProject (merged and substituted, secrets still references).
// domain is the zdev domain, whose addresses don't exist on 0ploy.
func Convert(cfg *config.ProjectConfig, projectDir, domain string) (*Plan, error) {
	plan := &Plan{}
	out := composeFile{Services: map[string]composeService{}}
	names := make([]string, 0, len(cfg.Services))
	for name := range cfg.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	_, ownMail := cfg.Services["mail"]
	_, ownMailpit := cfg.Services["mailpit"]
	mailCatcher := cfg.Shared.Mail && !ownMail && !ownMailpit

	type built struct {
		name    string
		root    string
		volumes int
	}
	var fromSource []built
	for _, name := range names {
		svc := cfg.Services[name]
		note := func(format string, args ...any) {
			plan.Notes = append(plan.Notes, Note{Service: name, Message: fmt.Sprintf(format, args...)})
		}
		var cs composeService
		root, binds, named := mounts(svc.Volumes, projectDir)
		switch {
		case root != "":
			cs.Build = &composeBuild{Context: root}
			fromSource = append(fromSource, built{name, root, len(named)})
			dev := []string{}
			if svc.Dockerfile != "" {
				dev = append(dev, svc.Dockerfile)
			}
			if svc.Image != "" {
				dev = append(dev, "the image "+svc.Image)
			}
			if svc.Command != "" {
				dev = append(dev, "the command")
			}
			if len(dev) > 0 {
				note("built from %s for production; %s from the local setup %s not used", displayRoot(root), strings.Join(dev, " and "), isOrAre(len(dev)))
			} else {
				note("built from %s for production", displayRoot(root))
			}
		case svc.Dockerfile != "":
			cs.Build = &composeBuild{Context: ".", Dockerfile: svc.Dockerfile}
			cs.Command = svc.Command
		case svc.Image != "":
			cs.Image = svc.Image
			cs.Command = svc.Command
		default:
			note("has neither an image nor a Dockerfile and is left out")
			continue
		}
		for _, b := range binds {
			note("the folder mount %s is left out: put the files into the image, or use a disk", b)
		}
		cs.Volumes = named

		if r := svc.Routing; r != nil {
			port := r.Port
			if port == 0 && (r.Protocol == "" || r.Protocol == "http" || r.Protocol == "https") {
				port = 80
			}
			if port > 0 {
				cs.Ports = []string{fmt.Sprintf("%d:%d", port, port)}
			}
		}

		env := map[string]string{}
		for k, v := range cfg.Environment {
			env[k] = v
		}
		for k, v := range svc.Environment {
			env[k] = v
		}
		if svc.OpEnv != "" {
			note("the variables of the 1Password Environment %s are not included: set them with `zdev 0ploy env add`", svc.OpEnv)
		}
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := env[k]
			switch {
			case strings.HasPrefix(v, "op-env://") || strings.HasPrefix(v, "op://"):
				if cs.Environment == nil {
					cs.Environment = map[string]*string{}
				}
				cs.Environment[k] = nil
				note("%s comes from 1Password and is asked for on the first publish (--set %s__%s=...)", k, name, k)
				continue
			case devModes[k] && devModeValues[strings.ToLower(v)]:
				note("%s=%s is a dev setting and left out", k, v)
				continue
			case debugFlags[k] && truthy[strings.ToLower(v)]:
				note("%s=%s is a dev setting and left out", k, v)
				continue
			case domain != "" && strings.Contains(v, domain):
				note("%s points at the local domain %s and is left out: set it to the deployment's address", k, domain)
				continue
			case strings.Contains(v, projectDir):
				note("%s holds a path on this machine and is left out", k)
				continue
			case mailCatcher && (localMailHost.MatchString(v) || (strings.HasSuffix(k, "PORT") && v == mailCatcherPort)):
				note("%s points at zdev's local mail catcher and is left out: set your mail server", k)
				continue
			}
			if cs.Environment == nil {
				cs.Environment = map[string]*string{}
			}
			// zdev has substituted every ${VAR}; a `$` left is literal,
			// which compose writes as `$$`.
			escaped := strings.ReplaceAll(v, "$", "$$")
			cs.Environment[k] = &escaped
		}
		out.Services[name] = cs
	}

	if len(out.Services) == 0 {
		return nil, fmt.Errorf("the project has no service 0ploy can publish")
	}
	if len(cfg.Services) == 1 && len(fromSource) == 1 && fromSource[0].root == "." && fromSource[0].volumes == 0 {
		app := fromSource[0].name
		plan.App = app
		for k := range out.Services[app].Environment {
			plan.AppEnv = append(plan.AppEnv, k)
		}
		sort.Strings(plan.AppEnv)
	}

	b, err := yaml.Marshal(out)
	if err != nil {
		return nil, err
	}
	plan.Compose = b
	return plan, nil
}

// mounts sorts a service's volumes: the shortest bind mount inside the
// project is the folder the service is built from (root, relative to the
// project, "" when there is none), other bind mounts can't go along, and
// named volumes stay as they are (0ploy makes them disks).
func mounts(volumes []string, projectDir string) (root string, binds, named []string) {
	var sources []string
	for _, v := range volumes {
		parts := strings.SplitN(v, ":", 3)
		if len(parts) < 2 {
			continue
		}
		src := parts[0]
		if !strings.HasPrefix(src, "/") && !strings.HasPrefix(src, ".") && !strings.HasPrefix(src, "~") {
			named = append(named, parts[0]+":"+parts[1])
			continue
		}
		abs := src
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(projectDir, abs)
		}
		rel, err := filepath.Rel(projectDir, filepath.Clean(abs))
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(src, "~") {
			binds = append(binds, src+":"+parts[1])
			continue
		}
		if isSourceFolder(projectDir, rel) {
			sources = append(sources, rel)
		}
		binds = append(binds, src+":"+parts[1])
	}
	if len(sources) == 0 {
		return "", binds, named
	}
	sort.Slice(sources, func(i, j int) bool { return len(sources[i]) < len(sources[j]) })
	root = sources[0]
	// The build root itself isn't a left-out mount.
	kept := binds[:0]
	for _, b := range binds {
		src := strings.SplitN(b, ":", 2)[0]
		abs := src
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(projectDir, abs)
		}
		if rel, err := filepath.Rel(projectDir, filepath.Clean(abs)); err == nil && rel == root {
			root = rel
			continue
		}
		kept = append(kept, b)
	}
	return root, kept, named
}

// manifests mark a folder as an app's source: the files Railpack (0ploy's
// builder) detects a project by, plus a Dockerfile.
var manifests = []string{
	"package.json", "composer.json", "go.mod", "requirements.txt", "pyproject.toml", "Pipfile",
	"Gemfile", "Cargo.toml", "mix.exs", "pom.xml", "build.gradle", "build.gradle.kts", "deno.json",
	"index.html", "Dockerfile",
}

// isSourceFolder reports whether rel (inside the project) is source 0ploy
// can build: the project folder itself, or a folder holding a manifest. A
// file, or a folder of data (./data/mysql), is not.
func isSourceFolder(projectDir, rel string) bool {
	if rel == "." {
		return true
	}
	dir := filepath.Join(projectDir, rel)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return false
	}
	for _, m := range manifests {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}
	return false
}

func displayRoot(root string) string {
	if root == "." {
		return "the project folder"
	}
	return root
}

func isOrAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}
