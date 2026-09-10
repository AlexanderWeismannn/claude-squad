package tmux

import (
	"adroit/cmd"
	"adroit/log"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
)

const ProgramClaude = "claude"

const ProgramAider = "aider"
const ProgramGemini = "gemini"

// TmuxSession represents a managed tmux session
type TmuxSession struct {
	// Initialized by NewTmuxSession
	//
	// The name of the tmux session and the sanitized name used for tmux commands.
	sanitizedName string
	program       string
	// ptyFactory is used to create a PTY for the tmux session.
	ptyFactory PtyFactory
	// cmdExec is used to execute commands in the tmux session.
	cmdExec cmd.Executor

	// Initialized by Start or Restore
	//
	// ptmx is a PTY is running the tmux attach command. This can be resized to change the
	// stdout dimensions of the tmux pane. On detach, we close it and set a new one.
	// This should never be nil.
	ptmx *os.File
	// ptyCmd is the process whose PTY ptmx is: a `tmux attach-session` client.
	//
	// Kept so it can be waited for. pty.Start forks a process and nothing here
	// ever called Wait on it, so every client left a zombie behind when its PTY
	// was closed -- one per attach/detach cycle, plus one per session started, for
	// the life of the process. Measured on a two-hour-old instance: 60 defunct
	// children.
	ptyCmd *exec.Cmd
	// monitor monitors the tmux pane content and sends signals to the UI when it's status changes
	monitor *statusMonitor
	// requestedCols/requestedRows are the shape the UI last asked for while detached.
	// Every PTY we open starts at 0x0, which tmux clamps to default-size (80x24), and
	// nothing re-applies the size afterwards -- so a session whose PTY was replaced
	// (Restore after a detach, on resume, on startup) came back 80 columns by 23 rows
	// and stayed there until something else happened to emit a window-size event. Its
	// preview then showed an 80x23 snapshot wrapped for the wrong width inside a much
	// larger pane, which reads as a session that has stopped making sense rather than
	// one that is merely mis-sized.
	requestedCols, requestedRows int

	// Initialized by Attach
	// Deinitilaized by Detach
	//
	// Channel to be closed at the very end of detaching. Used to signal callers.
	attachCh chan struct{}
	// While attached, we use some goroutines to manage the window size and stdin/stdout. This stuff
	// is used to terminate them on Detach. We don't want them to outlive the attached window.
	ctx    context.Context
	cancel func()
	wg     *sync.WaitGroup
}

const TmuxPrefix = "adroit_"

// ErrSessionNotFound is returned when the tmux session backing an instance is gone, which
// happens whenever the tmux server dies (reboot, crash, `tmux kill-server`).
var ErrSessionNotFound = errors.New("tmux session no longer exists")

var whiteSpaceRegex = regexp.MustCompile(`\s+`)

func toAdroitTmuxName(str string) string {
	str = whiteSpaceRegex.ReplaceAllString(str, "")
	str = strings.ReplaceAll(str, ".", "_") // tmux replaces all . with _
	return fmt.Sprintf("%s%s", TmuxPrefix, str)
}

// NewTmuxSession creates a new TmuxSession with the given name and program.
func NewTmuxSession(name string, program string) *TmuxSession {
	return newTmuxSession(name, program, MakePtyFactory(), cmd.MakeExecutor())
}

// NewTmuxSessionWithDeps creates a new TmuxSession with provided dependencies for testing.
func NewTmuxSessionWithDeps(name string, program string, ptyFactory PtyFactory, cmdExec cmd.Executor) *TmuxSession {
	return newTmuxSession(name, program, ptyFactory, cmdExec)
}

func newTmuxSession(name string, program string, ptyFactory PtyFactory, cmdExec cmd.Executor) *TmuxSession {
	return &TmuxSession{
		sanitizedName: toAdroitTmuxName(name),
		program:       program,
		ptyFactory:    ptyFactory,
		cmdExec:       cmdExec,
	}
}

// ptyReapGrace is how long a client gets to notice its PTY has closed before it
// is killed outright.
const ptyReapGrace = 500 * time.Millisecond

