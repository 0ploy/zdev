package mutagen

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Mutagen wraps mutagen operations for file synchronization
type Mutagen struct {
	binaryPath string
}

// New creates a new Mutagen wrapper with the given binary path
func New(binaryPath string) *Mutagen {
	return &Mutagen{binaryPath: binaryPath}
}

// Daemon management

// EnsureDaemon ensures the mutagen daemon is running, starting it if necessary
func (m *Mutagen) EnsureDaemon(ctx context.Context) error {
	if m.IsDaemonRunning(ctx) {
		return nil
	}

	// Start the daemon
	_, err := m.run(ctx, "daemon", "start")
	if err != nil {
		return fmt.Errorf("failed to start mutagen daemon: %w", err)
	}

	return nil
}

// IsDaemonRunning checks if the mutagen daemon is running
func (m *Mutagen) IsDaemonRunning(ctx context.Context) bool {
	// Try to list sessions - this fails if daemon is not running
	cmd := exec.CommandContext(ctx, m.binaryPath, "sync", "list")
	err := cmd.Run()
	return err == nil
}

// Session management

// DefaultSyncMode is the Mutagen sync mode used when none is configured.
const DefaultSyncMode = "two-way-safe"

// SessionConfig defines the configuration for creating a sync session
type SessionConfig struct {
	Name     string   // Session name (e.g., sync.app.myproject.zdev)
	Alpha    string   // Local path (host filesystem)
	Beta     string   // Docker endpoint (docker://container/path)
	Ignores  []string // Paths to ignore from sync
	SyncMode string   // Mutagen sync mode; empty means DefaultSyncMode
	// Beta-side defaults stamped on NEW files/dirs only - empty string means
	// "don't pass the flag, let Mutagen use its built-in default". Changing
	// these on an existing session has no effect on already-materialized files.
	DefaultOwnerBeta         string
	DefaultGroupBeta         string
	DefaultFileModeBeta      string
	DefaultDirectoryModeBeta string
}

// syncMode returns the configured sync mode, falling back to DefaultSyncMode.
func (cfg SessionConfig) syncMode() string {
	if cfg.SyncMode == "" {
		return DefaultSyncMode
	}
	return cfg.SyncMode
}

