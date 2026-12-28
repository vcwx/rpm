package envtui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

const (
	minWidth       = 24
	minHeight      = 8
	stackWidth     = 90
	compactWidth   = 50
	rosterMinWidth = 32
	rosterMaxWidth = 56
	glyphWidth     = 2
	cpuWidth       = 7
	memoryWidth    = 8
	restartWidth   = 2
	metricsWidth   = cpuWidth + memoryWidth + restartWidth
	minLabelWidth  = 8
	helpKeysWidth  = 17
	pauseIcon      = "▌▌"
)

type dashboardLayout struct {
	roster rect
	logs   rect
}

func (m dashboardModel) layout() dashboardLayout {
	body := bodyBounds(m.width, m.height)
	if m.focusMode {
		return dashboardLayout{logs: body}
	}
	roster, logs := body, body
	if m.width < stackWidth {
		roster.height = max(min(len(m.rosterRows())+4*panelBorder, body.height*2/5), 2*panelBorder+1)
		logs.y += roster.height
		logs.height -= roster.height
		return dashboardLayout{roster: roster, logs: logs}
	}
	label := 0
	for _, unit := range m.state.units {
		label = max(label, lipgloss.Width(unit.Ref))
	}
	content := glyphWidth + label + metricsWidth + 2*panelPaddingX
	roster.width = min(max(content, rosterMinWidth), rosterMaxWidth, m.width*2/5)
	logs.x = roster.width
	logs.width -= roster.width
	return dashboardLayout{roster: roster, logs: logs}
}

func (m *dashboardModel) resizeLogs() {
	area := m.layout().logs.interior()
	m.logs.width, m.logs.height = area.width, area.height
}

func (m dashboardModel) View() string {
	if m.width < minWidth || m.height < minHeight {
		return m.theme.muted.Render("rpm env · enlarge the terminal")
	}
	if m.showHelp {
		return m.renderHelp()
	}
	m.resizeLogs()
	layout := m.layout()
	body := m.renderLogs(layout.logs)
	switch {
	case m.focusMode:
	case layout.logs.x > 0:
		body = lipgloss.JoinHorizontal(lipgloss.Top, m.renderRoster(layout.roster), body)
	default:
		body = m.renderRoster(layout.roster) + "\n" + body
	}
	return m.zones.Scan(m.renderHeader() + "\n" + body + "\n" + m.renderFooter())
}

func (m dashboardModel) renderHeader() string {
	summary := summarize(m.state.units)
	left := m.theme.badge.Render("RPM")
	if m.stopping {
		left += "  " + m.theme.status(statusReloading).Render("stopping, press q again to force quit")
	}

	environment := m.theme.status(summary.status()).Render("● " + m.state.blueprint)
	right := []string{environment + " " + m.theme.muted.Render(formatDuration(time.Since(m.startedAt)))}
	count := func(status unitStatus, total int) {
		if total > 0 {
			label := fmt.Sprintf("%s %d %s", statusGlyph(status, m.spinnerTicks), total, status)
			right = append(right, m.theme.status(status).Render(label))
		}
	}
	count(statusFailed, summary.failed)
	count(statusReloading, summary.reloading)
	right = append(right,
		m.theme.muted.Render("CPU ")+m.theme.text.Render(formatCPU(m.metricsTotal.CPU)),
		m.theme.muted.Render("MEM ")+m.theme.text.Render(formatBytes(m.metricsTotal.MemBytes)),
	)
	return m.theme.renderHeader(m.width, m.height, left, right)
}

type rosterRow struct {
	group unitKind
	unit  unitState
	index int
}

func (m dashboardModel) rosterRows() []rosterRow {
	rows := []rosterRow{{}}
	group := unitKind("")
	for i, unit := range m.visibleUnits() {
		if unit.Kind != group {
			group = unit.Kind
			rows = append(rows, rosterRow{group: group})
		}
		rows = append(rows, rosterRow{unit: unit, index: i + 1})
	}
	return rows
}