// reapPty waits for the process whose PTY has just been closed, so it does not
// linger as a zombie.
//
// Closing the master end is what tells a tmux client to exit, and it normally
// does so at once; a client that does not is killed rather than waited for
// forever. Call it on a goroutine -- nothing in the interface should block on
// another process noticing anything.
func reapPty(cmd *exec.Cmd, name string) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		_, _ = cmd.Process.Wait()
		close(done)
	}()

	select {
	case <-done:
		return
	case <-time.After(ptyReapGrace):
	}
	_ = cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(ptyReapGrace):
		log.WarningLog.Printf("tmux client for %s did not exit after its PTY was closed", name)
	}
}

// Start creates and starts a new tmux session, then attaches to it. Program is the command to run in
// the session (ex. claude). workdir is the git worktree directory.
func (t *TmuxSession) Start(workDir string) error {
	// Check if the session already exists
	if t.DoesSessionExist() {
		return fmt.Errorf("tmux session already exists: %s", t.sanitizedName)
	}

	// Create a new detached tmux session and start claude in it
	cmd := exec.Command("tmux", "new-session", "-d", "-s", t.sanitizedName, "-c", workDir, t.program)

	ptmx, err := t.ptyFactory.Start(cmd)
	if err != nil {
		// Cleanup any partially created session if any exists.
		if t.DoesSessionExist() {
			cleanupCmd := exec.Command("tmux", "kill-session", "-t", t.sanitizedName)
			if cleanupErr := t.cmdExec.Run(cleanupCmd); cleanupErr != nil {
				err = fmt.Errorf("%v (cleanup error: %v)", err, cleanupErr)
			}
		}
		return fmt.Errorf("error starting tmux session: %w", err)
	}

	// Poll for session existence with exponential backoff
	timeout := time.After(2 * time.Second)
	sleepDuration := 5 * time.Millisecond
	for !t.DoesSessionExist() {
		select {
		case <-timeout:
			if cleanupErr := t.Close(); cleanupErr != nil {
				err = fmt.Errorf("%v (cleanup error: %v)", err, cleanupErr)
			}
			return fmt.Errorf("timed out waiting for tmux session %s: %v", t.sanitizedName, err)
		default:
			time.Sleep(sleepDuration)
			// Exponential backoff up to 50ms max
			if sleepDuration < 50*time.Millisecond {
				sleepDuration *= 2
			}
		}
	}
	ptmx.Close()
	// `new-session -d` has done its work and exited; without this it stays a
	// zombie for the life of the process.
	go reapPty(cmd, t.sanitizedName)

	// Set history limit to enable scrollback (default is 2000, we'll use 10000 for more history)
	historyCmd := exec.Command("tmux", "set-option", "-t", t.sanitizedName, "history-limit", "10000")
	if err := t.cmdExec.Run(historyCmd); err != nil {
		log.InfoLog.Printf("Warning: failed to set history-limit for session %s: %v", t.sanitizedName, err)
	}

	// Enable mouse scrolling for the session
	mouseCmd := exec.Command("tmux", "set-option", "-t", t.sanitizedName, "mouse", "on")
	if err := t.cmdExec.Run(mouseCmd); err != nil {
		log.InfoLog.Printf("Warning: failed to enable mouse scrolling for session %s: %v", t.sanitizedName, err)
	}

	err = t.Restore()
	if err != nil {
		if cleanupErr := t.Close(); cleanupErr != nil {
			err = fmt.Errorf("%v (cleanup error: %v)", err, cleanupErr)
		}
		return fmt.Errorf("error restoring tmux session: %w", err)
	}

	return nil
}

// CheckAndHandleTrustPrompt checks the pane content once for a trust prompt and dismisses it if found.
// Returns true if the prompt was found and handled.
func (t *TmuxSession) CheckAndHandleTrustPrompt() bool {
	content, err := t.CapturePaneContent()
	if err != nil {
		return false
	}

	if strings.HasSuffix(t.program, ProgramClaude) {
		if strings.Contains(content, "Do you trust the files in this folder?") ||
			strings.Contains(content, "new MCP server") {
			if err := t.TapEnter(); err != nil {
				log.ErrorLog.Printf("could not tap enter on trust/MCP screen: %v", err)
			}
			return true
		}
	} else {
		if strings.Contains(content, "Open documentation url for more info") {
			if err := t.TapDAndEnter(); err != nil {
				log.ErrorLog.Printf("could not tap enter on trust screen: %v", err)
			}
			return true
		}
	}
	return false
}

