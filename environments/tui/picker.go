package envtui

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone"
)

var ErrSelectionCanceled = errors.New("env TUI selection canceled")

func Select(ctx context.Context, in io.Reader, out io.Writer, request SelectionRequest) ([]string, error) {
	if !CanSelect(in, out) {
		return nil, errors.New("env TUI selection requires a terminal")
	}
	manager := zone.New()
	defer manager.Close()

	model := newPickerModel(newTheme(out), manager, request)
	program := tea.NewProgram(model,
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
		tea.WithContext(ctx),
		tea.WithInput(in),
		tea.WithOutput(out),
	)
	final, err := program.Run()
	if err != nil {
		return nil, err
	}
	result, ok := final.(pickerModel)
	if !ok || result.canceled {
		return nil, ErrSelectionCanceled
	}
	return selectedRefs(result.state), nil
}

type pickerModel struct {
	theme      *theme
	zones      *zone.Manager
	zonePrefix string
	state      selectionState
	requireOne bool
	width      int
	height     int
	canceled   bool
}

func newPickerModel(t *theme, manager *zone.Manager, request SelectionRequest) pickerModel {
	return pickerModel{
		theme:      t,
		zones:      manager,
		zonePrefix: manager.NewPrefix(),
		state:      initialSelectionState(request),
		requireOne: request.RequireOne,
		width:      100,
		height:     30,
	}
}

func (m pickerModel) Init() tea.Cmd {
	return nil
}

func (m pickerModel) Update(in tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := in.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

func (m pickerModel) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.canceled = true
		return m, tea.Quit
	case "enter":
		if m.requireOne && selectedCount(m.state) == 0 {
			return m, nil
		}
		return m, tea.Quit
	case "up", "k":
		m.state = moveSelectionCursor(m.state, -1)
		return m, nil
	case "down", "j":
		m.state = moveSelectionCursor(m.state, 1)
		return m, nil
	case " ":
		m.state = toggleSelectionItem(m.state)
		return m, nil
	case "right", "l":
		m.state = expandCursor(m.state, true)
		return m, nil
	case "left", "h":
		m.state = expandCursor(m.state, false)
		return m, nil
	}
	return m, nil
}

func (m pickerModel) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if msg.Action != tea.MouseActionPress {
		return m, nil
	}
	if msg.Button == tea.MouseButtonWheelUp {
		m.state = moveSelectionCursor(m.state, -1)
		return m, nil
	}
	if msg.Button == tea.MouseButtonWheelDown {
		m.state = moveSelectionCursor(m.state, 1)
		return m, nil
	}
	if msg.Button != tea.MouseButtonLeft {
		return m, nil
	}
	if m.zones.Get(m.zonePrefix + zoneConfirm).InBounds(msg) {
		if m.requireOne && selectedCount(m.state) == 0 {
			return m, nil
		}
		return m, tea.Quit
	}
	if m.zones.Get(m.zonePrefix + zoneCancel).InBounds(msg) {
		m.canceled = true
		return m, tea.Quit
	}
	for index := range m.state.items {
		if m.state.items[index].Hidden {
			continue
		}
		if m.zones.Get(zoneRow(m.zonePrefix, index)).InBounds(msg) {
			m.state.cursor = index
			m.state = toggleSelectionItem(m.state)
			return m, nil
		}
	}
	return m, nil
}

func expandCursor(state selectionState, expand bool) selectionState {
	if state.cursor < 0 || state.cursor >= len(state.items) {
		return state
	}
	item := state.items[state.cursor]
	if !item.Expandable || item.Expanded == expand {
		return state
	}
	return toggleGroupExpansion(state)
}

func (m pickerModel) View() string {
	if m.width < minWidth || m.height < minHeight {
		return m.theme.muted.Render("rpm env · enlarge the terminal")
	}
	return m.zones.Scan(m.renderHeader() + "\n" + m.renderList() + "\n" + m.renderFooter())
}

func (m pickerModel) renderHeader() string {
	title := m.theme.badge.Render("RPM") + " " + m.theme.muted.Render("env") + " " + m.theme.strong.Render(m.state.title)
	count := m.theme.accent.Render(strconv.Itoa(selectedCount(m.state)) + " selected")
	return m.theme.renderHeader(m.width, m.height, title, []string{count})
}

func (m pickerModel) renderList() string {
	bounds := bodyBounds(m.width, m.height)
	interior := bounds.interior()
	rows := m.buildRows(interior.width)
	if len(rows) == 0 {
		rows = []string{m.theme.muted.Render("No targets found")}
	}
	start, count := visibleWindow(len(rows), m.cursorRow(), interior.height)
	return m.theme.renderPanel(bounds, panel{
		title: m.theme.accent.Render("TARGETS"),
		lines: rows[start : start+count],
	})
}

func (m pickerModel) cursorRow() int {
	row := 0
	for index := range m.state.items {
		if m.state.items[index].Hidden {
			continue
		}
		if index == m.state.cursor {
			return row
		}
		row++
	}
	return 0
}

func (m pickerModel) buildRows(interior int) []string {
	rows := make([]string, 0, len(m.state.items))
	for index := range m.state.items {
		item := m.state.items[index]
		if item.Hidden {
			continue
		}
		rows = append(rows, m.renderRow(index, item, interior))
	}
	return rows
}

func (m pickerModel) renderRow(index int, item SelectionItem, width int) string {
	row := m.theme.r.NewStyle()
	if index == m.state.cursor {
		row = m.theme.cursor
	}
	mark, markStyle := "    ", m.theme.muted
	label := m.theme.text
	switch {
	case item.Expandable:
		chevron := "▸ "
		if item.Expanded {
			chevron = "▾ "
		}
		mark, markStyle = chevron+groupBox(m.state, item)+" ", m.theme.accent
		label = m.theme.strong
	case item.Header:
		label = m.theme.muted
	case item.Selected:
		mark, markStyle = "  ◉ ", m.theme.status(statusRunning)
	default:
		mark = "  ○ "
	}
	line := markStyle.Inherit(row).Render(mark) + label.Inherit(row).Render(item.Label)
	if item.Detail != "" {
		line += m.theme.muted.Inherit(row).Render(" " + item.Detail)
	}
	line = ansi.Truncate(line, width, "…")
	line += row.Render(strings.Repeat(" ", width-lipgloss.Width(line)))
	return m.zones.Mark(zoneRow(m.zonePrefix, index), line)
}

func groupBox(state selectionState, group SelectionItem) string {
	total, selected := 0, 0
	for _, item := range state.items {
		if item.Group != group.Group || item.Header || item.Expandable {
			continue
		}
		total++
		if item.Selected {
			selected++
		}
	}
	switch {
	case total == 0:
		return "◻"
	case selected == 0:
		return "◻"
	case selected == total:
		return "◼"
	default:
		return "◧"
	}
}

func (m pickerModel) renderFooter() string {
	confirm := m.zones.Mark(m.zonePrefix+zoneConfirm, m.theme.status(statusRunning).Bold(true).Render("[ confirm ]"))
	cancel := m.zones.Mark(m.zonePrefix+zoneCancel, m.theme.failed.Bold(true).Render("[ cancel ]"))
	buttons := confirm + "  " + cancel
	chips := make([]string, 0, len(pickerHints))
	for _, hint := range pickerHints {
		chips = append(chips, m.theme.renderHint(hint, false))
	}
	hints := joinFitting(chips, "  ", m.width-lipgloss.Width(buttons)-4)
	return m.theme.renderBar(m.width, hints, []string{buttons})
}
