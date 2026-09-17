package tui

import (
	"strings"

	"charm.land/bubbles/v2/viewport"
	"charm.land/lipgloss/v2"
)

// viewportHeight is the number of rows a scrolling body may occupy.
//
// pinFooter pins the footer to the bottom of the frame and truncates whatever
// body it is handed, so a body sized independently of the footer loses its last
// rows the moment the footer grows past one line. Clustered hint grids are
// several lines tall, so the budget has to shrink with them; the constant
// leaves room for the title, the optional banner, and the blank line between
// them, and reproduces the previous fixed height exactly for a one-line footer.
func (m *model) viewportHeight() int {
	return max(4, m.height-7-max(1, lipgloss.Height(m.footer())))
}

// scrollLines windows lines into exactly height rows, keeping the first sticky
// rows pinned above an independently scrolling body.
//
// It returns a fixed-height block rather than a string so that two columns can
// be scrolled separately and still line up when joined: a column that rendered
// short would otherwise pull the divider and every row beside it out of
// alignment. A negative cursorLine means nothing steers the body but the caller
// owned offset, which is what keeps a preview from following a picker cursor.
func (m *model) scrollLines(lines []string, cursorLine, sticky, height, width int, scroll *int) []string {
	height = max(1, height)
	sticky = max(0, min(min(sticky, len(lines)), height-1))
	bodyHeight := max(1, height-sticky)
	bodyViewport := viewport.New(
		viewport.WithWidth(max(1, width)),
		viewport.WithHeight(bodyHeight),
	)
	bodyViewport.SetContentLines(lines[sticky:])
	// The round trip through the viewport clamps a stale offset, so a plan that
	// shrank under the reader cannot leave the column parked past its content.
	bodyViewport.SetYOffset(*scroll)
	if cursorLine >= 0 {
		cursor := max(0, cursorLine-sticky)
		if cursor <= 1 {
			bodyViewport.GotoTop()
		} else {
			bodyViewport.EnsureVisible(cursor, 0, 0)
		}
	}
	*scroll = bodyViewport.YOffset()

	out := make([]string, 0, height)
	out = append(out, lines[:sticky]...)
	out = append(out, strings.Split(bodyViewport.View(), "\n")...)
	for len(out) < height {
		out = append(out, "")
	}
	return out[:height]
}

func (m *model) scrollViewport(rendered string, cursorLine, sticky int, scroll *int) string {
	lines := m.scrollLines(strings.Split(rendered, "\n"), cursorLine, sticky,
		m.viewportHeight(), m.contentWidth(), scroll)
	return strings.Join(lines, "\n")
}

func (m *model) plannerViewport(rendered string, cursorLine int) string {
	return m.scrollViewport(rendered, cursorLine, 2, &m.plannerScroll)
}
