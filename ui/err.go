package ui

import (
	"claude-squad/theme"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

type ErrBox struct {
	height, width int
	err           error
}

// errIcon names the line as an error without relying on colour alone -- the box
// is one row in a busy footer and a bare red string is easy to miss.
const errIcon = "✗ "

// Pure #FF0000 is harsher than anything else on screen and reads as a crash
// rather than as "that did not work". theme.Danger is the red the diff stats and
// the failing-build glyph already use.
var errStyle lipgloss.Style

func init() { theme.OnChange(applyErrTheme) }

func applyErrTheme() {
	errStyle = lipgloss.NewStyle().Foreground(theme.Color(theme.Danger))
}

func NewErrBox() *ErrBox {
	return &ErrBox{}
}

func (e *ErrBox) SetError(err error) {
	e.err = err
}

func (e *ErrBox) Clear() {
	e.err = nil
}

func (e *ErrBox) SetSize(width, height int) {
	e.width = width
	e.height = height
}

func (e *ErrBox) String() string {
	var err string
	if e.err != nil {
		// The box is one row, so a multi-line error has to collapse. " · " reads as
		// a separator where "//" read as part of a path.
		lines := strings.Split(strings.TrimSpace(e.err.Error()), "\n")
		for i := range lines {
			lines[i] = strings.TrimSpace(lines[i])
		}
		err = errIcon + strings.Join(lines, " · ")
		if runewidth.StringWidth(err) > e.width-3 && e.width-3 >= 0 {
			err = runewidth.Truncate(err, e.width-3, "…")
		}
	}
	return lipgloss.Place(e.width, e.height, lipgloss.Center, lipgloss.Center, errStyle.Render(err))
}