// Restore attaches to an existing session and restores the window size
func (t *TmuxSession) Restore() error {
	// attach-session against a missing session still forks a process successfully, so the
	// PTY start below would report no error while leaving us attached to nothing. Check
	// first so callers can tell "session is gone" apart from "PTY failed".
	if !t.DoesSessionExist() {
		return ErrSessionNotFound
	}

	attach := exec.Command("tmux", "attach-session", "-t", t.sanitizedName)
	ptmx, err := t.ptyFactory.Start(attach)
	if err != nil {
		return fmt.Errorf("error opening PTY: %w", err)
	}
	t.ptmx = ptmx
	t.ptyCmd = attach
	t.monitor = newStatusMonitor()
	// Re-apply the size the UI last asked for. monitorWindowSize deliberately does
	// not go through SetDetachedSize, so the real-terminal size used while attached
	// never becomes the remembered one and this puts the pane back to preview shape.
	if t.requestedCols > 0 && t.requestedRows > 0 {
		if err := t.updateWindowSize(t.requestedCols, t.requestedRows); err != nil {
			log.ErrorLog.Printf("could not restore detached size for %s: %v", t.sanitizedName, err)
		}
	}
	return nil
}

type statusMonitor struct {
	// Store hashes to save memory.
	prevOutputHash []byte
}

func newStatusMonitor() *statusMonitor {
	return &statusMonitor{}
}

// hash hashes the string.
func (m *statusMonitor) hash(s string) []byte {
	h := sha256.New()
	// TODO: this allocation sucks since the string is probably large. Ideally, we hash the string directly.
	h.Write([]byte(s))
	return h.Sum(nil)
}

// TapEnter sends an enter keystroke to the tmux pane.
func (t *TmuxSession) TapEnter() error {
	_, err := t.ptmx.Write([]byte{0x0D})
	if err != nil {
		return fmt.Errorf("error sending enter keystroke to PTY: %w", err)
	}
	return nil
}

// TapDAndEnter sends 'D' followed by an enter keystroke to the tmux pane.
func (t *TmuxSession) TapDAndEnter() error {
	_, err := t.ptmx.Write([]byte{0x44, 0x0D})
	if err != nil {
		return fmt.Errorf("error sending enter keystroke to PTY: %w", err)
	}
	return nil
}

func (t *TmuxSession) SendKeys(keys string) error {
	_, err := t.ptmx.Write([]byte(keys))
	return err
}

// PaneState is everything one capture of the pane says about the session.
//
// A struct rather than a longer list of return values: what a capture can tell
// us has grown past the point where the caller can be trusted to keep three
// bare bools in the right order.
type PaneState struct {
	// Updated reports that the pane content changed since the previous capture.
	// The fallback activity signal, for programs whose interface we cannot read.
	Updated bool
	// HasPrompt reports a confirmation prompt that auto-yes can answer.
	HasPrompt bool
	// Legible reports that the running program's interface is one the fields
	// below were read off, rather than left at their zero values. Only Claude
	// Code qualifies today, because it states both of them outright.
	Legible bool
	// Working reports that the agent is mid-turn.
	Working bool
	// BackgroundShells is how many shells the agent has left running behind it.
	//
	// Non-zero with Working false is the state this whole mechanism exists for:
	// the agent has ended its turn, the pane has gone still, and it will wake up
	// and carry on by itself the moment one of these exits. Read by the hash
	// alone that session is indistinguishable from a finished one.
	BackgroundShells int
}

// How far up from the bottom of the pane each probe reads. The window is the
// guard, not the pattern: both markers are short enough that transcript prose
// above them will eventually produce one by accident -- a model describing this
// very feature writes "· 2 shells" into the scrollback.
//
// They differ because the two markers sit in different places. The footer is the
// pane's last line, always. The status line floats above the input box, which
// grows with whatever has been typed into it, so a long unsent draft pushes it
// further up -- and a window tight enough for the footer would lose it, reporting
// a working session as finished.
const (
	paneFooterLines = 6
	paneStatusLines = 32
)

