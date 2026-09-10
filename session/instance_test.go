package session

import (
	"adroit/cmd/cmd_test"
	"adroit/log"
	"adroit/session/git"
	"adroit/session/tmux"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if got := restored.ComputeDiffNumstat(true); got != nil {
		t.Errorf("ComputeDiffNumstat = %v, want nil — there is no isolated change set", got)
	}
}

// recordingPtyFactory records the commands it is asked to start, and reports the
// tmux session as existing once new-session has run.
type recordingPtyFactory struct {
	t       *testing.T
	cmds    []string
	created bool
}

func (p *recordingPtyFactory) Start(cmd *exec.Cmd) (*os.File, error) {
	p.cmds = append(p.cmds, cmd.String())
	if strings.Contains(cmd.String(), "new-session") {
		p.created = true
	}
	return os.OpenFile(filepath.Join(p.t.TempDir(), "pty"), os.O_CREATE|os.O_RDWR, 0644)
}

func (p *recordingPtyFactory) Close() {}

// Pause commits the worktree and removes it, so it refuses a worktree-less
// session: there is nothing of the session's own to pause, and the alternative
// is committing and removing the user's own checkout.
//
// Resume is the asymmetric half. Such a session never reaches Paused by the
// user's hand -- it gets there only when Start could not restore its tmux
// session (a reboot, a crash, `tmux kill-server`) -- and resuming it is exactly
// one thing: put a session back in the repository. Refusing there left the row
// permanently dead: not attachable, not resumable, only killable.
func TestNoWorktreeSessionRefusesPauseButResumes(t *testing.T) {
	newPausedRepoSession := func(t *testing.T, repo string) (*Instance, *recordingPtyFactory) {
		ptyFactory := &recordingPtyFactory{t: t}
		cmdExec := cmd_test.MockCmdExec{
			RunFunc: func(cmd *exec.Cmd) error {
				if strings.Contains(cmd.String(), "has-session") && !ptyFactory.created {
					return fmt.Errorf("can't find session")
				}
				return nil
			},
		}

		inst, err := NewInstance(InstanceOptions{
			Title: "scratch", Path: repo, Program: "echo", NoWorktree: true,
		})
		require.NoError(t, err)
		inst.SetTmuxSession(tmux.NewTmuxSessionWithDeps("scratch", "echo", ptyFactory, cmdExec))
		inst.started = true
		inst.SetStatus(Paused)
		return inst, ptyFactory
	}

	t.Run("pause is refused", func(t *testing.T) {
		inst, err := NewInstance(InstanceOptions{
			Title: "scratch", Path: ".", Program: "echo", NoWorktree: true,
		})
		require.NoError(t, err)
		inst.started = true

		require.Error(t, inst.Pause(), "Pause should refuse a worktree-less session")
	})

	t.Run("resume starts a session in the repository itself", func(t *testing.T) {
		repo := t.TempDir()
		inst, ptyFactory := newPausedRepoSession(t, repo)

		require.NoError(t, inst.Resume())
		require.Equal(t, Running, inst.Status)
		require.NotEmpty(t, ptyFactory.cmds)
		require.Contains(t, ptyFactory.cmds[0], "new-session")
		require.Contains(t, ptyFactory.cmds[0], repo,
			"the session runs in the repository, not in a worktree")
	})

	t.Run("resume reattaches when the session is somehow still there", func(t *testing.T) {
		inst, ptyFactory := newPausedRepoSession(t, t.TempDir())
		// Start refuses a duplicate name, so reattaching is the only thing that works.
		ptyFactory.created = true

		require.NoError(t, inst.Resume())
		require.Equal(t, Running, inst.Status)
		require.Len(t, ptyFactory.cmds, 1)
		require.Contains(t, ptyFactory.cmds[0], "attach-session")
	})
}