func (m dashboardModel) renderRoster(bounds rect) string {
	interior := bounds.interior()
	showMetrics := interior.width >= glyphWidth+minLabelWidth+metricsWidth
	rows := m.rosterRows()
	groups := 0
	for _, row := range rows {
		if row.group != "" {
			groups++
		}
	}
	spaced := len(rows)+groups <= interior.height

	lines := make([]string, 0, len(rows)+groups)
	selected, headers := 0, 0
	for _, row := range rows {
		if row.group != "" {
			if spaced {
				lines = append(lines, "")
			}
			lines = append(lines, m.renderGroup(row.group, interior.width, showMetrics && headers == 0))
			headers++
			continue
		}
		if row.unit.Ref == m.selected {
			selected = len(lines)
		}
		var line string
		if row.index == 0 {
			line = m.renderAll(interior.width)
		} else {
			line = m.renderUnit(row, interior.width, showMetrics)
		}
		lines = append(lines, m.zones.Mark(zoneRow(m.zonePrefix, row.index), line))
	}

	status := ""
	switch {
	case m.filtering || m.filter != "":
		status = m.theme.accent.Render("/" + m.filter)
	case !m.state.showDependencies:
		status = m.theme.muted.Render("deps hidden")
	}
	start, count := visibleWindow(len(lines), selected, interior.height)
	return m.theme.renderPanel(bounds, panel{
		title:  m.theme.accent.Render("PROCESSES"),
		status: status,
		lines:  lines[start : start+count],
	})
}

func (m dashboardModel) rowStyle(ref string) lipgloss.Style {
	if ref == m.selected {
		return m.theme.cursor
	}
	return m.theme.r.NewStyle()
}

func (m dashboardModel) renderGroup(kind unitKind, width int, showMetrics bool) string {
	label := groupLabel(kind)
	if showMetrics {
		columns := fmt.Sprintf("%*s%*s", cpuWidth, "CPU", memoryWidth, "MEM") + strings.Repeat(" ", restartWidth)
		label = fit(label, width-metricsWidth) + columns
	}
	return m.theme.muted.Render(label)
}

func (m dashboardModel) renderAll(width int) string {
	row := m.rowStyle("")
	return m.theme.accent.Inherit(row).Render("≡ ") + m.theme.text.Inherit(row).Render(fit("All bundles", width-glyphWidth))
}

func (m dashboardModel) renderUnit(row rosterRow, width int, showMetrics bool) string {
	unit := row.unit
	style := m.rowStyle(unit.Ref)
	label := m.theme.text
	if unit.Status == statusFailed {
		label = m.theme.failed
	}
	restart := style.Render(strings.Repeat(" ", restartWidth))
	if unit.Kind == kindTarget {
		icon := m.theme.status(statusReloading).Inherit(style).Render("↻")
		restart = style.Render(" ") + m.zones.Mark(zoneRestart(m.zonePrefix, row.index), icon)
	}
	columns := ""
	labelWidth := width - glyphWidth - restartWidth
	if showMetrics {
		cpu, memory := "—", "—"
		if sample, ok := m.targetMetrics[unit.Ref]; ok {
			cpu, memory = formatCPU(sample.CPU), formatBytes(sample.MemBytes)
		}
		columns = m.theme.muted.Inherit(style).Render(fmt.Sprintf("%*s%*s", cpuWidth, cpu, memoryWidth, memory))
		labelWidth -= cpuWidth + memoryWidth
	}
	return m.theme.status(unit.Status).Inherit(style).Render(statusGlyph(unit.Status, m.spinnerTicks)+" ") +
		label.Inherit(style).Render(fit(unit.Ref, labelWidth)) + columns + restart
}

