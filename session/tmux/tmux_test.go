package tmux

import (
	cmd2 "adroit/cmd"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"adroit/cmd/cmd_test"

	"github.com/charmbracelet/lipgloss"
	"github.com/creack/pty"
	"github.com/muesli/ansi"
	"github.com/stretchr/testify/require"
)

type MockPtyFactory struct {
	t *testing.T

	// Array of commands and the corresponding file handles representing PTYs.
	cmds  []*exec.Cmd
	files []*os.File
}

func (pt *MockPtyFactory) Start(cmd *exec.Cmd) (*os.File, error) {
	filePath := filepath.Join(pt.t.TempDir(), fmt.Sprintf("pty-%s-%d", pt.t.Name(), rand.Int31()))
	f, err := os.OpenFile(filePath, os.O_CREATE|os.O_RDWR, 0644)
	if err == nil {
		pt.cmds = append(pt.cmds, cmd)
		pt.files = append(pt.files, f)
	}
	return f, err
}

func (pt *MockPtyFactory) Close() {}

func NewMockPtyFactory(t *testing.T) *MockPtyFactory {
	return &MockPtyFactory{
		t: t,
	}
}

func TestSanitizeName(t *testing.T) {
	session := NewTmuxSession("asdf", "program")
	require.Equal(t, TmuxPrefix+"asdf", session.sanitizedName)

	session = NewTmuxSession("a sd f . . asdf", "program")
	require.Equal(t, TmuxPrefix+"asdf__asdf", session.sanitizedName)
}

func TestStartTmuxSession(t *testing.T) {
	ptyFactory := NewMockPtyFactory(t)

	created := false
	cmdExec := cmd_test.MockCmdExec{
		RunFunc: func(cmd *exec.Cmd) error {
			if strings.Contains(cmd.String(), "has-session") && !created {
				created = true
				return fmt.Errorf("session already exists")
			}
			return nil
		},
		OutputFunc: func(cmd *exec.Cmd) ([]byte, error) {
			return []byte("output"), nil
		},
	}

	workdir := t.TempDir()
	session := newTmuxSession("test-session", "claude", ptyFactory, cmdExec)

	err := session.Start(workdir)
	require.NoError(t, err)
	require.Equal(t, 2, len(ptyFactory.cmds))
	require.Equal(t, fmt.Sprintf("tmux new-session -d -s adroit_test-session -c %s claude", workdir),
		cmd2.ToString(ptyFactory.cmds[0]))
	require.Equal(t, "tmux attach-session -t adroit_test-session",
		cmd2.ToString(ptyFactory.cmds[1]))

	require.Equal(t, 2, len(ptyFactory.files))

	// File should be closed.
	_, err = ptyFactory.files[0].Stat()
	require.Error(t, err)
	// File should be open
	_, err = ptyFactory.files[1].Stat()
	require.NoError(t, err)
}

// A tmux server that has gone away (reboot, crash, `tmux kill-server`) takes every session
// with it. attach-session against a missing session still forks successfully, so Restore
// has to check for the session itself or it reports success while attached to nothing.
func TestRestoreReturnsErrSessionNotFoundWhenSessionIsGone(t *testing.T) {
	ptyFactory := NewMockPtyFactory(t)
	cmdExec := cmd_test.MockCmdExec{
		RunFunc: func(cmd *exec.Cmd) error {
			if strings.Contains(cmd.String(), "has-session") {
				return fmt.Errorf("can't find session")
			}
			return nil
		},
	}

	session := NewTmuxSessionWithDeps("gone", "program", ptyFactory, cmdExec)
	err := session.Restore()

	require.ErrorIs(t, err, ErrSessionNotFound)
	require.Empty(t, ptyFactory.cmds, "should not have opened a PTY for a session that does not exist")
}

func TestRestoreAttachesWhenSessionExists(t *testing.T) {
	ptyFactory := NewMockPtyFactory(t)
	cmdExec := cmd_test.MockCmdExec{
		RunFunc: func(cmd *exec.Cmd) error { return nil },
	}

	session := NewTmuxSessionWithDeps("alive", "program", ptyFactory, cmdExec)
	require.NoError(t, session.Restore())
	require.Len(t, ptyFactory.cmds, 1)
	require.Contains(t, ptyFactory.cmds[0].String(), "attach-session")
}

// realPtyFactory hands back genuine PTY masters. MockPtyFactory's regular files
// answer ENOTTY to the winsize ioctls, so a size assertion needs the real thing.
type realPtyFactory struct{ t *testing.T }

func (f realPtyFactory) Start(*exec.Cmd) (*os.File, error) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		return nil, err
	}
	f.t.Cleanup(func() {
		_ = ptmx.Close()
		_ = tty.Close()
	})
	return ptmx, nil
}

