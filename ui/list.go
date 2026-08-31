package ui

import (
	"claude-squad/log"
	"claude-squad/session"
	"claude-squad/session/ci"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

const readyIcon = "● "
const pausedIcon = "⏸ "

// CI badge icons. The verdict is a glyph so it reads at a glance, and the colour
// carries the same information again for anyone scanning the column rather than
// reading the row.
const (
	ciSuccessIcon = "✓"
	ciFailureIcon = "✗"
	ciPendingIcon = "◌"
	ciMergedIcon  = "◆"
	ciClosedIcon  = "⊘"
	ciNoPRIcon    = "–"
)

// Pull-request markers, shown after the PR number. These describe the pull
// request rather than its checks: a branch can be entirely green and still
// unmergeable, and neither fact is visible in the other.
//
// All three are deliberately narrow characters that share no shape with the CI
// glyphs beside them: a heavy check for approved sat next to the light check for
// a passing build and read as one smudge, and the two circled forms that suggest
// themselves collide as well -- U+2295 with the closed U+2298, U+25C9 with the
// merged U+25C6.
//
// None may carry an emoji presentation. The obvious choice for a conflict, U+26A0
// WARNING SIGN, does in many fonts: runewidth measures it as one cell while the
// terminal draws two, silently desynchronising the width accounting the badge
// depends on. A bare "!" cannot, and U+2605 is not the emoji star (U+2B50).
const (
	ciConflictIcon = "!"
	ciChangesIcon  = "✎"
	ciApprovedIcon = "★"
)

var readyStyle = lipgloss.NewStyle().
	Foreground(lipgloss.AdaptiveColor{Light: "#51bd73", Dark: "#51bd73"})

var addedLinesStyle = lipgloss.NewStyle().
	Foreground(lipgloss.AdaptiveColor{Light: "#51bd73", Dark: "#51bd73"})

var removedLinesStyle = lipgloss.NewStyle().
	Foreground(lipgloss.Color("#de613e"))

// Amber for "still running": the one CI state with no existing colour in the
// palette. Success, failure and no-PR reuse addedLinesStyle, removedLinesStyle
// and pausedStyle, so the badge introduces no colour the list does not already
// use elsewhere.
var ciPendingStyle = lipgloss.NewStyle().
	Foreground(lipgloss.AdaptiveColor{Light: "#b8860b", Dark: "#e3b341"})

// Violet for a merged pull request, matching the colour GitHub itself uses for
// the state, so it reads as "landed" rather than as another shade of pass/fail.
var ciMergedStyle = lipgloss.NewStyle().
	Foreground(lipgloss.AdaptiveColor{Light: "#8250df", Dark: "#a371f7"})

var pausedStyle = lipgloss.NewStyle().
	Foreground(lipgloss.AdaptiveColor{Light: "#888888", Dark: "#888888"})

var titleStyle = lipgloss.NewStyle().
	Padding(1, 1, 0, 1).
	Foreground(lipgloss.AdaptiveColor{Light: "#1a1a1a", Dark: "#dddddd"})

var listDescStyle = lipgloss.NewStyle().
	Padding(0, 1, 1, 1).
	Foreground(lipgloss.AdaptiveColor{Light: "#A49FA5", Dark: "#777777"})

// The selected row's colours. Both were fixed rather than adaptive: a #dde4f0
// background with near-black text whatever the terminal, which on a dark theme
// draws a bright slab five lines tall. The pair has to move together — an
// adaptive background with the old fixed foreground would render the row's text
// near-black on near-black.
var selectedBg = lipgloss.AdaptiveColor{Light: "#dde4f0", Dark: "#2b3040"}
var selectedFg = lipgloss.AdaptiveColor{Light: "#1a1a1a", Dark: "#e8eaf0"}

// The accent bar carries the selection a second time, in shape rather than
// brightness, so the background no longer has to shout to be seen. It reuses the
// violet the tab bar already highlights with.
var selectionAccent = lipgloss.AdaptiveColor{Light: "#874BFD", Dark: "#7D56F4"}

var accentBorder = lipgloss.Border{Left: "▌"}

// Left padding drops to 0 where the border is added, so the bar occupies the
// column the padding used to and the row's total width is unchanged — the
// unselected styles keep their padding and the two stay aligned.
var selectedTitleStyle = lipgloss.NewStyle().
	Padding(1, 1, 0, 0).
	Border(accentBorder, false, false, false, true).
	BorderForeground(selectionAccent).
	BorderBackground(selectedBg).
	Background(selectedBg).
	Foreground(selectedFg)

var selectedDescStyle = lipgloss.NewStyle().
	Padding(0, 1, 1, 0).
	Border(accentBorder, false, false, false, true).
	BorderForeground(selectionAccent).
	BorderBackground(selectedBg).
	Background(selectedBg).
	Foreground(selectedFg)

var mainTitle = lipgloss.NewStyle().
	Background(lipgloss.Color("62")).
	Foreground(lipgloss.Color("230"))

var autoYesStyle = lipgloss.NewStyle().
	Background(lipgloss.Color("#dde4f0")).
	Foreground(lipgloss.Color("#1a1a1a"))

type List struct {
	items         []*session.Instance
	selectedIdx   int
	height, width int
	renderer      *InstanceRenderer
	autoyes       bool

	// map of repo name to number of instances using it. Used to display the repo name only if there are
	// multiple repos in play.
	repos map[string]int
}

func NewList(spinner *spinner.Model, autoYes bool) *List {
	return &List{
		items:    []*session.Instance{},
		renderer: &InstanceRenderer{spinner: spinner},
		repos:    make(map[string]int),
		autoyes:  autoYes,
	}
}

// SetSize sets the height and width of the list.
func (l *List) SetSize(width, height int) {
	l.width = width
	l.height = height
	l.renderer.setWidth(width)
}

// SetSessionPreviewSize sets the height and width for the tmux sessions. This makes the stdout line have the correct
// width and height.
func (l *List) SetSessionPreviewSize(width, height int) (err error) {
	for i, item := range l.items {
		if !item.Started() || item.Paused() {
			continue
		}

		if innerErr := item.SetPreviewSize(width, height); innerErr != nil {
			err = errors.Join(
				err, fmt.Errorf("could not set preview size for instance %d: %v", i, innerErr))
		}
	}
	return
}

func (l *List) NumInstances() int {
	return len(l.items)
}

// InstanceRenderer handles rendering of session.Instance objects
type InstanceRenderer struct {
	spinner *spinner.Model
	width   int
}

func (r *InstanceRenderer) setWidth(width int) {
	r.width = AdjustPreviewWidth(width)
}

// ɹ and ɻ are other options.
const branchIcon = "Ꮧ"

// repoIcon marks a session running in the repository itself rather than in a
// worktree of its own. A distinct shape because the line means something
// different there: a directory, not a branch, and nothing about it is this
// session's alone.
const repoIcon = "⌂"

// minBranchWidth is the fewest characters of a branch name worth keeping. Below
// this the name stops being recognisable, so a badge that would push it there
// costs the row its identity to save its decoration.
const minBranchWidth = 6

// visibleBranchWidth reports how many characters of a branch name survive in a
// column of the given width, mirroring the truncation Render applies below.
func visibleBranchWidth(branch string, column int) int {
	width := runewidth.StringWidth(branch)
	switch {
	case column >= width:
		return width
	case column < 3:
		return 0
	default:
		return column - 3 // the ellipsis takes the rest
	}
}

// prMarker reports the one pull-request fact worth a character next to the CI
// verdict, or "" for the ordinary case where there is nothing to say.
//
// The three are mutually exclusive and ordered by what has to happen next. A
// conflict outranks any review verdict because it blocks the merge outright and
// is the author's to fix either way; an approval is only worth showing once
// nobody is asking for changes.
func prMarker(status ci.Status) (icon string, style lipgloss.Style) {
	switch {
	case status.Mergeable == ci.MergeConflicting:
		return ciConflictIcon, removedLinesStyle
	case status.Review == ci.ReviewChangesRequested:
		return ciChangesIcon, removedLinesStyle
	case status.Review == ci.ReviewApproved:
		return ciApprovedIcon, addedLinesStyle
	default:
		return "", lipgloss.Style{}
	}
}

// ciBadge renders a branch's CI verdict twice over: plain for width accounting,
// styled for display. Both are empty when there is nothing to report, which is
// also what a disabled feature and a not-yet-completed first lookup produce, so
// the badge appears only once it can say something true.
//
// The two halves must stay in step: plain is what the caller subtracts from the
// branch name's width budget, so any span added to styled has to be added to
// plain too, or the row overflows its pane.
func ciBadge(status ci.Status, bg lipgloss.TerminalColor) (plain, styled string) {
	var icon string
	var style lipgloss.Style

	switch status.State {
	case ci.StateSuccess:
		icon, style = ciSuccessIcon, addedLinesStyle
	case ci.StateFailure:
		icon, style = ciFailureIcon, removedLinesStyle
	case ci.StatePending:
		icon, style = ciPendingIcon, ciPendingStyle
	// The three terminal states name themselves instead of showing the PR number.
	// Nothing is going to change about them, so there is nothing to go and look at;
	// what matters is the state, and cs documents none of its glyphs anywhere.
	// They carry no marker either: a merged pull request's review verdict is
	// history, and a closed one's is moot.
	case ci.StateMerged:
		plain = ciMergedIcon + " merged"
		return plain, ciMergedStyle.Background(bg).Render(plain)
	case ci.StateClosed:
		plain = ciClosedIcon + " closed"
		return plain, pausedStyle.Background(bg).Render(plain)
	case ci.StateNoPR:
		plain = ciNoPRIcon + " no PR"
		return plain, pausedStyle.Background(bg).Render(plain)
	default:
		return "", ""
	}

	plain = icon
	if status.PRNumber > 0 {
		plain = fmt.Sprintf("%s #%d", icon, status.PRNumber)
	}
	styled = style.Background(bg).Render(plain)

	// The marker is a separate span because it carries its own colour: a green
	// approval next to a red cross is the whole point, and one style over both
	// would have to pick a side.
	if markerIcon, markerStyle := prMarker(status); markerIcon != "" {
		plain += " " + markerIcon
		styled += lipgloss.Style{}.Background(bg).Render(" ") +
			markerStyle.Background(bg).Render(markerIcon)
	}
	return plain, styled
}

func (r *InstanceRenderer) Render(i *session.Instance, idx int, selected bool, hasMultipleRepos bool) string {
	prefix := fmt.Sprintf(" %d. ", idx)
	if idx >= 10 {
		prefix = prefix[:len(prefix)-1]
	}
	titleS := selectedTitleStyle
	descS := selectedDescStyle
	if !selected {
		titleS = titleStyle
		descS = listDescStyle
	}

	// add spinner next to title if it's running
	var join string
	switch i.Status {
	case session.Running, session.Loading:
		join = fmt.Sprintf("%s ", r.spinner.View())
	case session.Ready:
		join = readyStyle.Render(readyIcon)
	case session.Paused:
		join = pausedStyle.Render(pausedIcon)
	default:
	}

	// Cut the title if it's too long
	titleText := i.Title
	widthAvail := r.width - 3 - runewidth.StringWidth(prefix) - 1
	if widthAvail > 0 && runewidth.StringWidth(titleText) > widthAvail {
		titleText = runewidth.Truncate(titleText, widthAvail-3, "...")
	}
	title := titleS.Render(lipgloss.JoinHorizontal(
		lipgloss.Left,
		lipgloss.Place(r.width-3, 1, lipgloss.Left, lipgloss.Center, fmt.Sprintf("%s %s", prefix, titleText)),
		" ",
		join,
	))

	stat := i.GetDiffStats()

	var diff string
	var addedDiff, removedDiff string
	if stat == nil || stat.Error != nil || stat.IsEmpty() {
		// Don't show diff stats if there's an error or if they don't exist
		addedDiff = ""
		removedDiff = ""
		diff = ""
	} else {
		addedDiff = fmt.Sprintf("+%d", stat.Added)
		removedDiff = fmt.Sprintf("-%d ", stat.Removed)
		// A space rather than a comma: the two counts are separate quantities, not
		// a list, and "+2200,-12" reads as one token. Same width either way, so the
		// accounting below is unaffected.
		diff = lipgloss.JoinHorizontal(
			lipgloss.Center,
			addedLinesStyle.Background(descS.GetBackground()).Render(addedDiff),
			lipgloss.Style{}.Background(descS.GetBackground()).Foreground(descS.GetForeground()).Render(" "),
			removedLinesStyle.Background(descS.GetBackground()).Render(removedDiff),
		)
	}

	remainingWidth := r.width
	remainingWidth -= runewidth.StringWidth(prefix)
	remainingWidth -= runewidth.StringWidth(branchIcon) // same width as repoIcon
	remainingWidth -= 2                                 // for the literal " " and "-" in the branchLine format string

	diffWidth := runewidth.StringWidth(addedDiff) + runewidth.StringWidth(removedDiff)
	if diffWidth > 0 {
		diffWidth += 1
	}

	// Use fixed width for diff stats to avoid layout issues
	remainingWidth -= diffWidth

	// The branch the worktree actually has checked out, not the one the session
	// was created with — see Instance.DisplayBranch.
	branch := i.DisplayBranch()
	rowIcon := branchIcon
	if i.NoWorktree() {
		// No branch to name. The directory it runs in is the useful fact, and
		// naming the repository's current HEAD here would claim a branch that is
		// not this session's and can change under it.
		rowIcon = repoIcon
		branch = filepath.Base(i.Path)
	}
	if i.Started() && hasMultipleRepos {
		repoName, err := i.RepoName()
		if err != nil {
			log.ErrorLog.Printf("could not get repo name in instance renderer: %v", err)
		} else {
			branch += fmt.Sprintf(" (%s)", repoName)
		}
	}
	// Reserve the CI badge out of the width budget before the branch is truncated,
	// so an overlong branch gives way to the verdict rather than pushing it off the
	// end of the line.
	ciPlain, ciStyled := ciBadge(i.GetCIStatus(), descS.GetBackground())
	ciWidth := runewidth.StringWidth(ciPlain)
	if ciWidth > 0 {
		ciWidth += 2 // the spaces either side of the badge in branchLine
	}
	// Up to a point: the branch name is the row's identity and the badge is an
	// extra, so on a pane too narrow for both it is the badge that gives way.
	// Otherwise a 20-column list renders an icon, an ellipsis and no name at all.
	if visibleBranchWidth(branch, remainingWidth-ciWidth) < minBranchWidth {
		ciStyled, ciWidth = "", 0
	}
	remainingWidth -= ciWidth

	// Don't show branch if there's no space for it. Or show ellipsis if it's too long.
	branchWidth := runewidth.StringWidth(branch)
	if remainingWidth < 0 {
		branch = ""
	} else if remainingWidth < branchWidth {
		if remainingWidth < 3 {
			branch = ""
		} else {
			// We know the remainingWidth is at least 4 and branch is longer than that, so this is safe.
			branch = runewidth.Truncate(branch, remainingWidth-3, "...")
		}
	}
	remainingWidth -= runewidth.StringWidth(branch)

	// Add spaces to fill the remaining width.
	spaces := ""
	if remainingWidth > 0 {
		spaces = strings.Repeat(" ", remainingWidth)
	}

	ciSegment := ""
	if ciStyled != "" {
		// The padding spaces have to carry the row background themselves. They sit
		// either side of an already-styled span whose trailing reset clears it, so a
		// bare " " here renders as a black gap on the selected row rather than picking
		// up its highlight. Same reason the diff separator below is styled.
		pad := lipgloss.Style{}.Background(descS.GetBackground()).Render(" ")
		ciSegment = pad + ciStyled + pad
	}

	// A space after the branch glyph, not a hyphen: "Ꮧ-TASK-5636" reads as though
	// the hyphen were part of the branch name. Still two literal characters, so
	// the width reserved for them above is unchanged.
	branchLine := fmt.Sprintf("%s %s %s%s%s%s", strings.Repeat(" ", len(prefix)), rowIcon, branch, spaces, ciSegment, diff)

	// join title and subtitle
	text := lipgloss.JoinVertical(
		lipgloss.Left,
		title,
		descS.Render(branchLine),
	)

	return text
}

func (l *List) String() string {
	const autoYesText = " auto-yes "

	// The count is otherwise only obtainable by counting rows. Omitted at zero,
	// where "· 0" says less than the empty-state message in the preview pane.
	titleText := " Instances "
	if len(l.items) > 0 {
		titleText = fmt.Sprintf(" Instances · %d ", len(l.items))
	}

	// Write the title.
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString("\n")

	// Write title line
	// add padding of 2 because the border on list items adds some extra characters
	titleWidth := AdjustPreviewWidth(l.width) + 2
	if !l.autoyes {
		b.WriteString(lipgloss.Place(
			titleWidth, 1, lipgloss.Left, lipgloss.Bottom, mainTitle.Render(titleText)))
	} else {
		title := lipgloss.Place(
			titleWidth/2, 1, lipgloss.Left, lipgloss.Bottom, mainTitle.Render(titleText))
		autoYes := lipgloss.Place(
			titleWidth-(titleWidth/2), 1, lipgloss.Right, lipgloss.Bottom, autoYesStyle.Render(autoYesText))
		b.WriteString(lipgloss.JoinHorizontal(
			lipgloss.Top, title, autoYes))
	}

	b.WriteString("\n")
	b.WriteString("\n")

	// Render the list.
	for i, item := range l.items {
		b.WriteString(l.renderer.Render(item, i+1, i == l.selectedIdx, len(l.repos) > 1))
		if i != len(l.items)-1 {
			b.WriteString("\n\n")
		}
	}
	return lipgloss.Place(l.width, l.height, lipgloss.Left, lipgloss.Top, b.String())
}

// Down selects the next item in the list.
func (l *List) Down() {
	if len(l.items) == 0 {
		return
	}
	if l.selectedIdx < len(l.items)-1 {
		l.selectedIdx++
	} else {
		l.selectedIdx = 0
	}
}

// Kill selects the next item in the list.
func (l *List) Kill() {
	if len(l.items) == 0 {
		return
	}
	targetInstance := l.items[l.selectedIdx]

	// Kill the tmux session
	if err := targetInstance.Kill(); err != nil {
		log.ErrorLog.Printf("could not kill instance: %v", err)
	}

	// If you delete the last one in the list, select the previous one.
	if l.selectedIdx == len(l.items)-1 {
		defer l.Up()
	}

	// Unregister the reponame.
	repoName, err := targetInstance.RepoName()
	if err != nil {
		log.ErrorLog.Printf("could not get repo name: %v", err)
	} else {
		l.rmRepo(repoName)
	}

	// Since there's items after this, the selectedIdx can stay the same.
	l.items = append(l.items[:l.selectedIdx], l.items[l.selectedIdx+1:]...)
}

func (l *List) Attach() (chan struct{}, error) {
	targetInstance := l.items[l.selectedIdx]
	return targetInstance.Attach()
}

// Up selects the prev item in the list.
func (l *List) Up() {
	if len(l.items) == 0 {
		return
	}
	if l.selectedIdx > 0 {
		l.selectedIdx--
	} else {
		l.selectedIdx = len(l.items) - 1
	}
}

func (l *List) addRepo(repo string) {
	if _, ok := l.repos[repo]; !ok {
		l.repos[repo] = 0
	}
	l.repos[repo]++
}

func (l *List) rmRepo(repo string) {
	if _, ok := l.repos[repo]; !ok {
		log.ErrorLog.Printf("repo %s not found", repo)
		return
	}
	l.repos[repo]--
	if l.repos[repo] == 0 {
		delete(l.repos, repo)
	}
}

// AddInstance adds a new instance to the list. It returns a finalizer function that should be called when the instance
// is started. If the instance was restored from storage or is paused, you can call the finalizer immediately.
// When creating a new one and entering the name, you want to call the finalizer once the name is done.
func (l *List) AddInstance(instance *session.Instance) (finalize func()) {
	l.items = append(l.items, instance)
	// The finalizer registers the repo name once the instance is started.
	return func() {
		repoName, err := instance.RepoName()
		if err != nil {
			log.ErrorLog.Printf("could not get repo name: %v", err)
			return
		}

		l.addRepo(repoName)
	}
}

// GetSelectedInstance returns the currently selected instance
func (l *List) GetSelectedInstance() *session.Instance {
	if len(l.items) == 0 {
		return nil
	}
	return l.items[l.selectedIdx]
}

// SetSelectedInstance sets the selected index. Noop if the index is out of bounds.
func (l *List) SetSelectedInstance(idx int) {
	if idx >= len(l.items) {
		return
	}
	l.selectedIdx = idx
}

// SelectInstance finds and selects the given instance in the list.
func (l *List) SelectInstance(target *session.Instance) {
	for i, inst := range l.items {
		if inst == target {
			l.SetSelectedInstance(i)
			return
		}
	}
}

// MoveUp swaps the selected instance with the one above it.
func (l *List) MoveUp() bool {
	if l.selectedIdx <= 0 || len(l.items) < 2 {
		return false
	}
	l.items[l.selectedIdx], l.items[l.selectedIdx-1] = l.items[l.selectedIdx-1], l.items[l.selectedIdx]
	l.selectedIdx--
	return true
}

// MoveDown swaps the selected instance with the one below it.
func (l *List) MoveDown() bool {
	if l.selectedIdx >= len(l.items)-1 || len(l.items) < 2 {
		return false
	}
	l.items[l.selectedIdx], l.items[l.selectedIdx+1] = l.items[l.selectedIdx+1], l.items[l.selectedIdx]
	l.selectedIdx++
	return true
}

// GetInstances returns all instances in the list
func (l *List) GetInstances() []*session.Instance {
	return l.items
}

// BadgeLegend explains the glyph vocabulary used in the instance list.
//
// It lives here, next to the glyphs and styles it describes, and is exported for
// the help screen rather than re-spelled there: a legend that names its own
// colours would drift from the rows it documents the first time one of them
// changed.
func BadgeLegend() []string {
	dim := pausedStyle
	pair := func(style lipgloss.Style, icon, label string) string {
		return style.Render(icon) + dim.Render("  "+label)
	}
	sep := dim.Render("    ")

	return []string{
		strings.Join([]string{
			pair(readyStyle, strings.TrimSpace(readyIcon), "ready"),
			pair(pausedStyle, strings.TrimSpace(pausedIcon), "paused"),
		}, sep),
		strings.Join([]string{
			pair(pausedStyle, branchIcon, "branch in its own worktree"),
			pair(pausedStyle, repoIcon, "runs in the repo itself"),
		}, sep),
		strings.Join([]string{
			pair(addedLinesStyle, ciSuccessIcon, "CI passed"),
			pair(removedLinesStyle, ciFailureIcon, "CI failed"),
			pair(ciPendingStyle, ciPendingIcon, "CI running"),
		}, sep),
		strings.Join([]string{
			pair(ciMergedStyle, ciMergedIcon, "merged"),
			pair(pausedStyle, ciClosedIcon, "closed"),
			pair(pausedStyle, ciNoPRIcon, "no PR"),
		}, sep),
		strings.Join([]string{
			pair(addedLinesStyle, ciApprovedIcon, "approved"),
			pair(removedLinesStyle, ciChangesIcon, "changes requested"),
			pair(removedLinesStyle, ciConflictIcon, "merge conflict"),
		}, sep),
	}
}