var ansiSeq = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// paneTail returns the last paneTailLines lines of a capture with the colour
// escapes stripped.
//
// Stripping is not optional. CapturePaneContent captures with -e, so a marker's
// own styling sits between the very characters being matched: the footer arrives
// as "\x1b[37m · \x1b[96m1 shell\x1b[37m · ", and a pattern written against
// what the terminal displays misses it every time.
func paneTail(content string, n int) string {
	lines := strings.Split(ansiSeq.ReplaceAllString(content, ""), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// claudeWorking matches Claude Code's in-flight status line: a gerund, an
// ellipsis, and the elapsed time in parentheses --
// "✻ Improvising… (3m 7s · ↓ 9.8k tokens)".
//
// The parenthesised duration is what makes the line safe to look for. The
// finished form, "✻ Worked for 2m 40s · done 11:28 AM", carries neither the
// ellipsis nor the parentheses, so the one line that reports both states cannot
// be read as the wrong one.
//
// The duration is not always the first thing in the parentheses. Claude Code
// puts a qualifier ahead of it whenever the turn is in a phase worth naming --
// "✽ Cultivating… (running stop hook · 8m 12s · ↓ 32.8k tokens)", "(esc to
// interrupt · 41s)" -- and a pattern anchored on the opening bracket reads
// exactly those sessions as finished: the row stops spinning and goes green
// mid-turn. So one bullet-terminated segment may precede the clock.
var claudeWorking = regexp.MustCompile(`…\s+\((?:[^()\n]*?·\s+)?(?:\d+h\s+)?(?:\d+m\s+)?\d+s\b`)

// claudeShells matches the background-shell count Claude Code prints in its
// footer: "⏵⏵ auto mode on · 1 shell · ← for agents". The segment is absent
// entirely when nothing is running.
var claudeShells = regexp.MustCompile(`·\s+(\d+)\s+shells?\b`)

// isClaudeProgram reports whether the pane is running Claude Code, whose footer
// the probes above know how to read.
//
// It tests the executable rather than the whole command, because the program is
// a command line: "claude --resume" and "/usr/local/bin/claude" are both Claude
// Code. The two older checks in this file disagree about that -- one compares the
// string outright, the other takes a suffix of the lot, and neither survives an
// argument -- but they gate auto-yes, so they are left as they are rather than
// widened here as a side effect.
func isClaudeProgram(program string) bool {
	fields := strings.Fields(program)
	if len(fields) == 0 {
		return false
	}
	return strings.HasSuffix(fields[0], ProgramClaude)
}

// claudePaneProbe reads the two footer facts off a capture: whether the agent is
// mid-turn, and how many shells it has left running.
//
// Pure, and separate from PollPane, because every way it can be wrong is silent.
// A missed marker reports a busy session as finished; a spurious one leaves a
// finished session spinning for good.
func claudePaneProbe(content string) (working bool, backgroundShells int) {
	working = claudeWorking.MatchString(paneTail(content, paneStatusLines))
	if m := claudeShells.FindStringSubmatch(paneTail(content, paneFooterLines)); m != nil {
		// An unparseable count still means at least one shell. The segment is only
		// drawn when something is running, so reading it as zero would report the
		// session finished -- the one answer that must never be guessed.
		backgroundShells = 1
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			backgroundShells = n
		}
	}
	return working, backgroundShells
}

// PollPane captures the pane once and reports everything that capture says.
//
// Deliberately one capture per call: the content hash, the prompt match and the
// footer probes all have to describe the same instant, and this runs on the
// metadata tick for every active session.
func (t *TmuxSession) PollPane() PaneState {
	content, err := t.CapturePaneContent()
	if err != nil {
		log.ErrorLog.Printf("error capturing pane content in status monitor: %v", err)
		return PaneState{}
	}

	var state PaneState

	// Only set HasPrompt for claude and aider. Use these strings to check for a prompt.
	if t.program == ProgramClaude {
		state.HasPrompt = strings.Contains(content, "No, and tell Claude what to do differently")
	} else if strings.HasPrefix(t.program, ProgramAider) {
		state.HasPrompt = strings.Contains(content, "(Y)es/(N)o/(D)on't ask again")
	} else if strings.HasPrefix(t.program, ProgramGemini) {
		state.HasPrompt = strings.Contains(content, "Yes, allow once")
	}

	if isClaudeProgram(t.program) {
		state.Legible = true
		state.Working, state.BackgroundShells = claudePaneProbe(content)
	}

	// Hashed once, not once per comparison: the capture is tens of kilobytes and
	// this runs per session per tick.
	if h := t.monitor.hash(content); !bytes.Equal(h, t.monitor.prevOutputHash) {
		t.monitor.prevOutputHash = h
		state.Updated = true
	}

	return state
}

func (t *TmuxSession) Attach() (chan struct{}, error) {
	t.attachCh = make(chan struct{})

	t.wg = &sync.WaitGroup{}
	t.wg.Add(1)
	t.ctx, t.cancel = context.WithCancel(context.Background())

	// The first goroutine should terminate when the ptmx is closed. We use the
	// waitgroup to wait for it to finish.
	// The 2nd one returns when you press escape to Detach. It doesn't need to be
	// in the waitgroup because is the goroutine doing the Detaching; it waits for
	// all the other ones.
	go func() {
		defer t.wg.Done()
		_, _ = io.Copy(os.Stdout, t.ptmx)
		// When io.Copy returns, it means the connection was closed
		// This could be due to normal detach or Ctrl-D
		// Check if the context is done to determine if it was a normal detach
		select {
		case <-t.ctx.Done():
			// Normal detach, do nothing
		default:
			// If context is not done, it was likely an abnormal termination (Ctrl-D)
			// Print warning message
			fmt.Fprintf(os.Stderr, "\n\033[31mError: Session terminated without detaching. Use Ctrl-Q to properly detach from tmux sessions.\033[0m\n")
		}
	}()

	go func() {
		// Close the channel after 50ms
		timeoutCh := make(chan struct{})
		go func() {
			time.Sleep(50 * time.Millisecond)
			close(timeoutCh)
		}()

		// Read input from stdin and check for Ctrl+q
		buf := make([]byte, 32)
		for {
			nr, err := os.Stdin.Read(buf)
			if err != nil {
				if err == io.EOF {
					break
				}
				continue
			}

			// Nuke the first bytes of stdin, up to 64, to prevent tmux from reading it.
			// When we attach, there tends to be terminal control sequences like ?[?62c0;95;0c or
			// ]10;rgb:f8f8f8. The control sequences depend on the terminal (warp vs iterm). We should use regex ideally
			// but this works well for now. Log this for debugging.
			//
			// There seems to always be control characters, but I think it's possible for there not to be. The heuristic
			// here can be: if there's characters within 50ms, then assume they are control characters and nuke them.
			select {
			case <-timeoutCh:
			default:
				log.InfoLog.Printf("nuked first stdin: %s", buf[:nr])
				continue
			}

			// Check for Ctrl+q (ASCII 17)
			if nr == 1 && buf[0] == 17 {
				// Detach from the session
				t.Detach()
				return
			}

			// Forward other input to tmux
			_, _ = t.ptmx.Write(buf[:nr])
		}
	}()

	t.monitorWindowSize()
	return t.attachCh, nil
}

// DetachSafely disconnects from the current tmux session without panicking
func (t *TmuxSession) DetachSafely() error {
	// Only detach if we're actually attached
	if t.attachCh == nil {
		return nil // Already detached
	}

	var errs []error

	// Close the attached pty session.
	if t.ptmx != nil {
		if err := t.ptmx.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing attach pty session: %w", err))
		}
		t.ptmx = nil
		go reapPty(t.ptyCmd, t.sanitizedName)
		t.ptyCmd = nil
	}

	// Clean up attach state
	if t.attachCh != nil {
		close(t.attachCh)
		t.attachCh = nil
	}

	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}

	if t.wg != nil {
		t.wg.Wait()
		t.wg = nil
	}

	t.ctx = nil

	if len(errs) > 0 {
		return fmt.Errorf("errors during detach: %v", errs)
	}
	return nil
}

