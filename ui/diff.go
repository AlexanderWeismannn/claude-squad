package ui

import (
	"adroit/session"
	"adroit/theme"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
)

var (
	AdditionStyle lipgloss.Style
	DeletionStyle lipgloss.Style
	HunkStyle     lipgloss.Style
)

type DiffPane struct {
	viewport viewport.Model
	diff     string
	stats    string
	width    int
	height   int

	// srcInstance and srcAt identify the diff the pane has already colourised.
	//
	// SetDiff runs on every preview tick, and colourising is a per-line restyle
	// of the whole diff plus a join of the result: measured at 2.4ms and 1.7MB
	// allocated for a 200KB diff, which at ten ticks a second was 17MB/s of
	// garbage to redraw something that had not changed. The instance stamps its
	// stats when it recomputes them, so the pair is exact -- no hashing, and no
	// chance of missing a change that kept the same size.
	srcInstance *session.Instance
	srcAt       time.Time
}

func NewDiffPane() *DiffPane {
	return &DiffPane{
		viewport: viewport.New(0, 0),
	}
}

func (d *DiffPane) SetSize(width, height int) {
	d.width = width
	d.height = height
	d.viewport.Width = width
	d.viewport.Height = height
	// Update viewport content if diff exists
	if d.diff != "" || d.stats != "" {
		d.viewport.SetContent(lipgloss.JoinVertical(lipgloss.Left, d.stats, d.diff))
	}
}

func (d *DiffPane) SetDiff(instance *session.Instance) {
	// Built where it is used, not up front: this is a full-pane string, and
	// SetDiff runs on every preview tick, where the ordinary case returns without
	// needing it at all.
	centeredFallbackMessage := func() string {
		return d.centered("No changes")
	}

	if instance == nil || !instance.Started() {
		d.forget()
		d.viewport.SetContent(centeredFallbackMessage())
		return
	}

	stats := instance.GetDiffStats()
	if stats == nil {
		// Show loading message if worktree is not ready
		d.forget()
		d.viewport.SetContent(d.centered("Setting up worktree..."))
		return
	}

	if stats.Error != nil {
		d.forget()
		d.viewport.SetContent(d.centered(fmt.Sprintf("Error: %v", stats.Error)))
		return
	}

	if stats.IsEmpty() {
		d.stats = ""
		d.diff = ""
		d.srcInstance, d.srcAt = nil, time.Time{}
		d.viewport.SetContent(centeredFallbackMessage())
	} else {
		// Already rendered, and the stats have not been recomputed since.
		if d.srcInstance == instance && d.srcAt.Equal(instance.DiffStatsAt()) && d.diff != "" {
			return
		}
		d.srcInstance, d.srcAt = instance, instance.DiffStatsAt()
		additions := AdditionStyle.Render(fmt.Sprintf("%d additions(+)", stats.Added))
		deletions := DeletionStyle.Render(fmt.Sprintf("%d deletions(-)", stats.Removed))
		d.stats = lipgloss.JoinHorizontal(lipgloss.Center, additions, " ", deletions)
		d.diff = colorizeDiff(stats.Content)
		d.viewport.SetContent(lipgloss.JoinVertical(lipgloss.Left, d.stats, d.diff))
	}
}

// centered fills the pane with one message.
func (d *DiffPane) centered(message string) string {
	return lipgloss.Place(d.width, d.height, lipgloss.Center, lipgloss.Center, message)
}

// forget drops the colourised diff and what identified it, so the next real diff
// is rebuilt rather than compared against a stale stamp.
func (d *DiffPane) forget() {
	d.diff, d.stats = "", ""
	d.srcInstance, d.srcAt = nil, time.Time{}
}

func (d *DiffPane) String() string {
	return d.viewport.View()
}

// ScrollUp scrolls the viewport up
func (d *DiffPane) ScrollUp() {
	d.viewport.LineUp(1)
}

// ScrollDown scrolls the viewport down
func (d *DiffPane) ScrollDown() {
	d.viewport.LineDown(1)
}

func colorizeDiff(diff string) string {
	var coloredOutput strings.Builder

	lines := strings.Split(diff, "\n")
	for _, line := range lines {
		if len(line) > 0 {
			if strings.HasPrefix(line, "@@") {
				// Color hunk headers cyan
				coloredOutput.WriteString(HunkStyle.Render(line) + "\n")
			} else if line[0] == '+' && (len(line) == 1 || line[1] != '+') {
				// Color added lines green, excluding metadata like '+++'
				coloredOutput.WriteString(AdditionStyle.Render(line) + "\n")
			} else if line[0] == '-' && (len(line) == 1 || line[1] != '-') {
				// Color removed lines red, excluding metadata like '---'
				coloredOutput.WriteString(DeletionStyle.Render(line) + "\n")
			} else {
				// Print metadata and unchanged lines without color
				coloredOutput.WriteString(line + "\n")
			}
		} else {
			// Preserve empty lines
			coloredOutput.WriteString("\n")
		}
	}

	return coloredOutput.String()
}

func init() { theme.OnChange(applyDiffTheme) }

func applyDiffTheme() {
	AdditionStyle = lipgloss.NewStyle().Foreground(theme.Color(theme.Success))
	DeletionStyle = lipgloss.NewStyle().Foreground(theme.Color(theme.Danger))
	HunkStyle = lipgloss.NewStyle().Foreground(theme.Color(theme.Info))
}
