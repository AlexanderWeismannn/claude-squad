package ui

import (
	"claude-squad/session"
	"claude-squad/session/ci"
	"claude-squad/session/git"
	"claude-squad/theme"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/require"
)

func newTestList(titles ...string) *List {
	s := spinner.New()
	l := NewList(&s, false)
	for _, t := range titles {
		inst, _ := session.NewInstance(session.InstanceOptions{
			Title:   t,
			Path:    ".",
			Program: "echo",
		})
		l.AddInstance(inst)
	}
	return l
}

func TestMoveUp(t *testing.T) {
	l := newTestList("a", "b", "c")
	l.SetSelectedInstance(1) // select "b"

	moved := l.MoveUp()
	require.True(t, moved)
	require.Equal(t, 0, l.selectedIdx)
	require.Equal(t, "b", l.items[0].Title)
	require.Equal(t, "a", l.items[1].Title)
	require.Equal(t, "c", l.items[2].Title)
}

func TestMoveUp_AtTop(t *testing.T) {
	l := newTestList("a", "b", "c")
	l.SetSelectedInstance(0)

	moved := l.MoveUp()
	require.False(t, moved)
	require.Equal(t, 0, l.selectedIdx)
	require.Equal(t, "a", l.items[0].Title)
}

func TestMoveDown(t *testing.T) {
	l := newTestList("a", "b", "c")
	l.SetSelectedInstance(1) // select "b"

	moved := l.MoveDown()
	require.True(t, moved)
	require.Equal(t, 2, l.selectedIdx)
	require.Equal(t, "a", l.items[0].Title)
	require.Equal(t, "c", l.items[1].Title)
	require.Equal(t, "b", l.items[2].Title)
}

func TestMoveDown_AtBottom(t *testing.T) {
	l := newTestList("a", "b", "c")
	l.SetSelectedInstance(2)

	moved := l.MoveDown()
	require.False(t, moved)
	require.Equal(t, 2, l.selectedIdx)
	require.Equal(t, "c", l.items[2].Title)
}

func TestMoveWithSingleItem(t *testing.T) {
	l := newTestList("only")
	l.SetSelectedInstance(0)

	require.False(t, l.MoveUp())
	require.False(t, l.MoveDown())
}

// newTestRenderer builds a renderer with a known width plus one instance whose
// CI verdict the caller controls.
func newTestRenderer(t *testing.T, width int, branch string, status ci.Status) (*InstanceRenderer, *session.Instance) {
	t.Helper()
	s := spinner.New()
	r := &InstanceRenderer{spinner: &s}
	r.setWidth(width)

	inst, err := session.NewInstance(session.InstanceOptions{Title: "session", Path: ".", Program: "echo"})
	require.NoError(t, err)
	inst.Branch = branch
	inst.SetCIStatus(status)
	return r, inst
}

// branchLineOf returns the rendered line carrying the branch name.
func branchLineOf(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, branchIcon) {
			return line
		}
	}
	t.Fatalf("no branch line in rendered output %q", out)
	return ""
}

