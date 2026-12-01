package publish

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/0ploy/zdev/internal/config"
)

const testDomain = "zdev.test"

// load reads a project in testdata the way zdev does, merged and substituted.
func load(t *testing.T, dir string) (*config.ProjectConfig, string) {
	t.Helper()
	t.Setenv("ZDEV_DOMAIN", testDomain)
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadProject(abs)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, abs
}

func convert(t *testing.T, cfg *config.ProjectConfig, dir string) (*Plan, composeFile) {
	t.Helper()
	plan, err := Convert(cfg, dir, testDomain)
	if err != nil {
		t.Fatal(err)
	}
	var out composeFile
	if err := yaml.Unmarshal(plan.Compose, &out); err != nil {
		t.Fatalf("compose doesn't parse: %v\n%s", err, plan.Compose)
	}
	return plan, out
}

func env(s composeService) map[string]string {
	out := map[string]string{}
	for k, v := range s.Environment {
		if v == nil {
			out[k] = "<ask>"
		} else {
			out[k] = *v
		}
	}
	return out
}

func notesText(p *Plan) string {
	var b strings.Builder
	for _, n := range p.Notes {
		b.WriteString(n.Service + ": " + n.Message + "\n")
	}
	return b.String()
}

// The official templates: each is either an app (one service built from the
// folder) or a stack, without anything that only exists locally.
func TestConvertTemplates(t *testing.T) {
	cases := []struct {
		template string
		app      string
		services map[string]composeService
		env      map[string]map[string]string
		notes    []string
	}{
		{
			template: "nuxt4", app: "app",
			services: map[string]composeService{"app": {Build: &composeBuild{Context: "."}, Ports: []string{"3000:3000"}}},
			env:      map[string]map[string]string{"app": {"HOST": "0.0.0.0", "PORT": "3000"}},
			notes:    []string{"NODE_ENV=development is a dev setting", ".zdev/Dockerfile from the local setup is not used"},
		},
		{
			template: "express", app: "app",
			services: map[string]composeService{"app": {Build: &composeBuild{Context: "."}, Ports: []string{"3000:3000"}}},
			env:      map[string]map[string]string{"app": {"COREPACK_ENABLE_DOWNLOAD_PROMPT": "0", "PORT": "3000"}},
			notes:    []string{"the image node:22-alpine and the command from the local setup are not used"},
		},
		{
			template: "symfony", app: "app",
			services: map[string]composeService{"app": {Build: &composeBuild{Context: "."}, Ports: []string{"8000:8000"}}},
			env:      map[string]map[string]string{"app": {"SYMFONY_TRUSTED_PROXIES": "private_ranges"}},
			notes:    []string{"APP_ENV=dev is a dev setting"},
		},
		{
			template: "sylius",
			services: map[string]composeService{
				"app": {Build: &composeBuild{Context: "."}, Ports: []string{"80:80"}},
				"db":  {Image: "mysql:8.0", Volumes: []string{"db_data:/var/lib/mysql"}},
			},
			env: map[string]map[string]string{
				"app": {
					"APP_SECRET":               "sylius-dev-secret-change-me",
					"COMPOSER_ALLOW_SUPERUSER": "1",
					"DATABASE_URL":             "mysql://root:sylius@db:3306/sylius?serverVersion=8.0&charset=utf8mb4",
					"SYMFONY_TRUSTED_PROXIES":  "private_ranges",
				},
				"db": {"MYSQL_DATABASE": "sylius", "MYSQL_ROOT_PASSWORD": "sylius"},
			},
			notes: []string{"MAILER_DSN points at zdev's local mail catcher"},
		},
		{
			template: "shopware",
			services: map[string]composeService{
				"app": {Build: &composeBuild{Context: "."}, Ports: []string{"80:80"}},
				"db":  {Image: "mariadb:11.4", Volumes: []string{"db_data:/var/lib/mysql"}},
			},
			notes: []string{"APP_URL points at the local domain", "APP_DEBUG=1 is a dev setting", "MAILER_DSN points at zdev's local mail catcher"},
		},
	}
	for _, c := range cases {
		t.Run(c.template, func(t *testing.T) {
			dir := filepath.Join("testdata", c.template)
			cfg, abs := load(t, dir)
			plan, out := convert(t, cfg, abs)
			if plan.App != c.app {
				t.Errorf("App = %q, want %q", plan.App, c.app)
			}
			for name, want := range c.services {
				got, ok := out.Services[name]
				if !ok {
					t.Fatalf("service %s missing:\n%s", name, plan.Compose)
				}
				if !reflect.DeepEqual(got.Build, want.Build) || got.Image != want.Image ||
					!reflect.DeepEqual(got.Ports, want.Ports) || !reflect.DeepEqual(got.Volumes, want.Volumes) {
					t.Errorf("service %s:\n%s", name, plan.Compose)
				}
				if got.Command != "" {
					t.Errorf("service %s keeps the dev command %q", name, got.Command)
				}
			}
			for name, want := range c.env {
				if got := env(out.Services[name]); !reflect.DeepEqual(got, want) {
					t.Errorf("%s env = %v, want %v", name, got, want)
				}
			}
			for _, n := range c.notes {
				if !strings.Contains(notesText(plan), n) {
					t.Errorf("no note %q in:\n%s", n, notesText(plan))
				}
			}
			for name, s := range out.Services {
				for k, v := range env(s) {
					if strings.Contains(v, testDomain) || strings.Contains(v, abs) {
						t.Errorf("%s: %s=%s reached the compose file", name, k, v)
					}
				}
			}
		})
	}
}

