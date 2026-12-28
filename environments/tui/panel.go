package envtui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	panelPaddingX    = 3
	panelBorder      = 1
	barHeight        = 1
	minTitleWidth    = 12
	roomyHeight      = 20
	roomyPanelHeight = 12
)

type rect struct {
	x      int
	y      int
	width  int
	height int
}

func (r rect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.width && y >= r.y && y < r.y+r.height
}

func (r rect) interior() rect {
	paddingY := panelBorder
	if r.height >= roomyPanelHeight {
		paddingY++
	}
	return rect{
		x:      r.x + panelPaddingX,
		y:      r.y + paddingY,
		width:  max(1, r.width-2*panelPaddingX),
		height: max(1, r.height-2*paddingY),
	}
}

func headerHeight(height int) int {
	if height < roomyHeight {
		return barHeight
	}
	return barHeight + 2
}

func bodyBounds(width, height int) rect {
	header := headerHeight(height)
	return rect{y: header, width: width, height: height - header - barHeight}
}

type panel struct {
	title  string
	status string
	action string
	lines  []string
}

func (t *theme) renderPanel(bounds rect, p panel) string {
	interior := bounds.interior()
	rows := make([]string, 0, bounds.height)
	rows = append(rows, t.borderRow("╭", "╮", bounds.width, p.title, p.status))
	side := t.border.Render("│")
	gap := strings.Repeat(" ", panelPaddingX-panelBorder)
	first := interior.y - bounds.y - panelBorder
	for i := range bounds.height - 2*panelBorder {
		line := ""
		if index := i - first; index >= 0 && index < min(len(p.lines), interior.height) {
			line = p.lines[index]
		}
		rows = append(rows, side+gap+fit(line, interior.width)+gap+side)
	}
	rows = append(rows, t.borderRow("╰", "╯", bounds.width, "", p.action))
	return strings.Join(rows, "\n")
}

func (t *theme) borderRow(left, right string, width int, title, status string) string {
	available := width - 4
	if status != "" {
		status = " " + status + " "
	}
	if title != "" {
		if available-lipgloss.Width(status) < minTitleWidth {
			status = ""
		}
		title = " " + ansi.Truncate(title, available-lipgloss.Width(status)-2, "…") + " "
	}
	fill := max(0, available-lipgloss.Width(title)-lipgloss.Width(status))
	return t.border.Render(left+"─") + title + t.border.Render(strings.Repeat("─", fill)) + status + t.border.Render("─"+right)
}

func (t *theme) renderHeader(width, height int, left string, right []string) string {
	bar := t.renderBar(width, left, right)
	if headerHeight(height) == barHeight {
		return bar
	}
	blank := strings.Repeat(" ", width)
	return blank + "\n" + bar + "\n" + blank
}

func (t *theme) renderBar(width int, left string, right []string) string {
	available := width - lipgloss.Width(left) - 3
	status := joinFitting(right, "  ", available)
	return fit(" "+left, width-lipgloss.Width(status)-1) + status + " "
}

func (t *theme) renderHint(hint keyHint, active bool) string {
	label := t.muted
	if active {
		label = t.toggled
	}
	return t.accent.Render(hint.keys) + " " + label.Render(hint.label)
}

func joinFitting(parts []string, separator string, width int) string {
	joined := ""
	for i, part := range parts {
		next := part
		if i > 0 {
			next = joined + separator + part
		}
		if lipgloss.Width(next) > width {
			break
		}
		joined = next
	}
	return joined
}

func fit(line string, width int) string {
	line = ansi.Truncate(line, max(0, width), "…")
	return line + strings.Repeat(" ", max(0, width-lipgloss.Width(line)))
}