func TestRenderCIBadge(t *testing.T) {
	tests := []struct {
		name   string
		status ci.Status
		want   string
	}{
		{
			name:   "failure shows the glyph and PR number",
			status: ci.Status{State: ci.StateFailure, PRNumber: 4420, Failed: 1},
			want:   ciFailureIcon + " #4420",
		},
		{
			name:   "success shows the glyph and PR number",
			status: ci.Status{State: ci.StateSuccess, PRNumber: 12, Passed: 7},
			want:   ciSuccessIcon + " #12",
		},
		{
			name:   "still running shows the pending glyph",
			status: ci.Status{State: ci.StatePending, PRNumber: 99, Pending: 3},
			want:   ciPendingIcon + " #99",
		},
		{
			name:   "a branch with no pull request says so",
			status: ci.Status{State: ci.StateNoPR},
			want:   ciNoPRIcon + " no PR",
		},
		{
			// Not the PR number: nothing more is going to happen to it, and a merged
			// PR is all-green, so a bare tick would read as "open and passing".
			name:   "a merged pull request says merged, not passed",
			status: ci.Status{State: ci.StateMerged, PRNumber: 4418},
			want:   ciMergedIcon + " merged",
		},
		{
			name:   "a closed pull request says closed",
			status: ci.Status{State: ci.StateClosed, PRNumber: 4418},
			want:   ciClosedIcon + " closed",
		},
		{
			name:   "a conflicting branch is marked even while green",
			status: ci.Status{State: ci.StateSuccess, PRNumber: 4406, Passed: 7, Mergeable: ci.MergeConflicting},
			want:   ciSuccessIcon + " #4406 " + ciConflictIcon,
		},
		{
			name:   "changes requested is marked",
			status: ci.Status{State: ci.StateSuccess, PRNumber: 4420, Review: ci.ReviewChangesRequested},
			want:   ciSuccessIcon + " #4420 " + ciChangesIcon,
		},
		{
			name:   "an approved pull request is marked",
			status: ci.Status{State: ci.StateSuccess, PRNumber: 4419, Review: ci.ReviewApproved},
			want:   ciSuccessIcon + " #4419 " + ciApprovedIcon,
		},
		{
			// The two facts are independent, and both need acting on.
			name:   "a red build and an approval are shown together",
			status: ci.Status{State: ci.StateFailure, PRNumber: 4419, Review: ci.ReviewApproved},
			want:   ciFailureIcon + " #4419 " + ciApprovedIcon,
		},
		{
			// Nothing is going to change about a merged PR, so its review verdict
			// is history -- and the state word leaves no room for a marker anyway.
			name:   "a merged pull request carries no marker",
			status: ci.Status{State: ci.StateMerged, PRNumber: 4418, Review: ci.ReviewApproved},
			want:   ciMergedIcon + " merged",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, inst := newTestRenderer(t, 80, "feature", tt.status)
			require.Contains(t, branchLineOf(t, r.Render(inst, 1, false, false)), tt.want)
		})
	}
}

// A pull request can be conflicting, unapproved and red all at once, but there
// is room for one marker. Order it by what has to happen next.
func TestPRMarkerPrecedence(t *testing.T) {
	tests := []struct {
		name   string
		status ci.Status
		want   string
	}{
		{
			// A conflict blocks the merge whatever the reviewers said, and is the
			// author's to fix either way.
			name:   "a conflict outranks changes requested",
			status: ci.Status{Mergeable: ci.MergeConflicting, Review: ci.ReviewChangesRequested},
			want:   ciConflictIcon,
		},
		{
			name:   "a conflict outranks an approval",
			status: ci.Status{Mergeable: ci.MergeConflicting, Review: ci.ReviewApproved},
			want:   ciConflictIcon,
		},
		{
			// The normal state of a fresh pull request. A marker on every row would
			// say nothing.
			name:   "no review and no conflict earns no marker",
			status: ci.Status{Mergeable: ci.MergeClean, Review: ci.ReviewNone},
			want:   "",
		},
		{
			// GitHub answers UNKNOWN for the seconds after a push, which must not
			// read as a conflict.
			name:   "unknown mergeability is not a conflict",
			status: ci.Status{Mergeable: ci.MergeUnknown, Review: ci.ReviewApproved},
			want:   ciApprovedIcon,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			icon, _ := prMarker(tt.status)
			require.Equal(t, tt.want, icon)
		})
	}
}

// StateUnknown covers three cases that must all look identical: the feature is
// disabled, gh is unavailable, and the first lookup has not come back yet. None
// of them may draw a badge, or the list would claim a verdict it does not have.
func TestRenderNoBadgeWithoutAVerdict(t *testing.T) {
	r, inst := newTestRenderer(t, 80, "feature", ci.Status{})
	line := branchLineOf(t, r.Render(inst, 1, false, false))

	for _, icon := range []string{ciSuccessIcon, ciFailureIcon, ciPendingIcon, ciMergedIcon, ciClosedIcon, ciNoPRIcon} {
		require.NotContains(t, line, icon)
	}
}