// Hash returns a deterministic sha256 over the parts of SessionConfig that,
// if changed, require terminating and recreating the session for the change
// to take effect. Name and Alpha are intentionally excluded - those are
// session identity, not config drift. Beta is included: a session keeps the
// endpoint it was created with, so one still pointing at a service's own
// container (zdev before the sync container) has to be recreated.
func (cfg SessionConfig) Hash() string {
	ignores := append([]string(nil), cfg.Ignores...)
	sort.Strings(ignores)
	// The default sync mode hashes as empty (omitted), so sessions created
	// before the mode was configurable keep their hash and aren't recreated.
	syncMode := cfg.syncMode()
	if syncMode == DefaultSyncMode {
		syncMode = ""
	}
	payload := struct {
		Ignores                  []string
		SyncMode                 string `json:",omitempty"`
		DefaultOwnerBeta         string
		DefaultGroupBeta         string
		DefaultFileModeBeta      string
		DefaultDirectoryModeBeta string
		Beta                     string
	}{
		Beta:                     cfg.Beta,
		Ignores:                  ignores,
		SyncMode:                 syncMode,
		DefaultOwnerBeta:         cfg.DefaultOwnerBeta,
		DefaultGroupBeta:         cfg.DefaultGroupBeta,
		DefaultFileModeBeta:      cfg.DefaultFileModeBeta,
		DefaultDirectoryModeBeta: cfg.DefaultDirectoryModeBeta,
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// CreateSession creates a new sync session
func (m *Mutagen) CreateSession(ctx context.Context, cfg SessionConfig) error {
	// Ensure daemon is running
	if err := m.EnsureDaemon(ctx); err != nil {
		return err
	}

	args := []string{
		"sync", "create",
		cfg.Alpha,
		cfg.Beta,
		"--name", cfg.Name,
		"--sync-mode", cfg.syncMode(),
	}

	if cfg.DefaultOwnerBeta != "" {
		args = append(args, "--default-owner-beta", cfg.DefaultOwnerBeta)
	}
	if cfg.DefaultGroupBeta != "" {
		args = append(args, "--default-group-beta", cfg.DefaultGroupBeta)
	}
	if cfg.DefaultFileModeBeta != "" {
		args = append(args, "--default-file-mode-beta", cfg.DefaultFileModeBeta)
	}
	if cfg.DefaultDirectoryModeBeta != "" {
		args = append(args, "--default-directory-mode-beta", cfg.DefaultDirectoryModeBeta)
	}

	// Add ignores
	for _, ignore := range cfg.Ignores {
		args = append(args, "--ignore", ignore)
	}

	_, err := m.run(ctx, args...)
	if err != nil {
		return fmt.Errorf("failed to create sync session: %w", err)
	}

	return nil
}

// ResumeSession resumes a paused sync session
func (m *Mutagen) ResumeSession(ctx context.Context, name string) error {
	_, err := m.run(ctx, "sync", "resume", name)
	if err != nil {
		return fmt.Errorf("failed to resume session %s: %w", name, err)
	}
	return nil
}

// PauseSession pauses an active sync session
func (m *Mutagen) PauseSession(ctx context.Context, name string) error {
	_, err := m.run(ctx, "sync", "pause", name)
	if err != nil {
		return fmt.Errorf("failed to pause session %s: %w", name, err)
	}
	return nil
}

// TerminateSession terminates and removes a sync session
func (m *Mutagen) TerminateSession(ctx context.Context, name string) error {
	_, err := m.run(ctx, "sync", "terminate", name)
	if err != nil {
		return fmt.Errorf("failed to terminate session %s: %w", name, err)
	}
	return nil
}

// FlushSession waits for all pending sync operations to complete
func (m *Mutagen) FlushSession(ctx context.Context, name string) error {
	_, err := m.run(ctx, "sync", "flush", name)
	if err != nil {
		return fmt.Errorf("failed to flush session %s: %w", name, err)
	}
	return nil
}

// SessionExists checks if a session with the given name exists
func (m *Mutagen) SessionExists(ctx context.Context, name string) (bool, error) {
	// List sessions and check if name is present
	cmd := exec.CommandContext(ctx, m.binaryPath, "sync", "list", "--template", "{{range .}}{{.Name}}\n{{end}}")
	output, err := cmd.CombinedOutput()
	if err != nil {
		// If daemon isn't running, no sessions exist
		return false, nil
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	for _, line := range lines {
		if strings.TrimSpace(line) == name {
			return true, nil
		}
	}

	return false, nil
}

// GetSessionStatus returns the status of a session
func (m *Mutagen) GetSessionStatus(ctx context.Context, name string) (string, error) {
	// Use template to get just the status
	cmd := exec.CommandContext(ctx, m.binaryPath, "sync", "list", name, "--template", "{{range .}}{{.Status}}{{end}}")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to get session status: %w", err)
	}

	return strings.TrimSpace(string(output)), nil
}

// sessionHealthTemplate asks for everything that decides whether a session is
// actually moving files: both endpoints' connectivity, the scan and transition
// problem counts on each side, the conflict count, and the problem messages
// themselves.
const sessionHealthTemplate = "{{range .}}" +
	"{{.Alpha.Connected}}|{{.Beta.Connected}}|" +
	"{{len .Alpha.ScanProblems}}|{{len .Alpha.TransitionProblems}}|" +
	"{{len .Beta.ScanProblems}}|{{len .Beta.TransitionProblems}}|" +
	"{{len .Conflicts}}|" +
	"{{range .Alpha.ScanProblems}}host {{.Path}}: {{.Error}}; {{end}}" +
	"{{range .Alpha.TransitionProblems}}host {{.Path}}: {{.Error}}; {{end}}" +
	"{{range .Beta.ScanProblems}}container {{.Path}}: {{.Error}}; {{end}}" +
	"{{range .Beta.TransitionProblems}}container {{.Path}}: {{.Error}}; {{end}}" +
	"{{end}}"

// SessionHealthy reports whether a session is genuinely synchronizing, and if
// not, why.
//
// Connectivity alone is not enough, and neither is a successful flush. A
// session whose beta endpoint cannot WRITE - an image running as a non-root
// user against a root-owned directory, say - reports both endpoints connected,
// a status of "Watching for changes", and flushes without error, while every
// file it failed to create sits in TransitionProblems and the container's
// directory stays empty. Measured on nginx-unprivileged. So scan problems,
// transition problems and conflicts all count against health, and their
// messages come back with the verdict: "container marker: unable to create
// file: permission denied" is something a user can act on.
//
// known is false when the state could not be determined at all (mutagen
// errored, or a future version changed the listing model). Callers treat that
// as "no opinion" rather than "unhealthy", so a probe that stops working
// degrades to the previous flush-only behaviour instead of blocking every
// service from starting.
func (m *Mutagen) SessionHealthy(ctx context.Context, name string) (healthy bool, detail string, known bool) {
	cmd := exec.CommandContext(ctx, m.binaryPath, "sync", "list", name, "--template", sessionHealthTemplate)
	output, err := cmd.Output()
	if err != nil {
		return false, "", false
	}

	parts := strings.SplitN(string(output), "|", 8)
	if len(parts) != 8 {
		return false, "", false
	}

	for _, connected := range parts[:2] {
		if connected == "false" {
			return false, "endpoint not connected", true
		}
		if connected != "true" {
			return false, "", false
		}
	}

	problems := 0
	for _, count := range parts[2:7] {
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if err != nil {
			return false, "", false
		}
		problems += n
	}
	if problems == 0 {
		return true, "", true
	}

	return false, strings.TrimSuffix(strings.TrimSpace(parts[7]), ";"), true
}

// run executes a mutagen command and returns the output
func (m *Mutagen) run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, m.binaryPath, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if len(output) > 0 {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
		}
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// Built-in ignores that are always applied
var BuiltinIgnores = []string{
	".git",
	".DS_Store",
}

// MergeIgnores combines built-in ignores with user-provided ignores
func MergeIgnores(userIgnores []string) []string {
	seen := make(map[string]bool)
	var result []string

	// Add built-in ignores first
	for _, ignore := range BuiltinIgnores {
		if !seen[ignore] {
			seen[ignore] = true
			result = append(result, ignore)
		}
	}

	// Add user ignores
	for _, ignore := range userIgnores {
		if !seen[ignore] {
			seen[ignore] = true
			result = append(result, ignore)
		}
	}

	return result
}

// Conflicts returns the paths (relative to the session root) that the
// session holds as conflicts: changed on both sides, so neither is synced.
func (m *Mutagen) Conflicts(ctx context.Context, name string) ([]string, error) {
	out, err := m.run(ctx, "sync", "list", name, "--template", "{{json .}}")
	if err != nil {
		return nil, err
	}
	return parseConflicts([]byte(out))
}

func parseConflicts(data []byte) ([]string, error) {
	type change struct {
		Path string `json:"path"`
	}
	var sessions []struct {
		Conflicts []struct {
			Root         string   `json:"root"`
			AlphaChanges []change `json:"alphaChanges"`
			BetaChanges  []change `json:"betaChanges"`
		} `json:"conflicts"`
	}
	if err := json.Unmarshal(data, &sessions); err != nil {
		return nil, fmt.Errorf("reading the session's conflicts: %w", err)
	}
	seen := map[string]bool{}
	var paths []string
	for _, s := range sessions {
		for _, c := range s.Conflicts {
			for _, ch := range append(c.AlphaChanges, c.BetaChanges...) {
				p := ch.Path
				if p == "" {
					p = c.Root
				}
				if p != "" && !seen[p] {
					seen[p] = true
					paths = append(paths, p)
				}
			}
		}
	}
	sort.Strings(paths)
	return paths, nil
}
