package overlay

import (
	"claude-squad/config"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/require"
)

// The branch picker is reached by opening the overlay already focused on it, so
// the caller that wanted a branch does not have to know the stop order. Its index
// shifts when a profile picker takes the first stop, which is the case this is
// really guarding.
func TestFocusBranchPicker(t *testing.T) {
	t.Run("without a profile picker", func(t *testing.T) {
		o := NewTextInputOverlayWithBranchPicker("Enter prompt", "", nil)
		require.True(t, o.isTextarea(), "should open on the textarea")

		o.FocusBranchPicker()
		require.True(t, o.isBranchPicker())
		require.False(t, o.isTextarea())
		require.True(t, o.branchPicker.IsFocused(), "the picker itself must take focus, not just the index")
	})

	t.Run("with a profile picker taking the first stop", func(t *testing.T) {
		o := NewTextInputOverlayWithBranchPicker("Enter prompt", "", []config.Profile{
			{Name: "a", Program: "a"}, {Name: "b", Program: "b"},
		})
		o.FocusBranchPicker()
		require.True(t, o.isBranchPicker())
		require.False(t, o.isEnterButton(), "must not overshoot onto the button")
	})

	// So a caller does not have to know which constructor built the overlay.
	t.Run("no-op without a branch picker", func(t *testing.T) {
		o := NewTextInputOverlay("Enter prompt", "")
		o.FocusBranchPicker()
		require.True(t, o.isTextarea())
	})
}

// The picker defaults to "New branch", so a user who never presses tab never
// learns it is a choice. Both states have to say what to do next.
func TestBranchPickerAnnouncesItself(t *testing.T) {
	o := NewTextInputOverlayWithBranchPicker("Enter prompt", "", nil)
	o.SetSize(84, 3)
	o.SetBranchResults([]string{"master"}, 0)

	require.Contains(t, o.Render(), "tab to choose an existing branch",
		"unfocused, nothing said the section could be operated or how to reach it")

	o.FocusBranchPicker()
	focused := o.Render()
	require.Contains(t, focused, "type to filter")
	require.Contains(t, focused, "enter confirm")
	require.NotContains(t, focused, "tab to choose an existing branch",
		"once focused, the hint to reach it is stale")
}

// A four-field form whose only hint was its title.
func TestOverlayHeaderNamesTheNavigationKeys(t *testing.T) {
	withPicker := NewTextInputOverlayWithBranchPicker("Enter prompt", "", nil)
	withPicker.SetSize(84, 3)
	header := strings.SplitN(withPicker.Render(), "\n", 4)[2]
	require.Contains(t, header, "tab")
	require.Contains(t, header, "esc")

	// Two stops need no explaining: tab reaches the button and that is all.
	plain := NewTextInputOverlay("Enter prompt", "")
	plain.SetSize(84, 3)
	require.NotContains(t, plain.Render(), "next field")
}

// The picker has two pseudo-options that both report no branch and do opposite
// things, so "no branch name" cannot be what distinguishes them.
func TestNoWorktreeOptionIsDistinctFromNewBranch(t *testing.T) {
	o := NewTextInputOverlayWithBranchPicker("Enter prompt", "", nil)
	o.SetSize(84, 3)
	o.SetBranchResults([]string{"master", "TASK-5636-Vis-6"}, 0)
	o.FocusBranchPicker()

	// Cursor starts on "New branch (from HEAD)".
	require.Equal(t, "", o.GetSelectedBranch())
	require.False(t, o.IsNoWorktreeSelected(), "new-branch must not read as no-worktree")

	down := tea.KeyMsg{Type: tea.KeyDown}
	o.HandleKeyPress(down)
	require.Equal(t, "", o.GetSelectedBranch(), "the no-worktree option names no branch")
	require.True(t, o.IsNoWorktreeSelected())

	// A real branch is neither.
	o.HandleKeyPress(down)
	require.Equal(t, "master", o.GetSelectedBranch())
	require.False(t, o.IsNoWorktreeSelected())
}

// It is offered where the choice is made, so it has to be visible there.
func TestNoWorktreeOptionIsListed(t *testing.T) {
	o := NewTextInputOverlayWithBranchPicker("Enter prompt", "", nil)
	o.SetSize(84, 3)
	o.SetBranchResults([]string{"master"}, 0)
	require.Contains(t, o.Render(), noWorktreeOption)
}

// An error raised while the overlay is open has to be shown inside it. The error
// box is behind the overlay and faded by it, so a message there is invisible in
// practice — which is exactly how a refused submit came to look like a dead key.
func TestOverlayShowsItsOwnErrors(t *testing.T) {
	o := NewTextInputOverlayWithBranchPicker("Enter prompt", "", nil)
	o.SetSize(84, 3)
	o.SetBranchResults([]string{"master"}, 0)

	require.NotContains(t, o.Render(), "✗")

	o.SetError(`a session for branch "master" already exists`)
	require.Contains(t, o.Render(), `✗ a session for branch "master" already exists`)

	// Any key is an attempt to fix it, so the message goes rather than sitting
	// there through the correction.
	o.HandleKeyPress(tea.KeyMsg{Type: tea.KeyDown})
	require.NotContains(t, o.Render(), "✗")
}