func (f realPtyFactory) Close() {}

// Detach closes the PTY the UI was writing to and calls Restore to open another,
// and every PTY starts at 0x0 -- which tmux clamps to default-size, 80x24. Nothing
// re-applied the preview size afterwards, so a session came back from an attach
// 80 columns wide and stayed there until an unrelated window-size event happened
// along; its preview showed an 80x23 snapshot wrapped for the wrong width inside a
// much larger pane. The size the UI asked for has to outlive the PTY it was set on.
func TestDetachedSizeOutlivesThePtyItWasSetOn(t *testing.T) {
	cmdExec := cmd_test.MockCmdExec{
		RunFunc: func(*exec.Cmd) error { return nil }, // has-session succeeds
	}
	session := NewTmuxSessionWithDeps("resized", "claude", realPtyFactory{t: t}, cmdExec)

	// Asked for before any PTY exists -- the order on startup, where the UI's first
	// window-size event can land before Restore. Not a failure, just deferred.
	require.NoError(t, session.SetDetachedSize(120, 40))

	require.NoError(t, session.Restore())
	requirePtySize(t, session.ptmx, 120, 40)

	// Now the detach: a second Restore, standing in for the one Detach performs.
	first := session.ptmx
	require.NoError(t, session.Restore())
	require.NotSame(t, first, session.ptmx, "Restore should have opened a new PTY")
	requirePtySize(t, session.ptmx, 120, 40)
}

func requirePtySize(t *testing.T, ptmx *os.File, wantCols, wantRows int) {
	t.Helper()
	rows, cols, err := pty.Getsize(ptmx)
	require.NoError(t, err)
	require.Equal(t, []int{wantCols, wantRows}, []int{cols, rows},
		"PTY should be at the size the UI last asked for")
}

// The footer probes are the entire basis for telling a session that has finished
// from one that has merely gone quiet, and both ways of being wrong are silent:
// a missed marker reports a busy session as finished, and a spurious one leaves a
// finished session spinning for good.
//
// The captures below are trimmed from real panes, escapes included.
// CapturePaneContent captures with -e, so a marker's own colour sits between the
// very characters being matched.
func TestClaudePaneProbe(t *testing.T) {
	const shellFooter = "\x1b[39m  \x1b[93m⏵⏵ auto mode on\x1b[37m · \x1b[96m1 shell\x1b[37m · ←  for agents\x1b[39m"
	const quietFooter = "  \x1b[93m⏵⏵ auto mode on (shift+tab to cycle)\x1b[37m · PR #4540 · ← for agents\x1b[39m"
	const workingLine = "\x1b[38;5;175m✻\x1b[39m Improvising… (3m 7s · ↓ 9.8k tokens)"
	const finishedLine = "✻ Worked for 2m 40s · done 11:28 AM"

	tests := []struct {
		name        string
		content     string
		wantWorking bool
		wantShells  int
	}{
		{
			name:        "the in-flight status line reads as working",
			content:     workingLine + "\n" + quietFooter,
			wantWorking: true,
		},
		{
			// One line reports both states, so this is the discriminator the whole
			// mechanism rests on. Reading "Worked for 2m 40s" as work in progress
			// would leave every finished session spinning.
			name:        "the finished form of the same line does not",
			content:     finishedLine + "\n" + quietFooter,
			wantWorking: false,
		},
		{
			name:        "a shorter elapsed time still reads as working",
			content:     "✢ Forming… (45s · ↓ 120 tokens)\n" + quietFooter,
			wantWorking: true,
		},
		{
			// The clock is not always first inside the parentheses: a turn in a
			// named phase says so ahead of it. Read as finished, the row stops
			// spinning and goes green while the agent is still writing.
			name:        "a phase qualifier ahead of the clock still reads as working",
			content:     "\x1b[38;5;175m✽\x1b[39m Cultivating… (running stop hook · 8m 12s · ↓ 32.8k tokens)\n" + quietFooter,
			wantWorking: true,
		},
		{
			name:        "the interrupt hint ahead of the clock still reads as working",
			content:     "✻ Deliberating… (esc to interrupt · 41s)\n" + quietFooter,
			wantWorking: true,
		},
		{
			name:       "the shell count is found through its own colour escapes",
			content:    finishedLine + "\n" + shellFooter,
			wantShells: 1,
		},
		{
			name:       "a plural count parses",
			content:    strings.Replace(shellFooter, "1 shell", "3 shells", 1),
			wantShells: 3,
		},
		{
			name:    "no segment at all means nothing is running",
			content: finishedLine + "\n" + quietFooter,
		},
		{
			// The status line floats above the input box, so an unsent draft
			// pushes it up the pane. A window tight enough for the footer would
			// lose it here and report a working session as finished.
			name: "a long unsent draft does not hide the status line",
			content: workingLine + "\n" +
				strings.Repeat("a line of a long typed-out prompt\n", paneFooterLines*2) + quietFooter,
			wantWorking: true,
		},
		{
			// Transcript prose can say anything, this sentence included. Only the
			// last few rows of the pane are the interface.
			name: "a marker in the scrollback is not the footer",
			content: "  so the footer then reads · 2 shells · and the row keeps spinning\n" +
				strings.Repeat("transcript\n", paneFooterLines) + quietFooter,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			working, shells := claudePaneProbe(tt.content)
			require.Equal(t, tt.wantWorking, working)
			require.Equal(t, tt.wantShells, shells)
		})
	}
}

