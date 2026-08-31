package session

import (
	"claude-squad/cmd/cmd_test"
	"claude-squad/log"
	"claude-squad/session/tmux"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	log.Initialize(false)
	defer log.Close()
	os.Exit(m.Run())
}

// nullPtyFactory hands back a throwaway file instead of a real PTY.
type nullPtyFactory struct {
	t     *testing.T
	calls int
}

func (p *nullPtyFactory) Start(cmd *exec.Cmd) (*os.File, error) {
	p.calls++
	return os.OpenFile(filepath.Join(p.t.TempDir(), "pty"), os.O_CREATE|os.O_RDWR, 0644)
}

func (p *nullPtyFactory) Close() {}

// When the tmux server dies between runs, every session goes with it while the worktree
// and branch survive on disk. Restoring such an instance must park it as Paused so the
// user can resume it. Returning an error instead is not an option: LoadInstances aborts on
// the first failure, so one dead session would hide every other instance.
// See https://github.com/smtg-ai/claude-squad/issues/216.
func TestStartPausesInstanceWhenTmuxSessionNoLongerExists(t *testing.T) {
	ptyFactory := &nullPtyFactory{t: t}
	cmdExec := cmd_test.MockCmdExec{
		RunFunc: func(cmd *exec.Cmd) error {
			if strings.Contains(cmd.String(), "has-session") {
				return fmt.Errorf("can't find session")
			}
			return nil
		},
	}

	instance, err := NewInstance(InstanceOptions{Title: "revived", Path: t.TempDir(), Program: "claude"})
	require.NoError(t, err)
	instance.SetTmuxSession(tmux.NewTmuxSessionWithDeps("revived", "claude", ptyFactory, cmdExec))

	require.NoError(t, instance.Start(false), "a dead tmux session is recoverable, not a startup failure")
	require.Equal(t, Paused, instance.Status)
	require.True(t, instance.Started())
	require.Zero(t, ptyFactory.calls, "should not attach to a session that does not exist")
}

// The happy path is unchanged: an instance whose session survived comes back Running.
func TestStartRestoresInstanceWhenTmuxSessionSurvives(t *testing.T) {
	ptyFactory := &nullPtyFactory{t: t}
	cmdExec := cmd_test.MockCmdExec{
		RunFunc: func(cmd *exec.Cmd) error { return nil },
	}

	instance, err := NewInstance(InstanceOptions{Title: "alive", Path: t.TempDir(), Program: "claude"})
	require.NoError(t, err)
	instance.SetTmuxSession(tmux.NewTmuxSessionWithDeps("alive", "claude", ptyFactory, cmdExec))

	require.NoError(t, instance.Start(false))
	require.Equal(t, Running, instance.Status)
	require.Equal(t, 1, ptyFactory.calls)
}

// The row used to be labelled with the branch the session was created with, so a
// rename or a checkout inside the worktree left it naming something the repo no
// longer had. Branch itself must not move: every operation the session owns —
// push, checkout, the branch it deletes on kill — keys on it.
func TestDisplayBranchPrefersTheResolvedBranch(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "session", Path: ".", Program: "echo"})
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	inst.Branch = "task-recorded"

	if got := inst.DisplayBranch(); got != "task-recorded" {
		t.Errorf("with nothing resolved, DisplayBranch() = %q, want the recorded name", got)
	}

	inst.SetCurrentBranch("TASK-5636-Vis-6")
	if got := inst.DisplayBranch(); got != "TASK-5636-Vis-6" {
		t.Errorf("DisplayBranch() = %q, want the resolved branch", got)
	}
	if inst.Branch != "task-recorded" {
		t.Errorf("Branch = %q, want it left alone — operations key on it", inst.Branch)
	}

	// "" is what an unresolvable HEAD reports (detached, worktree gone, never
	// started). It must fall back rather than blank the row's identity.
	inst.SetCurrentBranch("")
	if got := inst.DisplayBranch(); got != "task-recorded" {
		t.Errorf("after an unresolvable HEAD, DisplayBranch() = %q, want the recorded name", got)
	}
}

// An instance that never started has no worktree to read a HEAD from.
func TestResolveCurrentBranchOnAnUnstartedInstance(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "session", Path: ".", Program: "echo"})
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	if got := inst.ResolveCurrentBranch(); got != "" {
		t.Errorf("ResolveCurrentBranch() = %q, want \"\"", got)
	}
}

// A session that runs in the repository itself must never acquire a worktree.
// Cleanup() force-removes the worktree and deletes its branch, so a GitWorktree
// rooted at the user's own checkout would make `D` destroy it — this is the one
// property the whole feature rests on.
func TestNoWorktreeSessionNeverBuildsAWorktree(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "scratch", Path: ".", Program: "echo", NoWorktree: true})
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	if !inst.NoWorktree() {
		t.Fatal("NoWorktree() should report the option it was constructed with")
	}
	if _, err := inst.GetGitWorktree(); err == nil {
		t.Error("GetGitWorktree should refuse rather than hand back a nil worktree")
	}

	// Kill is nil-safe, so it must not report an error for a session that never
	// started and has nothing to clean up.
	if err := inst.Kill(); err != nil {
		t.Errorf("Kill on an unstarted worktree-less instance: %v", err)
	}
}

// The flag has to survive a reload, and it is stored rather than inferred from
// an empty worktree: a rebuilt GitWorktree would point every worktree operation
// at a path derived from the repository.
func TestNoWorktreeSurvivesSerialization(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "scratch", Path: ".", Program: "echo", NoWorktree: true})
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}

	data := inst.ToInstanceData()
	if !data.NoWorktree {
		t.Fatal("ToInstanceData dropped the flag")
	}

	restored, err := FromInstanceData(data)
	if err != nil {
		t.Fatalf("FromInstanceData: %v", err)
	}
	if !restored.NoWorktree() {
		t.Error("the flag did not survive the round trip")
	}
	if restored.gitWorktree != nil {
		t.Error("a worktree was rebuilt for a session that must never have one")
	}
	if got := restored.ComputeDiffNumstat(); got != nil {
		t.Errorf("ComputeDiffNumstat = %v, want nil — there is no isolated change set", got)
	}
}

// Pause commits the worktree and removes it; Resume rebuilds it. Both would be
// acting on the user's own checkout here, so both refuse rather than panic on
// the nil worktree.
func TestNoWorktreeSessionRefusesPauseAndResume(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "scratch", Path: ".", Program: "echo", NoWorktree: true})
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	inst.started = true

	if err := inst.Pause(); err == nil {
		t.Error("Pause should refuse a worktree-less session")
	}
	inst.SetStatus(Paused)
	if err := inst.Resume(); err == nil {
		t.Error("Resume should refuse a worktree-less session")
	}
}