// Detach disconnects from the current tmux session. It panics if detaching fails. At the moment, there's no
// way to recover from a failed detach.
func (t *TmuxSession) Detach() {
	// TODO: control flow is a bit messy here. If there's an error,
	// I'm not sure if we get into a bad state. Needs testing.
	defer func() {
		close(t.attachCh)
		t.attachCh = nil
		t.cancel = nil
		t.ctx = nil
		t.wg = nil
	}()

	// Close the attached pty session. The client it was driving exits on that,
	// and is waited for below -- Restore replaces ptyCmd, so it has to be taken
	// now.
	closing := t.ptyCmd
	err := t.ptmx.Close()
	if err != nil {
		// This is a fatal error. We can't detach if we can't close the PTY. It's better to just panic and have the
		// user re-invoke the program than to ruin their terminal pane.
		msg := fmt.Sprintf("error closing attach pty session: %v", err)
		log.ErrorLog.Println(msg)
		panic(msg)
	}
	go reapPty(closing, t.sanitizedName)
	// Attach goroutines should die on EOF due to the ptmx closing. Call
	// t.Restore to set a new t.ptmx.
	if err = t.Restore(); err != nil {
		// This is a fatal error. Our invariant that a started TmuxSession always has a valid ptmx is violated.
		msg := fmt.Sprintf("error closing attach pty session: %v", err)
		log.ErrorLog.Println(msg)
		panic(msg)
	}

	// Cancel goroutines created by Attach.
	t.cancel()
	t.wg.Wait()
}

