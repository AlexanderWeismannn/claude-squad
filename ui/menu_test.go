package ui

import (
	"claude-squad/keys"
	"claude-squad/session"
	"claude-squad/session/ci"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func newMenuInstance(t *testing.T, status ci.Status) *session.Instance {
	t.Helper()
	inst, err := session.NewInstance(session.InstanceOptions{Title: "session", Path: ".", Program: "echo"})
	require.NoError(t, err)
	inst.SetCIStatus(status)
	return inst
}

// The menu is the answer to "can I open a PR from here, and with what key". It
// has to say nothing when there is nothing to open, or it advertises a key whose
// only outcome is an error.
func TestMenuOffersOpenPROnlyWithAPullRequest(t *testing.T) {
	tests := []struct {
		name   string
		status ci.Status
		want   bool
	}{
		{"an open pull request", ci.Status{State: ci.StateSuccess, PRNumber: 4420}, true},
		{"a failing one is still openable", ci.Status{State: ci.StateFailure, PRNumber: 4420}, true},
		{"a merged one is still openable", ci.Status{State: ci.StateMerged, PRNumber: 4418}, true},
		{"no pull request", ci.Status{State: ci.StateNoPR}, false},
		// Also what a disabled badge and a lookup that has not returned produce.
		{"no verdict yet", ci.Status{}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewMenu()
			m.SetSize(200, 1)
			m.SetInstance(newMenuInstance(t, tt.status))

			require.Equal(t, tt.want, hasOption(m, keys.KeyOpenPR))
			require.Equal(t, tt.want, strings.Contains(m.String(), "open PR"))
		})
	}
}

// The CI lookup runs in the background, so a session's pull request becomes known
// after it was selected. The menu must pick that up without another SetInstance.
func TestMenuPicksUpAPullRequestFoundAfterSelection(t *testing.T) {
	inst := newMenuInstance(t, ci.Status{})
	m := NewMenu()
	m.SetSize(200, 1)
	m.SetInstance(inst)
	require.NotContains(t, m.String(), "open PR")

	inst.SetCIStatus(ci.Status{State: ci.StateSuccess, PRNumber: 4420})
	require.Contains(t, m.String(), "open PR")
}

// The group boundaries used to be a fixed table while the options were
// conditional, so any variable-length group put the separator in the wrong place
// and coloured the wrong keys. Assert they track the options actually built.
func TestMenuGroupsTrackTheOptions(t *testing.T) {
	for _, withPR := range []bool{false, true} {
		status := ci.Status{}
		if withPR {
			status = ci.Status{State: ci.StateSuccess, PRNumber: 4420}
		}

		for _, tab := range []int{PreviewTab, DiffTab} {
			m := NewMenu()
			m.SetSize(200, 1)
			m.SetInstance(newMenuInstance(t, status))
			m.SetActiveTab(tab)
			m.updateOptions()

			require.Equal(t, len(m.options), m.groups[len(m.groups)-1].end,
				"withPR=%v tab=%d: groups do not cover every option", withPR, tab)

			action := m.groups[m.actionGroup]
			for _, k := range []keys.KeyName{keys.KeyEnter, keys.KeySubmit} {
				require.True(t, inRange(m, k, action), "withPR=%v tab=%d: %v left the action group", withPR, tab, k)
			}
			if withPR {
				require.True(t, inRange(m, keys.KeyOpenPR, action),
					"tab=%d: the open-PR key must be an action, not a system key", tab)
			}
			if tab == DiffTab {
				require.True(t, inRange(m, keys.KeyShiftUp, action),
					"withPR=%v: the scroll key must be an action, not a system key", withPR)
			}
		}
	}
}

func hasOption(m *Menu, want keys.KeyName) bool {
	m.updateOptions()
	for _, k := range m.options {
		if k == want {
			return true
		}
	}
	return false
}

func inRange(m *Menu, want keys.KeyName, g menuGroup) bool {
	for i, k := range m.options {
		if k == want {
			return i >= g.start && i < g.end
		}
	}
	return false
}

// Both overlay menus advertised nothing but "enter submit name", which on the
// prompt overlay is not even true: enter acts only from the button, and the
// branch picker behind tab is the reason that overlay exists.
func TestOverlayMenusNameTheirKeys(t *testing.T) {
	tests := []struct {
		name  string
		state MenuState
		want  []string
	}{
		{"naming a session", StateNewInstance, []string{"tab", "pick branch", "esc", "cancel"}},
		{"the prompt overlay", StatePrompt, []string{"tab", "next field", "enter", "confirm", "esc", "cancel"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := NewMenu()
			m.SetSize(200, 1)
			m.SetState(tt.state)
			rendered := m.String()
			for _, want := range tt.want {
				require.Contains(t, rendered, want)
			}
		})
	}
}

// The prompt overlay's enter does not submit a name — it confirms the form.
func TestPromptMenuDoesNotClaimToSubmitAName(t *testing.T) {
	m := NewMenu()
	m.SetSize(200, 1)
	m.SetState(StatePrompt)
	require.NotContains(t, m.String(), "submit name")
}

// A session running in the repo itself has no branch and no worktree, so push,
// checkout and resume have nothing to act on. Offering them would advertise keys
// whose only outcome is an error.
func TestMenuHidesWorktreeActionsForARepoSession(t *testing.T) {
	plain, err := session.NewInstance(session.InstanceOptions{
		Title: "scratch", Path: ".", Program: "echo", NoWorktree: true,
	})
	require.NoError(t, err)

	m := NewMenu()
	m.SetSize(200, 1)
	m.SetInstance(plain)
	rendered := m.String()

	require.NotContains(t, rendered, "push branch")
	require.NotContains(t, rendered, "checkout")
	// What it can still do.
	require.Contains(t, rendered, "open")
	require.Contains(t, rendered, "kill")

	require.False(t, hasOption(m, keys.KeySubmit))
	require.False(t, hasOption(m, keys.KeyCheckout))
	require.True(t, hasOption(m, keys.KeyEnter))

	// The groups are computed from the options actually built, so dropping two
	// must not leave a separator mid-group or colour the wrong keys.
	require.Equal(t, len(m.options), m.groups[len(m.groups)-1].end)
	require.True(t, inRange(m, keys.KeyEnter, m.groups[m.actionGroup]))
}