func project(t *testing.T, yamlText string) (*config.ProjectConfig, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".zdev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".zdev", "config.yaml"), []byte(yamlText), 0o644); err != nil {
		t.Fatal(err)
	}
	return load(t, dir)
}

func TestConvertSecretsAreAskedForNeverResolved(t *testing.T) {
	cfg, dir := project(t, `name: p
services:
  app:
    image: node:22
    volumes: ["${PROJECTPATH}:/app"]
    op-env: abc123
    environment:
      STRIPE_KEY: op-env://abc123/STRIPE_KEY
      DB_PASSWORD: op://vault/item/password
`)
	plan, out := convert(t, cfg, dir)
	got := env(out.Services["app"])
	if got["STRIPE_KEY"] != "<ask>" || got["DB_PASSWORD"] != "<ask>" {
		t.Fatalf("env = %v, want both asked for", got)
	}
	if strings.Contains(string(plan.Compose), "op") && strings.Contains(string(plan.Compose), "vault") {
		t.Fatalf("a reference reached the compose file:\n%s", plan.Compose)
	}
	if !strings.Contains(notesText(plan), "--set app__STRIPE_KEY=") || !strings.Contains(notesText(plan), "1Password Environment abc123") {
		t.Fatalf("notes:\n%s", notesText(plan))
	}
}

func TestConvertEscapesLiteralDollars(t *testing.T) {
	cfg, dir := project(t, `name: p
services:
  app:
    image: node:22
    volumes: ["./:/app"]
    environment:
      HASH: '$2y$10$abc'
`)
	plan, _ := convert(t, cfg, dir)
	// zdev passes a $ through as it is; compose reads a literal $ as $$.
	if !strings.Contains(string(plan.Compose), "$$2y$$10$$abc") {
		t.Fatalf("compose:\n%s", plan.Compose)
	}
}

func TestConvertBuildRootAndOtherMounts(t *testing.T) {
	cfg, dir := project(t, `name: p
services:
  db:
    image: mysql:8.4
    volumes:
      - ./data/mysql:/var/lib/mysql
  web:
    image: node:22
    volumes:
      - ./apps/web:/app
      - ./apps/web/storage:/app/storage
      - /etc/hosts:/etc/hosts:ro
      - uploads:/app/uploads
    routing:
      port: 3000
  cache:
    image: redis:7
    command: redis-server --appendonly yes
    volumes:
      - ./redis.conf:/etc/redis.conf
`)
	for _, f := range []string{"apps/web/package.json", "redis.conf", "data/mysql/ibdata1"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plan, out := convert(t, cfg, dir)
	if db := out.Services["db"]; db.Image != "mysql:8.4" || db.Build != nil {
		t.Fatalf("a data folder made db a build:\n%s", plan.Compose)
	}
	web := out.Services["web"]
	if web.Build == nil || web.Build.Context != "apps/web" || !reflect.DeepEqual(web.Volumes, []string{"uploads:/app/uploads"}) {
		t.Fatalf("web:\n%s", plan.Compose)
	}
	cache := out.Services["cache"]
	if cache.Image != "redis:7" || cache.Command != "redis-server --appendonly yes" || len(cache.Volumes) != 0 {
		t.Fatalf("cache:\n%s", plan.Compose)
	}
	notes := notesText(plan)
	for _, want := range []string{"./apps/web/storage:/app/storage is left out", "/etc/hosts:/etc/hosts is left out", "./redis.conf:/etc/redis.conf is left out", "./data/mysql:/var/lib/mysql is left out"} {
		if !strings.Contains(notes, want) {
			t.Errorf("no note %q in:\n%s", want, notes)
		}
	}
	if plan.App != "" {
		t.Errorf("two services publish as a stack, got App %q", plan.App)
	}
}

func TestConvertAppNeedsTheProjectFolder(t *testing.T) {
	for name, text := range map[string]string{
		"subfolder":    "name: p\nservices:\n  app:\n    image: node:22\n    volumes: [\"./web:/app\"]\n",
		"named volume": "name: p\nservices:\n  app:\n    image: node:22\n    volumes: [\"./:/app\", \"data:/data\"]\n",
		"image only":   "name: p\nservices:\n  app:\n    image: nginx:1.29\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, dir := project(t, text)
			if plan, _ := convert(t, cfg, dir); plan.App != "" {
				t.Fatalf("App = %q, want a stack", plan.App)
			}
		})
	}
}

func TestConvertKeepsAProjectsOwnMailService(t *testing.T) {
	cfg, dir := project(t, `name: p
shared:
  mail: true
services:
  app:
    image: node:22
    volumes: ["./:/app"]
    environment:
      SMTP_HOST: mail
  mail:
    image: axllent/mailpit:v1.29
`)
	_, out := convert(t, cfg, dir)
	if env(out.Services["app"])["SMTP_HOST"] != "mail" {
		t.Fatalf("SMTP_HOST was dropped although mail is the project's own service")
	}
}