// Close terminates the tmux session and cleans up resources
func (t *TmuxSession) Close() error {
	var errs []error

	if t.ptmx != nil {
		if err := t.ptmx.Close(); err != nil {
			errs = append(errs, fmt.Errorf("error closing PTY: %w", err))
		}
		t.ptmx = nil
		go reapPty(t.ptyCmd, t.sanitizedName)
		t.ptyCmd = nil
	}

	cmd := exec.Command("tmux", "kill-session", "-t", t.sanitizedName)
	if err := t.cmdExec.Run(cmd); err != nil {
		errs = append(errs, fmt.Errorf("error killing tmux session: %w", err))
	}

	if len(errs) == 0 {
		return nil
	}
	if len(errs) == 1 {
		return errs[0]
	}

	errMsg := "multiple errors occurred during cleanup:"
	for _, err := range errs {
		errMsg += "\n  - " + err.Error()
	}
	return errors.New(errMsg)
}

// SetDetachedSize set the width and height of the session while detached. This makes the
// tmux output conform to the specified shape.
func (t *TmuxSession) SetDetachedSize(width, height int) error {
	t.requestedCols, t.requestedRows = width, height
	// With no PTY there is nothing to resize yet, and that is not a failure: the
	// request is remembered above and Restore applies it as soon as one exists.
	if t.ptmx == nil {
		return nil
	}
	return t.updateWindowSize(width, height)
}

// updateWindowSize updates the window size of the PTY.
func (t *TmuxSession) updateWindowSize(cols, rows int) error {
	if t.ptmx == nil {
		return fmt.Errorf("no PTY for session %s", t.sanitizedName)
	}
	return pty.Setsize(t.ptmx, &pty.Winsize{
		Rows: uint16(rows),
		Cols: uint16(cols),
		X:    0,
		Y:    0,
	})
}

func (t *TmuxSession) DoesSessionExist() bool {
	// Using "-t name" does a prefix match, which is wrong. `-t=` does an exact match.
	existsCmd := exec.Command("tmux", "has-session", fmt.Sprintf("-t=%s", t.sanitizedName))
	return t.cmdExec.Run(existsCmd) == nil
}

