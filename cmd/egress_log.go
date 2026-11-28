package cmd

// The egress log of an agent session: every connection the sandbox made
// through the proxy, one line each, in ~/.zdev/agent/logs/<project>/, and a
// summary when the session ends.

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/0ploy/zdev/internal/agent"
	"github.com/0ploy/zdev/internal/config"
)

type egressLog struct {
	mu      sync.Mutex
	path    string
	f       *os.File
	hosts   map[string]int    // allowed connections per host
	refused map[string]string // host -> reason code
	// rejected holds the credentials whose token a host last answered with
	// 401: expired or revoked, most likely.
	rejected map[string]string // credential -> host
}

// egressLogKeep is how long session logs are kept.
const egressLogKeep = 30 * 24 * time.Hour

// newEgressLog opens the session's log (best effort: without a file the
// summary still works), after removing every project's logs older than
// egressLogKeep.
func newEgressLog(project, sessionID string) *egressLog {
	l := &egressLog{hosts: map[string]int{}, refused: map[string]string{}, rejected: map[string]string{}}
	logs := filepath.Join(config.GetZdevHome(), "agent", "logs")
	old, _ := filepath.Glob(filepath.Join(logs, "*", "*.log"))
	for _, f := range old {
		if fi, err := os.Stat(f); err == nil && time.Since(fi.ModTime()) > egressLogKeep {
			_ = os.Remove(f)
		}
	}
	dir := filepath.Join(logs, project)
	if err := os.MkdirAll(dir, 0o700); err == nil {
		l.path = filepath.Join(dir, time.Now().Format("20060102-150405")+"-"+sessionID+".log")
		l.f, _ = os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	}
	return l
}

func (l *egressLog) record(e agent.EgressEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case e.Request != "":
		// One request on an intercepted connection; the connection is counted
		// below. Only requests that carried the token say something about it
		// (git asks without one first and gets a 401), and the last answer
		// counts: a token can expire during the session.
		switch {
		case !e.Swapped || e.Status == 0:
		case e.Status == 401:
			l.rejected[e.Credential] = e.Host
		case e.Status < 400:
			delete(l.rejected, e.Credential)
		}
	case e.Refused != "":
		l.refused[e.Host] = e.Refused
	default:
		l.hosts[e.Host]++
	}
	if l.f != nil {
		status := fmt.Sprintf("ok up=%d down=%d", e.Up, e.Down)
		switch {
		case e.Request != "":
			status = "request " + e.Request
		case e.Refused != "":
			status = "refused " + e.Refused + ": " + e.Detail
		}
		if e.Credential != "" {
			status += " [credential " + e.Credential + "]"
		}
		fmt.Fprintf(l.f, "%s %s:%d %s\n", e.Time.Format(time.RFC3339), e.Host, e.Port, status)
	}
}

// summary is one paragraph for the end of the session.
func (l *egressLog) summary() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hosts) == 0 && len(l.refused) == 0 && len(l.rejected) == 0 {
		return ""
	}
	hosts := make([]string, 0, len(l.hosts))
	for h := range l.hosts {
		hosts = append(hosts, h)
	}
	sort.Slice(hosts, func(i, j int) bool { return l.hosts[hosts[i]] > l.hosts[hosts[j]] })
	shown := hosts
	if len(shown) > 8 {
		shown = shown[:8]
	}
	s := fmt.Sprintf("Egress: %d host(s): %s", len(hosts), strings.Join(shown, ", "))
	if len(hosts) > len(shown) {
		s += ", ..."
	}
	if len(l.refused) > 0 {
		var r []string
		for h, why := range l.refused {
			r = append(r, h+" ("+why+")")
		}
		sort.Strings(r)
		s += fmt.Sprintf("\nRefused: %s", strings.Join(r, ", "))
	}
	if len(l.rejected) > 0 {
		var r []string
		for cred, host := range l.rejected {
			r = append(r, cred+" (by "+host+")")
		}
		sort.Strings(r)
		s += fmt.Sprintf("\nToken rejected (401), expired or revoked? %s: check with `zdev agent credentials test <name>`", strings.Join(r, ", "))
	}
	if l.path != "" {
		s += "\nLog: " + l.path
	}
	return s
}

func (l *egressLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
}
