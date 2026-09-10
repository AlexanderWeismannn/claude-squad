package ui

import (
	"adroit/log"
	"strings"

	"adroit/session"
	"adroit/session/dev"
	"adroit/theme"
	"github.com/charmbracelet/lipgloss"
)

func tabBorderWithBottom(left, middle, right string) lipgloss.Border {
	border := lipgloss.RoundedBorder()
	border.BottomLeft = left
	border.Bottom = middle
	border.BottomRight = right
	return border
}

var (
	inactiveTabBorder = tabBorderWithBottom("┴", "─", "┴")
	activeTabBorder   = tabBorderWithBottom("┘", " ", "└")
	highlightColor    lipgloss.TerminalColor
	// The two styles used to differ only in their bottom border, so the labels
	// rendered identically and which tab you were on was easy to misread. The
	// active one now carries the highlight colour and weight as well.
	inactiveTabStyle lipgloss.Style
	activeTabStyle   lipgloss.Style
	windowStyle      lipgloss.Style
)

func init() { theme.OnChange(applyTabTheme) }

func applyTabTheme() {
	highlightColor = theme.Color(theme.Accent)
	inactiveTabStyle = lipgloss.NewStyle().
		Border(inactiveTabBorder, true).
		BorderForeground(highlightColor).
		Foreground(theme.Color(theme.Muted)).
		AlignHorizontal(lipgloss.Center)
	activeTabStyle = inactiveTabStyle.
		Border(activeTabBorder, true).
		Foreground(highlightColor).
		Bold(true).
		AlignHorizontal(lipgloss.Center)
	windowStyle = lipgloss.NewStyle().
		BorderForeground(highlightColor).
		Border(lipgloss.NormalBorder(), false, true, true, true)
}

const (
	PreviewTab int = iota
	DiffTab
	TerminalTab
	RunTab
)

type Tab struct {
	Name   string
	Render func(width int, height int) string
}

// TabbedWindow has tabs at the top of a pane which can be selected. The tabs
// take up one rune of height.
type TabbedWindow struct {
	tabs []string

	activeTab int
	height    int
	width     int

	preview  *PreviewPane
	diff     *DiffPane
	terminal *TerminalPane
	run      *RunPane
	instance *session.Instance

	// devStackTitle is the session the development stack runs for, and
	// devStackState its collapsed verdict. Pushed in on the app's metadata tick
	// rather than read from the stack here: Snapshot asks tmux whether its
	// session exists, which forks a process, and this renders every frame.
	devStackTitle string
	devStackState dev.LampState
}

// SetDevStack records which session the development stack is running for, and
// how it is doing, so the Run tab can say so from whichever tab you are on.
func (w *TabbedWindow) SetDevStack(title string, state dev.LampState) {
	w.devStackTitle, w.devStackState = title, state
}

// runTabLabel decorates the Run tab with the stack's state.
//
// On the tab rather than only in the list, because the question -- is the stack
// running, and is it running for THIS session -- is one you ask from whichever
// tab you happen to be on, and the list badge only marks the row that owns it.
func (w *TabbedWindow) runTabLabel(width int) string {
	const base = "Run"
	if w.devStackTitle == "" {
		return base
	}

	glyph, style := devStackIcon, pausedStyle // running, but for another session
	if w.instance != nil && w.instance.Title == w.devStackTitle {
		switch w.devStackState {
		case dev.LampUp:
			glyph, style = lampUpGlyph, runUpStyle
		case dev.LampDown:
			glyph, style = lampDownGlyph, runDownStyle
		default:
			glyph, style = lampPendingGlyph, runPendingStyle
		}
	}

	// A tab too narrow for the suffix would wrap it onto a second row and take
	// the whole bar with it, so the label gives way rather than the layout.
	if width < len(base)+2 {
		return base
	}
	return base + " " + style.Render(glyph)
}

func NewTabbedWindow(preview *PreviewPane, diff *DiffPane, terminal *TerminalPane, runPane *RunPane) *TabbedWindow {
	return &TabbedWindow{
		tabs: []string{
			"Preview",
			"Diff",
			"Terminal",
			"Run",
		},
		preview:  preview,
		diff:     diff,
		terminal: terminal,
		run:      runPane,
	}
}

func (w *TabbedWindow) SetInstance(instance *session.Instance) {
	w.instance = instance
}

// AdjustPreviewWidth adjusts the width of the preview pane to be 90% of the provided width.
func AdjustPreviewWidth(width int) int {
	return int(float64(width) * 0.9)
}

