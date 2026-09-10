package ui

import (
	"strings"
	"testing"

	"adroit/session"
	"adroit/session/git"

	"github.com/stretchr/testify/require"
)

// diffInstance is a started session for the diff pane to read stats off. The
// pane never touches the session itself, so the mocked tmux plumbing in
// startedInstance is all it needs to satisfy Started().
func diffInstance(t *testing.T, title string) *session.Instance {
	t.Helper()
	return startedInstance(t, title, func(string) ([]byte, error) { return []byte(""), nil })
}

// Colourising a diff is a per-line restyle of the whole thing plus a join --
// 2.4ms and 1.7MB allocated for a 200KB diff, measured. SetDiff runs on every
// preview tick, so doing that again for a diff nobody recomputed was the
// interface's largest source of garbage.
func TestDiffPaneReusesTheRenderUntilTheStatsAreRecomputed(t *testing.T) {
	pane := NewDiffPane()
	pane.SetSize(80, 20)
	inst := diffInstance(t, "diff-a")

	inst.SetDiffStats(&git.DiffStats{Added: 1, Removed: 0, Content: "+first\n"}, true)
	pane.SetDiff(inst)
	require.Contains(t, pane.String(), "first")

	// Same stamp, different content: nothing recomputed the stats, so the pane is
	// entitled to keep what it built.
	inst.GetDiffStats().Content = "+second\n"
	pane.SetDiff(inst)
	require.NotContains(t, pane.String(), "second")

	// A recompute moves the stamp, and the pane rebuilds.
	inst.SetDiffStats(&git.DiffStats{Added: 1, Removed: 0, Content: "+second\n"}, true)
	pane.SetDiff(inst)
	require.Contains(t, pane.String(), "second")
}

// The cached render must not survive a switch to another session, or the pane
// shows one session's diff under another's name.
func TestDiffPaneRebuildsWhenTheSelectionMoves(t *testing.T) {
	pane := NewDiffPane()
	pane.SetSize(80, 20)
	first, second := diffInstance(t, "diff-first"), diffInstance(t, "diff-second")

	first.SetDiffStats(&git.DiffStats{Added: 1, Content: "+mine\n"}, true)
	second.SetDiffStats(&git.DiffStats{Added: 1, Content: "+theirs\n"}, true)

	pane.SetDiff(first)
	require.Contains(t, pane.String(), "mine")
	pane.SetDiff(second)
	require.Contains(t, pane.String(), "theirs")
	require.NotContains(t, pane.String(), "mine")
}

// An empty diff clears the stamp, so the next real one is built rather than
// compared against it.
func TestDiffPaneForgetsOnAnEmptyDiff(t *testing.T) {
	pane := NewDiffPane()
	pane.SetSize(80, 20)
	inst := diffInstance(t, "diff-a")

	inst.SetDiffStats(&git.DiffStats{Added: 1, Content: "+first\n"}, true)
	pane.SetDiff(inst)
	inst.SetDiffStats(&git.DiffStats{}, true)
	pane.SetDiff(inst)
	require.Contains(t, strings.ToLower(pane.String()), "no changes")

	inst.SetDiffStats(&git.DiffStats{Added: 1, Content: "+again\n"}, true)
	pane.SetDiff(inst)
	require.Contains(t, pane.String(), "again")
}