func (m dashboardModel) renderLogs(bounds rect) string {
	source := m.logSource()
	name, waiting := m.theme.strong.Render("All bundles"), "Waiting for output"
	if unit, ok := m.selectedUnit(); ok {
		status := m.theme.status(unit.Status).Render(statusGlyph(unit.Status, m.spinnerTicks))
		name, waiting = m.theme.strong.Render(unit.Ref)+" "+status, "No output from "+unit.Ref+" yet"
	}
	width := bounds.interior().width
	lines := m.logs.render(source, m.theme)
	if source.count == 0 {
		lines = []string{m.theme.muted.Render(waiting)}
	}
	return m.theme.renderPanel(bounds, panel{
		title:  m.theme.accent.Render("LOGS") + "  " + name,
		status: m.logStatus(source, width),
		action: m.latestAction(source, width),
		lines:  lines,
	})
}

func (m dashboardModel) logStatus(source logSource, width int) string {
	var parts []string
	if width >= compactWidth {
		parts = append(parts, m.theme.muted.Render(countLines(source.count)))
	}
	if m.logs.paused {
		parts = append(parts, m.theme.status(statusReloading).Render(pauseIcon))
	}
	return strings.Join(parts, "  ")
}

func (m dashboardModel) latestAction(source logSource, width int) string {
	if !m.logs.paused {
		return ""
	}
	label := "↓ Jump to latest"
	if below := m.logs.linesBelow(source); below > 0 {
		label += " · " + countLines(below) + " below"
	}
	if lipgloss.Width(label)+4 > width {
		label = "↓"
	}
	return m.zones.Mark(m.zonePrefix+zoneLatest, m.theme.badge.Render(label))
}

func countLines(count int) string {
	if count == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", count)
}

func (m dashboardModel) renderFooter() string {
	notice := ""
	if m.notice != "" {
		notice = m.theme.accent.Render(m.notice)
	}
	available := m.width - lipgloss.Width(notice) - 4
	if m.filtering {
		prompt := m.theme.accent.Render("/") + m.theme.strong.Render(m.filter) + m.theme.accent.Render("▏")
		hints := m.theme.renderHint(keyHint{"enter", "apply"}, false) + "  " + m.theme.renderHint(keyHint{"esc", "clear"}, false)
		return m.theme.renderBar(m.width, joinFitting([]string{prompt, hints}, "  ", available), []string{notice})
	}
	active := map[string]bool{
		"s": !m.logs.paused,
		"d": m.state.showDependencies,
		"w": m.logs.wrap,
		"f": m.focusMode,
		"/": m.filter != "",
	}
	chips := make([]string, 0, len(dashboardHints))
	for _, hint := range dashboardHints {
		chip := m.theme.renderHint(hint, active[hint.keys])
		chips = append(chips, m.zones.Mark(zoneKey(m.zonePrefix, hint.keys), chip))
	}
	return m.theme.renderBar(m.width, joinFitting(chips, "  ", available), []string{notice})
}

func (m dashboardModel) renderHelp() string {
	var lines []string
	for i, section := range dashboardHelp {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, m.theme.accent.Render(section.title))
		for _, hint := range section.hints {
			lines = append(lines, m.theme.strong.Render(fit(hint.keys, helpKeysWidth))+m.theme.muted.Render(hint.label))
		}
	}
	if len(lines)+2 > m.height {
		lines = slices.DeleteFunc(lines, func(line string) bool { return line == "" })
	}
	lines = lines[:min(len(lines), m.height-2)]
	box := m.theme.overlay.MaxWidth(m.width).Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

func formatCPU(percent float64) string {
	return fmt.Sprintf("%.1f%%", percent)
}

func formatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	value := float64(b) / float64(div)
	suffix := []string{"KB", "MB", "GB", "TB", "PB"}[exp]
	if value >= 100 {
		return fmt.Sprintf("%.0f%s", value, suffix)
	}
	return fmt.Sprintf("%.1f%s", value, suffix)
}