// The badge is reserved out of the line's width budget before the branch name is
// truncated, so adding one must not change the rendered width at all -- an
// overlong branch has to give way instead. Regression guard for the width
// accounting in Render.
//
// Compared against the no-badge baseline rather than against r.width, because
// the branch line already exceeds r.width by 2 upstream: listDescStyle carries
// Padding(0, 1, 1, 1) and remainingWidth never subtracts it. That is not this
// feature's bug to encode as correct, so the assertion is "the badge costs
// nothing", which is what this change is responsible for.
func TestRenderCIBadgeDoesNotChangeLineWidth(t *testing.T) {
	const longBranch = "a-very-long-branch-name-that-cannot-possibly-fit-on-one-line"

	badged := []ci.Status{
		{State: ci.StateNoPR},
		{State: ci.StateMerged, PRNumber: 4418},
		{State: ci.StateClosed, PRNumber: 4418},
		{State: ci.StateFailure, PRNumber: 4420},
		{State: ci.StatePending, PRNumber: 7},
		{State: ci.StateSuccess, PRNumber: 123456},
		// The markers are the widest the badge gets, so they are the cases most
		// likely to push the branch name off the line.
		{State: ci.StateSuccess, PRNumber: 123456, Mergeable: ci.MergeConflicting},
		{State: ci.StateFailure, PRNumber: 4420, Review: ci.ReviewChangesRequested},
		{State: ci.StatePending, PRNumber: 4419, Review: ci.ReviewApproved},
	}

	for _, width := range []int{20, 30, 40, 60, 80, 120} {
		base, baseInst := newTestRenderer(t, width, longBranch, ci.Status{})
		baseWidth := lipgloss.Width(branchLineOf(t, base.Render(baseInst, 1, false, false)))

		for _, status := range badged {
			r, inst := newTestRenderer(t, width, longBranch, status)
			line := branchLineOf(t, r.Render(inst, 1, false, false))
			require.Equal(t, baseWidth, lipgloss.Width(line),
				"width %d, state %v: badge changed the line width", width, status.State)
			// Anchored on the glyph and its separator; the separator used to be a
			// hyphen, which read as part of the branch name.
			require.Contains(t, line, branchIcon+" "+runewidth.Truncate(longBranch, 3, ""),
				"width %d, state %v: branch name vanished entirely", width, status.State)
		}
	}
}

// A bare space sitting after an already-styled span renders with the terminal's
// own background rather than the row's, which showed up as a black block in the
// middle of the highlighted row. Guard the whole class rather than the one space:
// on a selected row, no reset may be immediately followed by an unstyled space.
func TestRenderSelectedRowHasNoUnstyledGaps(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	for _, status := range []ci.Status{
		{State: ci.StateNoPR},
		{State: ci.StateMerged, PRNumber: 4418},
		{State: ci.StateClosed, PRNumber: 4418},
		{State: ci.StatePending, PRNumber: 4420},
		{State: ci.StateFailure, PRNumber: 4420},
		{State: ci.StateSuccess, PRNumber: 4420},
	} {
		r, inst := newTestRenderer(t, 80, "task-5636-vis-6", status)
		inst.SetDiffStats(&git.DiffStats{Added: 9997, Removed: 192})

		line := branchLineOf(t, r.Render(inst, 1, true, false))
		require.NotContains(t, line, "\x1b[0m ",
			"state %v: a style reset is followed by an unstyled space, which renders as a gap in the row highlight",
			status.State)
	}
}

// The label has to track the branch the worktree really has checked out, or a
// renamed branch shows the old name beside the new branch's CI verdict — the two
// halves of the row disagreeing about which branch it is.
func TestRenderShowsTheResolvedBranch(t *testing.T) {
	r, inst := newTestRenderer(t, 80, "task-old-name", ci.Status{State: ci.StateSuccess, PRNumber: 4420})
	inst.SetCurrentBranch("TASK-5636-Vis-6")

	line := branchLineOf(t, r.Render(inst, 1, false, false))
	require.Contains(t, line, "TASK-5636-Vis-6")
	require.NotContains(t, line, "task-old-name")
}

// The accent bar takes the column the left padding used to occupy, so a selected
// row must be exactly as wide as an unselected one. Getting this wrong shifts
// every line of the list by a column as the selection moves, which is the kind of
// thing that looks like a rendering bug rather than a style choice.
func TestSelectedRowMatchesUnselectedWidth(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	for _, width := range []int{20, 30, 40, 60, 80, 120} {
		for _, status := range []ci.Status{
			{},
			{State: ci.StateNoPR},
			{State: ci.StateFailure, PRNumber: 4420},
			{State: ci.StateSuccess, PRNumber: 4419, Review: ci.ReviewApproved},
			{State: ci.StateMerged, PRNumber: 4418},
		} {
			r, inst := newTestRenderer(t, width, "TASK-5636-Vis-6", status)

			for i, line := range strings.Split(r.Render(inst, 1, false, false), "\n") {
				sel := strings.Split(r.Render(inst, 1, true, false), "\n")
				require.Equal(t, lipgloss.Width(line), lipgloss.Width(sel[i]),
					"width %d, state %v, line %d: selection changed the row width", width, status.State, i)
			}
		}
	}
}