// The just-finished mark has to be stamped on the transition into idle and
// nowhere else. The metadata tick calls SetActivity twice a second, so a stamp
// taken every time the session is merely idle would keep resetting the window and
// the mark would never expire.
func TestSetActivityStampsOnlyTheTransitionToIdle(t *testing.T) {
	inst := &Instance{}

	// Idle from the start is a session that has never worked, and has nothing to
	// announce.
	inst.SetActivity(ActivityIdle, 0)
	require.True(t, inst.DoneAt().IsZero())

	inst.SetActivity(ActivityWorking, 0)
	require.True(t, inst.DoneAt().IsZero())

	inst.SetActivity(ActivityIdle, 0)
	stamped := inst.DoneAt()
	require.False(t, stamped.IsZero())

	// Idle again on the next tick is the same finish, not a new one.
	inst.SetActivity(ActivityIdle, 0)
	require.Equal(t, stamped, inst.DoneAt())

	// Busy again clears it: a session given more work must not still be
	// announcing the end of the last turn.
	inst.SetActivity(ActivityShell, 2)
	require.True(t, inst.DoneAt().IsZero())
	require.Equal(t, 2, inst.GetBackgroundShells())
	require.Equal(t, ActivityShell, inst.GetActivity())

	inst.SetActivity(ActivityIdle, 0)
	require.False(t, inst.DoneAt().IsZero())
	inst.Acknowledge()
	require.True(t, inst.DoneAt().IsZero())
}

// The row shows how long a session has been quiet, which needs a stamp that
// outlives the acknowledgement doneAt does not: a finish you have already
// looked at is still a session that has done nothing for an hour.
func TestLastActiveOutlivesTheFinishMark(t *testing.T) {
	inst := &Instance{Title: "a-session", Path: t.TempDir(), Program: "echo", noWorktree: true}
	require.True(t, inst.LastActiveAt().IsZero(), "a session that has done nothing claims no age")

	inst.SetActivity(ActivityWorking, 0)
	working := inst.LastActiveAt()
	require.False(t, working.IsZero())

	// Going idle is not activity, so the stamp stays where the work left it.
	inst.SetActivity(ActivityIdle, 0)
	inst.Acknowledge()
	require.Equal(t, working, inst.LastActiveAt())

	// A program whose interface cannot be read reports only through its status,
	// and a pane that moved is the one piece of evidence it is doing anything.
	inst.SetStatus(Running)
	require.True(t, inst.LastActiveAt().After(working))
	running := inst.LastActiveAt()
	inst.SetStatus(Ready)
	require.Equal(t, running, inst.LastActiveAt())

	// And it survives a restart, or every row would read as ageless for as long
	// as it took each session to do something again.
	restored, err := FromInstanceData(inst.ToInstanceData())
	require.NoError(t, err)
	require.Equal(t, running, restored.LastActiveAt())
}

// The diff is the most expensive thing the interface does -- two git
// subprocesses, measured at 20ms per session -- so what counts as stale is
// load-bearing rather than a detail.
func TestDiffStaleness(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "a", Path: ".", Program: "echo"})
	require.NoError(t, err)

	require.True(t, inst.DiffStale(time.Minute, false), "never computed")

	inst.SetDiffStats(&git.DiffStats{Added: 1}, false)
	require.False(t, inst.DiffStale(time.Minute, false))
	// Counts are in hand but the diff pane wants the text, which was not loaded.
	require.True(t, inst.DiffStale(time.Minute, true))

	inst.SetDiffStats(&git.DiffStats{Added: 1, Content: "diff"}, true)
	require.False(t, inst.DiffStale(time.Minute, true))
	// A zero floor is what the caller passes to mean "always".
	require.True(t, inst.DiffStale(0, false))
}

// A recompute is what moves the stamp, which is how the diff pane knows it can
// keep the rendering it already built.
func TestDiffStatsAtMovesOnlyOnRecompute(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "a", Path: ".", Program: "echo"})
	require.NoError(t, err)
	require.True(t, inst.DiffStatsAt().IsZero())

	inst.SetDiffStats(&git.DiffStats{Added: 1}, false)
	first := inst.DiffStatsAt()
	require.False(t, first.IsZero())

	inst.SetDiffStats(&git.DiffStats{Added: 2}, false)
	require.True(t, inst.DiffStatsAt().After(first) || inst.DiffStatsAt().Equal(first))
}

func TestBranchStaleness(t *testing.T) {
	inst, err := NewInstance(InstanceOptions{Title: "a", Path: ".", Program: "echo"})
	require.NoError(t, err)

	require.True(t, inst.BranchStale(time.Minute), "never resolved")
	inst.SetCurrentBranch("TASK-1")
	require.False(t, inst.BranchStale(time.Minute))
	require.True(t, inst.BranchStale(0))
}
