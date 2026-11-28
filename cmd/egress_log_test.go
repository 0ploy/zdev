package cmd

import (
	"strings"
	"testing"

	"github.com/0ploy/zdev/internal/agent"
)

func TestEgressLogReportsRejectedTokens(t *testing.T) {
	req := func(cred string, status int, swapped bool) agent.EgressEntry {
		return agent.EgressEntry{Host: cred + ".example", Port: 443, Credential: cred, Request: "GET /", Status: status, Swapped: swapped}
	}
	l := &egressLog{hosts: map[string]int{}, refused: map[string]string{}, rejected: map[string]string{}}
	l.record(req("expired", 200, true))
	l.record(req("expired", 401, true)) // the last answer counts
	l.record(req("recovered", 401, true))
	l.record(req("recovered", 200, true))
	l.record(req("anonymous", 401, false)) // git's first request, without the token
	l.record(req("failed", 0, true))
	l.record(req("forbidden", 403, true)) // a scope problem, not an expired token

	s := l.summary()
	if !strings.Contains(s, "expired (by expired.example)") {
		t.Errorf("summary doesn't name the rejected credential:\n%s", s)
	}
	for _, cred := range []string{"recovered", "anonymous", "failed", "forbidden"} {
		if strings.Contains(s, cred) {
			t.Errorf("summary names %s:\n%s", cred, s)
		}
	}
}