func (w *TabbedWindow) SetSize(width, height int) {
	// The window draws its own border around this width, so its footprint on
	// screen is width + frame. Below about twenty columns the 90% above is no
	// longer enough to pay for that, and the pane rendered wider than the budget
	// it was given -- pushing the composed frame past the edge of the terminal.
	w.width = min(AdjustPreviewWidth(width), width-windowStyle.GetHorizontalFrameSize())
	if w.width < 0 {
		w.width = 0
	}
	w.height = height

	// Calculate the content height by subtracting:
	// 1. Tab height (including border and padding)
	// 2. Window style vertical frame size
	// 3. Additional padding/spacing (2 for the newline and spacing)
	tabHeight := activeTabStyle.GetVerticalFrameSize() + 1
	contentHeight := height - tabHeight - windowStyle.GetVerticalFrameSize() - 2
	contentWidth := w.width - windowStyle.GetHorizontalFrameSize()

	w.preview.SetSize(contentWidth, contentHeight)
	w.diff.SetSize(contentWidth, contentHeight)
	w.terminal.SetSize(contentWidth, contentHeight)
	w.run.SetSize(contentWidth, contentHeight)
}

func (w *TabbedWindow) GetPreviewSize() (width, height int) {
	return w.preview.width, w.preview.height
}

func (w *TabbedWindow) Toggle() {
	w.activeTab = (w.activeTab + 1) % len(w.tabs)
}

// UpdatePreview updates the content of the preview pane. instance may be nil.
func (w *TabbedWindow) UpdatePreview(instance *session.Instance) error {
	if w.activeTab != PreviewTab {
		return nil
	}
	return w.preview.UpdateContent(instance)
}

// ApplyPreviewCapture hands the preview pane a capture taken off the event loop.
// A no-op unless the preview tab is showing, which is the only state the tick
// captures in.
func (w *TabbedWindow) ApplyPreviewCapture(instance *session.Instance, content string) {
	if w.activeTab != PreviewTab {
		return
	}
	w.preview.ApplyCapture(instance, content)
}

func (w *TabbedWindow) UpdateDiff(instance *session.Instance) {
	if w.activeTab != DiffTab {
		return
	}
	w.diff.SetDiff(instance)
}

// UpdateRun updates the run pane content. Only updates when the run tab is active.
func (w *TabbedWindow) UpdateRun(instance *session.Instance) error {
	if w.activeTab != RunTab {
		return nil
	}
	return w.run.UpdateContent(instance)
}

// SelectRunTab makes the run tab active.
func (w *TabbedWindow) SelectRunTab() {
	w.activeTab = RunTab
}

// IsInRunTab reports whether the run tab is currently active.
func (w *TabbedWindow) IsInRunTab() bool {
	return w.activeTab == RunTab
}

// UpdateTerminal updates the terminal pane content. Only updates when terminal tab is active.
func (w *TabbedWindow) UpdateTerminal(instance *session.Instance) error {
	if w.activeTab != TerminalTab {
		return nil
	}
	return w.terminal.UpdateContent(instance)
}

// ResetPreviewToNormalMode resets the preview pane to normal mode
func (w *TabbedWindow) ResetPreviewToNormalMode(instance *session.Instance) error {
	return w.preview.ResetToNormalMode(instance)
}

// Add these new methods for handling scroll events
func (w *TabbedWindow) ScrollUp() {
	switch w.activeTab {
	case PreviewTab:
		err := w.preview.ScrollUp(w.instance)
		if err != nil {
			log.InfoLog.Printf("tabbed window failed to scroll up: %v", err)
		}
	case DiffTab:
		w.diff.ScrollUp()
	case RunTab:
		if err := w.run.ScrollUp(); err != nil {
			log.InfoLog.Printf("tabbed window failed to scroll run pane up: %v", err)
		}
	case TerminalTab:
		if err := w.terminal.ScrollUp(); err != nil {
			log.InfoLog.Printf("tabbed window failed to scroll terminal up: %v", err)
		}
	}
}

func (w *TabbedWindow) ScrollDown() {
	switch w.activeTab {
	case PreviewTab:
		err := w.preview.ScrollDown(w.instance)
		if err != nil {
			log.InfoLog.Printf("tabbed window failed to scroll down: %v", err)
		}
	case DiffTab:
		w.diff.ScrollDown()
	case RunTab:
		if err := w.run.ScrollDown(); err != nil {
			log.InfoLog.Printf("tabbed window failed to scroll run pane down: %v", err)
		}
	case TerminalTab:
		if err := w.terminal.ScrollDown(); err != nil {
			log.InfoLog.Printf("tabbed window failed to scroll terminal down: %v", err)
		}
	}
}

// IsInPreviewTab returns true if the preview tab is currently active
func (w *TabbedWindow) IsInPreviewTab() bool {
	return w.activeTab == PreviewTab
}

// IsInDiffTab returns true if the diff tab is currently active
func (w *TabbedWindow) IsInDiffTab() bool {
	return w.activeTab == DiffTab
}

// IsInTerminalTab returns true if the terminal tab is currently active
func (w *TabbedWindow) IsInTerminalTab() bool {
	return w.activeTab == TerminalTab
}