// The program is a command line, so an argument or an absolute path must not stop
// the probes running -- they would fail open, reporting every session finished.
func TestIsClaudeProgram(t *testing.T) {
	for _, program := range []string{"claude", "claude --resume", "/usr/local/bin/claude"} {
		require.True(t, isClaudeProgram(program), program)
	}
	for _, program := range []string{"", "aider", "echo claude"} {
		require.False(t, isClaudeProgram(program), program)
	}
}

// procExists reports whether a pid is still present as anything at all,
// including as a zombie -- which is the state this is all about.
func procExists(pid int) bool {
	_, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
	return err == nil
}

// pty.Start forks a process and nothing ever called Wait on it, so every tmux
// client left a zombie behind when its PTY closed: one per attach/detach cycle,
// plus one per session started, for the life of the process. A two-hour-old
// instance had 60 of them.
func TestReapPtyCollectsAnExitedClient(t *testing.T) {
	cmd := exec.Command("true")
	require.NoError(t, cmd.Start())
	pid := cmd.Process.Pid

	// It has exited (or is about to); either way this must not hang and must
	// leave nothing behind.
	reapPty(cmd, "test-session")
	require.False(t, procExists(pid), "pid %d is still present, so it was never waited for", pid)
}

// A client that does not notice its terminal closing is killed rather than
// waited for forever -- the alternative is a goroutine and a process per
// detach, held for the life of the interface.
func TestReapPtyKillsAClientThatWillNotExit(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	require.NoError(t, cmd.Start())
	pid := cmd.Process.Pid

	start := time.Now()
	reapPty(cmd, "test-session")
	require.Less(t, time.Since(start), 3*time.Second, "reaping has to be bounded")
	require.False(t, procExists(pid))
}

// The mock factory never starts anything, and neither does a session that failed
// before its PTY was opened. Reaping must be a no-op for both rather than a
// panic on a nil process.
func TestReapPtyToleratesNothingToReap(t *testing.T) {
	reapPty(nil, "test-session")
	reapPty(exec.Command("true"), "test-session") // never started
}

// A hyperlink's URI is not text on screen. tmux -e hands OSC 8 through, Claude
// Code emits one per path it prints, and PrintableRuneWidth -- what every width
// measurement in the interface is -- reads "]" as an escape terminator and
// counts the URI as printable. The overlay centres on the widest background
// line, so one of these threw the kill confirmation off to the right and then
// cut the line under it mid-escape, printing the raw URI across the box.
func TestStripTerminalStrings(t *testing.T) {
	const label = "jobs/signals/__test__/reitCounterpartyDistressSecJob.test.js"
	// Trimmed from a real capture, escapes included.
	line := "\x1b[92m●\x1b[39m \x1b[1mWrite\x1b[0m(" +
		"\x1b]8;id=1d5ebds;file:///home/alexander/.adroit/worktrees/TASK-5866-PB-REIT_18d3f758ebc0c3db/" + label +
		"\x1b\\" + label + "\x1b]8;;\x1b\\)"

	require.Equal(t, 213, ansi.PrintableRuneWidth(line), "the raw capture is the state being fixed")

	stripped := stripTerminalStrings(line)

	require.Contains(t, stripped, label, "the visible label between the markers survives")
	require.NotContains(t, stripped, "file://", "the target does not")
	require.Equal(t, lipgloss.Width(line), ansi.PrintableRuneWidth(stripped),
		"width now agrees with what the terminal draws")
	// The colour escapes are styling, not payload, and the probes below match
	// through them.
	require.Contains(t, stripped, "\x1b[92m")
}

// A capture with nothing to strip is returned untouched -- this runs on every
// session on every tick.
func TestStripTerminalStringsLeavesPlainCapturesAlone(t *testing.T) {
	const plain = "\x1b[38;5;175m✻\x1b[39m Improvising… (3m 7s · ↓ 9.8k tokens)\n❯ "
	require.Equal(t, plain, stripTerminalStrings(plain))
}