// terminalStrings matches the escapes that carry a payload rather than a
// styling change: OSC, DCS, APC, PM and SOS, terminated by BEL or ST.
//
// tmux -e hands these straight through, and Claude Code emits one per file it
// prints -- a path is an OSC 8 hyperlink, whose target sits in the stream ahead
// of the label. Every width measurement in the interface is muesli's
// PrintableRuneWidth, which treats "]" as an escape terminator, so the URI is
// counted as text on screen: one captured line measured 213 cells wide against
// the 69 it actually occupies.
//
// Nothing downstream can survive that. The overlay centres itself on the widest
// background line, so one hyperlink threw the kill confirmation off to the
// right; the same arithmetic then cut the line under it mid-escape, printing the
// raw URI across the box. Stripping here, at the one place this content enters
// the program, keeps every consumer measuring what the terminal will draw. The
// label between the pair of OSC 8 markers is the visible text and stays.
var terminalStrings = regexp.MustCompile("\x1b[\\]P^_X][^\x07\x1b]*(?:\x07|\x1b\\\\)?")

// stripTerminalStrings removes those escapes from a capture.
func stripTerminalStrings(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return terminalStrings.ReplaceAllString(s, "")
}

// CapturePaneContent captures the content of the tmux pane
func (t *TmuxSession) CapturePaneContent() (string, error) {
	// Add -e flag to preserve escape sequences (ANSI color codes)
	cmd := exec.Command("tmux", "capture-pane", "-p", "-e", "-J", "-t", t.sanitizedName)
	output, err := t.cmdExec.Output(cmd)
	if err != nil {
		return "", fmt.Errorf("error capturing pane content: %v", err)
	}
	return stripTerminalStrings(string(output)), nil
}

// CapturePaneContentWithOptions captures the pane content with additional options
// start and end specify the starting and ending line numbers (use "-" for the start/end of history)
func (t *TmuxSession) CapturePaneContentWithOptions(start, end string) (string, error) {
	// Add -e flag to preserve escape sequences (ANSI color codes)
	cmd := exec.Command("tmux", "capture-pane", "-p", "-e", "-J", "-S", start, "-E", end, "-t", t.sanitizedName)
	output, err := t.cmdExec.Output(cmd)
	if err != nil {
		return "", fmt.Errorf("failed to capture tmux pane content with options: %v", err)
	}
	return stripTerminalStrings(string(output)), nil
}

// SessionNameFor is the tmux session a session of this name runs in.
//
// Exported so a caller can recognise the sessions this package created without
// re-deriving the naming and drifting from it.
func SessionNameFor(name string) string {
	return toAdroitTmuxName(name)
}

// ListSessionNames returns every tmux session this package owns.
func ListSessionNames(cmdExec cmd.Executor) ([]string, error) {
	output, err := cmdExec.Output(exec.Command("tmux", "list-sessions", "-F", "#{session_name}"))
	if err != nil {
		// Exit 1 is "no server running", which is no sessions rather than a fault.
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to list tmux sessions: %w", err)
	}

	var names []string
	for _, line := range strings.Split(string(output), "\n") {
		if name := strings.TrimSpace(line); strings.HasPrefix(name, TmuxPrefix) {
			names = append(names, name)
		}
	}
	return names, nil
}

// KillSession kills a tmux session by its full name.
func KillSession(cmdExec cmd.Executor, name string) error {
	return cmdExec.Run(exec.Command("tmux", "kill-session", "-t", "="+name))
}

// CleanupSessions kills all tmux sessions that start with "session-"
func CleanupSessions(cmdExec cmd.Executor) error {
	// First try to list sessions
	cmd := exec.Command("tmux", "ls")
	output, err := cmdExec.Output(cmd)

	// If there's an error and it's because no server is running, that's fine
	// Exit code 1 typically means no sessions exist
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil // No sessions to clean up
		}
		return fmt.Errorf("failed to list tmux sessions: %v", err)
	}

	re := regexp.MustCompile(fmt.Sprintf(`%s.*:`, TmuxPrefix))
	matches := re.FindAllString(string(output), -1)
	for i, match := range matches {
		matches[i] = match[:strings.Index(match, ":")]
	}

	for _, match := range matches {
		log.InfoLog.Printf("cleaning up session: %s", match)
		if err := cmdExec.Run(exec.Command("tmux", "kill-session", "-t", match)); err != nil {
			return fmt.Errorf("failed to kill tmux session %s: %v", match, err)
		}
	}
	return nil
}