// GetActiveTab returns the currently active tab index
func (w *TabbedWindow) GetActiveTab() int {
	return w.activeTab
}

// AttachRun attaches to the dev stack's tmux session.
func (w *TabbedWindow) AttachRun() (chan struct{}, error) {
	return w.run.Attach()
}

// IsRunInScrollMode reports whether the run pane is in scroll mode.
func (w *TabbedWindow) IsRunInScrollMode() bool {
	return w.run.IsScrolling()
}

// ResetRunToNormalMode exits scroll mode on the run pane.
func (w *TabbedWindow) ResetRunToNormalMode() {
	w.run.ResetToNormalMode()
}

// AttachTerminal attaches to the terminal tmux session
func (w *TabbedWindow) AttachTerminal() (chan struct{}, error) {
	return w.terminal.Attach()
}

// CleanupTerminal closes the terminal session
func (w *TabbedWindow) CleanupTerminal() {
	w.terminal.Close()
}

// CleanupTerminalForInstance closes the cached terminal session for the given instance title.
func (w *TabbedWindow) CleanupTerminalForInstance(title string) {
	w.terminal.CloseForInstance(title)
}

// IsPreviewInScrollMode returns true if the preview pane is in scroll mode
func (w *TabbedWindow) IsPreviewInScrollMode() bool {
	return w.preview.isScrolling
}

// IsTerminalInScrollMode returns true if the terminal pane is in scroll mode
func (w *TabbedWindow) IsTerminalInScrollMode() bool {
	return w.terminal.IsScrolling()
}

// ResetTerminalToNormalMode exits scroll mode on the terminal pane
func (w *TabbedWindow) ResetTerminalToNormalMode() {
	w.terminal.ResetToNormalMode()
}

func (w *TabbedWindow) String() string {
	if w.width == 0 || w.height == 0 {
		return ""
	}

	var renderedTabs []string

	totalTabWidth := w.width + windowStyle.GetHorizontalFrameSize()
	tabWidth := totalTabWidth / len(w.tabs)
	lastTabWidth := totalTabWidth - tabWidth*(len(w.tabs)-1)
	tabHeight := activeTabStyle.GetVerticalFrameSize() + 1 // get padding border margin size + 1 for character height

	for i, t := range w.tabs {
		width := tabWidth
		if i == len(w.tabs)-1 {
			width = lastTabWidth
		}

		var style lipgloss.Style
		isFirst, isLast, isActive := i == 0, i == len(w.tabs)-1, i == w.activeTab
		if isActive {
			style = activeTabStyle
		} else {
			style = inactiveTabStyle
		}
		border, _, _, _, _ := style.GetBorder()
		if isFirst && isActive {
			border.BottomLeft = "│"
		} else if isFirst {
			border.BottomLeft = "├"
		} else if isLast && isActive {
			border.BottomRight = "│"
		} else if isLast {
			border.BottomRight = "┤"
		}
		style = style.Border(border)
		inner := width - style.GetHorizontalFrameSize()
		style = style.Width(inner)
		if i == RunTab {
			t = w.runTabLabel(inner)
		}
		// A label wider than its tab wraps onto a second row, and one two-row tab
		// takes the whole bar with it: at 60 columns "Terminal" broke across two
		// lines and the tabs either side of it came apart. The name gives way
		// rather than the layout -- the same trade the Run tab's badge makes.
		if inner <= 0 {
			t = ""
		} else {
			t = clip(t, inner)
		}
		renderedTabs = append(renderedTabs, style.Render(t))
	}

	row := lipgloss.JoinHorizontal(lipgloss.Top, renderedTabs...)
	var content string
	switch w.activeTab {
	case PreviewTab:
		content = w.preview.String()
	case DiffTab:
		content = w.diff.String()
	case TerminalTab:
		content = w.terminal.String()
	case RunTab:
		content = w.run.String()
	}
	window := windowStyle.Render(
		lipgloss.Place(
			w.width, w.height-1-windowStyle.GetVerticalFrameSize()-tabHeight,
			lipgloss.Left, lipgloss.Top, content))

	// One blank row above the tabs, matching the single row the list leads with,
	// so the two panes start level. A bare "\n" is two rows, not one.
	composed := lipgloss.JoinVertical(lipgloss.Left, "", row, window)

	// The window is a fixed-size pane, so it must occupy exactly the rows it was
	// given. A pane whose content does not fit -- the splash in a short terminal
	// is the one that does it -- would otherwise push the composed view past the
	// bottom of the screen, and the whole thing scrolls by a row on every redraw.
	if lines := strings.Split(composed, "\n"); w.height > 0 && len(lines) > w.height {
		composed = strings.Join(lines[:w.height], "\n")
	}
	return composed
}