// "+2200,-12" reads as one token; they are two separate quantities.
func TestDiffStatsAreSpaceSeparated(t *testing.T) {
	r, inst := newTestRenderer(t, 80, "feature", ci.Status{})
	inst.SetDiffStats(&git.DiffStats{Added: 2200, Removed: 12})

	line := branchLineOf(t, r.Render(inst, 1, false, false))
	require.Contains(t, line, "+2200 -12")
	require.NotContains(t, line, "+2200,-12")
}

// "Ꮧ-TASK-5636" reads as though the hyphen were part of the branch name.
func TestBranchGlyphIsNotFollowedByAHyphen(t *testing.T) {
	r, inst := newTestRenderer(t, 80, "TASK-5636-Vis-6", ci.Status{})
	line := branchLineOf(t, r.Render(inst, 1, false, false))
	require.Contains(t, line, branchIcon+" TASK-5636-Vis-6")
	require.NotContains(t, line, branchIcon+"-")
}

// The legend exists so the glyphs are documented somewhere. Its value depends on
// staying complete, and the failure mode of an incomplete one is silent — a new
// badge simply goes unexplained — so assert every glyph the list can draw is in
// it. Add the glyph to BadgeLegend when this fails; do not delete the case.
func TestBadgeLegendCoversEveryGlyph(t *testing.T) {
	legend := strings.Join(BadgeLegend(), "\n")

	for _, icon := range []string{
		strings.TrimSpace(readyIcon), strings.TrimSpace(pausedIcon),
		ciSuccessIcon, ciFailureIcon, ciPendingIcon, ciMergedIcon, ciClosedIcon, ciNoPRIcon,
		ciConflictIcon, ciChangesIcon, ciApprovedIcon,
	} {
		require.Contains(t, legend, icon, "glyph %q is drawn in the list but absent from the legend", icon)
	}
}

// The count is otherwise only obtainable by counting rows.
func TestListHeaderShowsTheSessionCount(t *testing.T) {
	l := &List{renderer: &InstanceRenderer{}}
	l.SetSize(80, 40)

	// Nothing to count yet: "· 0" says less than the preview pane's empty state.
	require.NotContains(t, l.String(), "·")

	inst, err := session.NewInstance(session.InstanceOptions{Title: "a", Path: ".", Program: "echo"})
	require.NoError(t, err)
	l.AddInstance(inst)
	require.Contains(t, l.String(), "Instances · 1")
}

// The line means something different for a session with no branch: a directory,
// not a branch. Naming the repository's current HEAD there would claim a branch
// that is not the session's and can change under it.
func TestRepoSessionRowShowsTheDirectory(t *testing.T) {
	plain, err := session.NewInstance(session.InstanceOptions{
		Title: "scratch", Path: ".", Program: "echo", NoWorktree: true,
	})
	require.NoError(t, err)
	plain.Branch = "should-not-be-shown"

	s := spinner.New()
	r := &InstanceRenderer{spinner: &s}
	r.setWidth(80)

	// Not branchLineOf: that finds the line by its branch glyph, and the whole
	// point is that this row does not carry one.
	line := lineContaining(t, r.Render(plain, 1, false, false), repoIcon)
	require.Contains(t, line, repoIcon)
	require.NotContains(t, line, branchIcon)
	require.NotContains(t, line, "should-not-be-shown")
	require.Contains(t, line, filepath.Base(mustAbs(t, ".")))
}

func lineContaining(t *testing.T, out, needle string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	t.Fatalf("no line containing %q in %q", needle, out)
	return ""
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	require.NoError(t, err)
	return abs
}

// The styles hold a copy of their colour, so a theme only takes effect if the
// rebuild hooks registered in init actually run. Without that this whole feature
// would configure cleanly and change nothing on screen.
func TestThemeChangeReachesTheRenderedRow(t *testing.T) {
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	before := theme.Current()
	t.Cleanup(func() {
		theme.Set(before)
		lipgloss.SetColorProfile(previous)
	})

	r, inst := newTestRenderer(t, 80, "TASK-1", ci.Status{State: ci.StateSuccess, PRNumber: 1})
	base := r.Render(inst, 1, true, false)

	dracula, ok := theme.Builtin("dracula")
	require.True(t, ok)
	theme.Set(dracula)
	themed := r.Render(inst, 1, true, false)

	require.NotEqual(t, base, themed, "the theme did not reach the rendered row")
	// The change must be colour only: a palette cannot move a character.
	require.Equal(t, stripANSI(base), stripANSI(themed))
	require.Contains(t, themed, "80;250;123", "dracula's success green (#50fa7b) should be in the passing badge")
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansiPattern.ReplaceAllString(s, "") }
