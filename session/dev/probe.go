package dev

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"adroit/config"
	"adroit/log"
)

// LampState is what one readiness check currently reports.
type LampState int

const (
	// LampPending is a check that has not passed yet and is still expected to.
	LampPending LampState = iota
	// LampUp is a check that passed.
	LampUp
	// LampDown is a check that failed for a reason worth showing.
	LampDown
)

// Lamp is one check's current verdict.
type Lamp struct {
	Name   string
	State  LampState
	Detail string
}

// Up reports whether every lamp passed.
func Up(lamps []Lamp) bool {
	if len(lamps) == 0 {
		return false
	}
	for _, l := range lamps {
		if l.State != LampUp {
			return false
		}
	}
	return true
}

const probeTimeout = 1500 * time.Millisecond

// probeClient deliberately does not follow redirects: a 302 proves the server is
// answering, which is all an "is it listening" check is asking.
var probeClient = &http.Client{
	Timeout: probeTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// probe runs one check against a stack rooted at worktree.
func probe(c config.DevCheck, worktree string) Lamp {
	lamp := Lamp{Name: c.Name}

	switch c.Type {
	case "tcp":
		conn, err := net.DialTimeout("tcp", c.Target, probeTimeout)
		if err != nil {
			lamp.State = LampPending
			lamp.Detail = "not listening"
			return lamp
		}
		_ = conn.Close()
	case "http":
		resp, err := probeClient.Get(c.Target)
		if err != nil {
			lamp.State = LampPending
			lamp.Detail = "no response"
			return lamp
		}
		_ = resp.Body.Close()
		// ExpectStatus zero accepts any response: a 401 or a 404 proves a server
		// is answering as well as a 200 does, and most dev routes are authed.
		if c.ExpectStatus != 0 && resp.StatusCode != c.ExpectStatus {
			lamp.State = LampPending
			lamp.Detail = fmt.Sprintf("HTTP %d, want %d", resp.StatusCode, c.ExpectStatus)
			return lamp
		}
	default:
		lamp.State = LampDown
		lamp.Detail = fmt.Sprintf("unknown check type %q", c.Type)
		return lamp
	}

	// Something is answering. Whether it is OUR something is a separate question,
	// and the one that matters after a switch: the previous worktree's server
	// holds the same port and answers exactly the same way.
	if c.OwnCwd && worktree != "" {
		owner, err := portOwnerCwd(c.Target)
		switch {
		case err != nil:
			// Ownership is unverifiable here, not violated. Reporting the port as
			// down would be a lie; reporting it up silently would hide the one
			// thing this check exists for. Say so.
			lamp.State = LampUp
			lamp.Detail = "up (owner unknown)"
			return lamp
		case owner == "":
			lamp.State = LampPending
			lamp.Detail = "listening, owner not resolved yet"
			return lamp
		case !isUnder(owner, worktree):
			lamp.State = LampDown
			lamp.Detail = "held by another worktree: " + shorten(owner)
			return lamp
		}
	}

	lamp.State = LampUp
	lamp.Detail = "up"
	return lamp
}

// ssPidRe pulls the pid out of an `ss` users: field, e.g. users:(("node",pid=8123,fd=20)).
var ssPidRe = regexp.MustCompile(`pid=(\d+)`)

var (
	ssOnce    sync.Once
	ssPath    string
	ssMissing bool
)

// portOwnerCwd returns the working directory of the process listening on target,
// or "" when nothing could be attributed. target is host:port, or a URL.
func portOwnerCwd(target string) (string, error) {
	port := portOf(target)
	if port == "" {
		return "", fmt.Errorf("cannot read a port out of %q", target)
	}

	ssOnce.Do(func() {
		path, err := exec.LookPath("ss")
		if err != nil {
			ssMissing = true
			log.WarningLog.Printf("dev stack: `ss` not on PATH, port ownership cannot be verified: %v", err)
			return
		}
		ssPath = path
	})
	if ssMissing {
		return "", fmt.Errorf("ss unavailable")
	}

	// -H drops the header, -n keeps ports numeric, -p names the owning process.
	out, err := exec.Command(ssPath, "-ltnpH").Output()
	if err != nil {
		return "", fmt.Errorf("ss: %w", err)
	}

	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		// Local address is the 4th column: State Recv-Q Send-Q Local Peer [users]
		if len(fields) < 4 || portOf(fields[3]) != port {
			continue
		}
		m := ssPidRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		cwd, err := os.Readlink("/proc/" + m[1] + "/cwd")
		if err != nil {
			// A process we cannot read is one we cannot attribute; keep looking,
			// since a port can be bound on several addresses by several pids.
			continue
		}
		return cwd, nil
	}
	return "", nil
}

// portOf extracts the port from host:port, [::1]:port or a URL.
func portOf(s string) string {
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
		if j := strings.IndexAny(s, "/?#"); j >= 0 {
			s = s[:j]
		}
	}
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return ""
	}
	port := s[i+1:]
	if port == "" || strings.ContainsAny(port, "*%") {
		return ""
	}
	return port
}

// isUnder reports whether path is worktree or sits inside it. The client dev
// server runs in <worktree>/client, so a prefix match is the right test -- but a
// component-wise one, or /repo would match /repo-backup.
func isUnder(path, worktree string) bool {
	path = filepath.Clean(path)
	worktree = filepath.Clean(worktree)
	if path == worktree {
		return true
	}
	rel, err := filepath.Rel(worktree, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// shorten trims a path to its last two components for display.
func shorten(p string) string {
	parts := strings.Split(filepath.Clean(p), string(filepath.Separator))
	if len(parts) <= 2 {
		return p
	}
	return ".../" + filepath.Join(parts[len(parts)-2:]...)
}
