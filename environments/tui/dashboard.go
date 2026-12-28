package envtui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/vcwx/rpm/environments/metrics"
)

const (
	copyLineCount = 50
	wheelRows     = 3
)

type dashboardModel struct {
	theme      *theme
	zones      *zone.Manager
	zonePrefix string
	controller Controller
	ctx        context.Context
	copyText   func(string) error

	state envState

	width  int
	height int

	focusMode bool
	filtering bool
	filter    string
	showHelp  bool

	selected string
	logs     logPane

	pointerX     int
	pointerY     int
	edgeTicking  bool
	notice       string
	noticeSerial int

	stopping bool
	finished bool
	runErr   error

	animate      bool
	ticking      bool
	spinnerTicks int

	targetMetrics map[string]metrics.Sample
	metricsTotal  metrics.Sample

	startedAt time.Time
}

func newDashboardModel(t *theme, mgr *zone.Manager, controller Controller, blueprint string, animate bool) dashboardModel {
	return dashboardModel{
		theme:         t,
		zones:         mgr,
		zonePrefix:    mgr.NewPrefix(),
		controller:    controller,
		state:         newEnvState(blueprint),
		width:         100,
		height:        30,
		animate:       animate,
		targetMetrics: make(map[string]metrics.Sample),
		startedAt:     time.Now(),
	}
}

func (m dashboardModel) Init() tea.Cmd {
	return nil
}

func (m dashboardModel) Update(in tea.Msg) (tea.Model, tea.Cmd) {
	m.resizeLogs()
	switch msg := in.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case eventsMsg:
		for _, event := range msg {
			m.state = applyEvent(m.state, event)
		}
		return m.scheduleTick()
	case metricsMsg:
		m.targetMetrics = msg.snapshot.Targets
		m.metricsTotal = msg.snapshot.Total
	case runnerDoneMsg:
		m.finished = true
		m.runErr = msg.err
		return m, tea.Quit
	case tickMsg:
		m.ticking = false
		m.spinnerTicks++
		return m.scheduleTick()
	case edgeTickMsg:
		m.edgeTicking = false
		return m.scrollPastEdge()
	case noticeMsg:
		return m.notify(string(msg))
	case noticeExpiredMsg:
		if msg.serial == m.noticeSerial {
			m.notice = ""
		}
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m dashboardModel) scheduleTick() (dashboardModel, tea.Cmd) {
	if m.animate && !m.ticking && m.needsAnimation() {
		m.ticking = true
		return m, tick()
	}
	return m, nil
}

func (m dashboardModel) needsAnimation() bool {
	for _, unit := range m.state.units {
		if unit.Status == statusReloading || unit.Status == statusStarting {
			return true
		}
	}
	return false
}

func (m dashboardModel) notify(text string) (dashboardModel, tea.Cmd) {
	m.notice = text
	m.noticeSerial++
	return m, expireNotice(m.noticeSerial)
}

func (m dashboardModel) handleKey(msg tea.KeyMsg) (dashboardModel, tea.Cmd) {
	key := msg.String()
	switch {
	case key == "ctrl+c":
		return m.requestStop()
	case m.showHelp:
		if matchKey(key, "?", "esc", "enter", "q") {
			m.showHelp = false
		}
		return m, nil
	case m.filtering:
		return m.handleFilterKey(msg), nil
	}
	return m.handleShortcut(key)
}

func (m dashboardModel) handleShortcut(key string) (dashboardModel, tea.Cmd) {
	switch key {
	case "q":
		return m.requestStop()
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(1)
	case "pgup":
		m.logs.scroll(m.logSource(), -m.logs.height)
	case "pgdown":
		m.logs.scroll(m.logSource(), m.logs.height)
	case "g", "home":
		m.logs.scrollToTop(m.logSource())
	case "G", "end":
		m.logs.follow()
	case "w":
		m.logs.wrap = !m.logs.wrap
	case "s":
		if m.logs.paused {
			m.logs.follow()
		} else {
			m.logs.pause(m.logSource())
		}
	case "c":
		text, lines := m.logSource().tail(copyLineCount)
		if lines == 0 {
			return m.notify("Nothing to copy yet")
		}
		return m, m.copyLogs(text)
	case "r":
		if cmd := m.restartSelected(); cmd != nil {
			return m, cmd
		}
		return m.notify("Select a target to restart")
	case "R":
		return m, m.restartAll()
	case "d":
		m.toggleDependencies()
	case "f":
		m.focusMode = !m.focusMode
	case "/":
		m.filtering = true
	case "?":
		m.showHelp = true
	case "esc":
		m.dismiss()
	}
	return m, nil
}

func (m dashboardModel) handleFilterKey(msg tea.KeyMsg) dashboardModel {
	switch msg.String() {
	case "esc":
		m.filtering = false
		m.filter = ""
	case "enter":
		m.filtering = false
	case "backspace":
		_, size := utf8.DecodeLastRuneInString(m.filter)
		m.filter = m.filter[:len(m.filter)-size]
		m.selectMatch()
	case "up":
		m.moveSelection(-1)
	case "down":
		m.moveSelection(1)
	default:
		if msg.Type == tea.KeyRunes {
			m.filter += string(msg.Runes)
			m.selectMatch()
		}
	}
	return m
}

func (m *dashboardModel) dismiss() {
	switch {
	case m.logs.selection.active:
		m.logs.selection = logSelection{}
	case m.filter != "":
		m.filter = ""
	default:
		m.focusMode = false
	}
}

func (m *dashboardModel) toggleDependencies() {
	m.state.showDependencies = !m.state.showDependencies
	if unit, ok := m.selectedUnit(); ok && unit.Kind == kindDependency && !m.state.showDependencies {
		m.selectRef("")
	}
}

func (m dashboardModel) requestStop() (dashboardModel, tea.Cmd) {
	if m.stopping {
		return m, tea.Quit
	}
	m.stopping = true
	controller := m.controller
	return m, func() tea.Msg {
		if controller != nil {
			controller.Stop()
		}
		return nil
	}
}

func (m dashboardModel) restartSelected() tea.Cmd {
	unit, ok := m.selectedUnit()
	if !ok || unit.Kind != kindTarget {
		return nil
	}
	return m.restart(unit.Ref)
}

func (m dashboardModel) restart(ref string) tea.Cmd {
	return m.dispatch(func(ctx context.Context, controller Controller) error {
		return controller.Restart(ctx, ref)
	})
}

func (m dashboardModel) restartAll() tea.Cmd {
	return m.dispatch(func(ctx context.Context, controller Controller) error {
		return controller.RestartAll(ctx)
	})
}

func (m dashboardModel) dispatch(action func(context.Context, Controller) error) tea.Cmd {
	if m.controller == nil {
		return nil
	}
	controller := m.controller
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		if err := action(ctx, controller); err != nil {
			return noticeMsg("Restart failed: " + err.Error())
		}
		return nil
	}
}

func (m dashboardModel) copyLogs(text string) tea.Cmd {
	copyText := m.copyText
	return func() tea.Msg {
		if err := copyText(text); err != nil {
			return noticeMsg("Copy failed: " + err.Error())
		}
		lines := strings.Count(text, "\n") + 1
		if lines == 1 {
			return noticeMsg("Copied 1 line")
		}
		return noticeMsg(fmt.Sprintf("Copied %d lines", lines))
	}
}

func (m dashboardModel) handleMouse(msg tea.MouseMsg) (dashboardModel, tea.Cmd) {
	switch {
	case msg.Action == tea.MouseActionRelease:
		return m.releaseLogs()
	case msg.Action == tea.MouseActionMotion:
		return m.dragLogs(msg)
	case msg.Button == tea.MouseButtonWheelUp:
		return m.wheel(msg, -1), nil
	case msg.Button == tea.MouseButtonWheelDown:
		return m.wheel(msg, 1), nil
	case msg.Button == tea.MouseButtonLeft:
		return m.click(msg)
	}
	return m, nil
}

func (m dashboardModel) wheel(msg tea.MouseMsg, direction int) dashboardModel {
	layout := m.layout()
	switch {
	case m.showHelp:
	case layout.logs.contains(msg.X, msg.Y):
		m.logs.scroll(m.logSource(), direction*wheelRows)
	case layout.roster.contains(msg.X, msg.Y):
		m.moveSelection(direction)
	}
	return m
}

func (m dashboardModel) click(msg tea.MouseMsg) (dashboardModel, tea.Cmd) {
	if m.showHelp {
		m.showHelp = false
		return m, nil
	}
	if m.logs.paused && m.clicked(m.zonePrefix+zoneLatest, msg) {
		m.logs.follow()
		return m, nil
	}
	if area := m.layout().logs.interior(); area.contains(msg.X, msg.Y) {
		m.logs.press(m.logSource(), msg.X-area.x, msg.Y-area.y)
		return m, nil
	}
	for _, hint := range dashboardHints {
		if m.clicked(zoneKey(m.zonePrefix, hint.keys), msg) {
			m.filtering = false
			return m.handleShortcut(hint.keys)
		}
	}
	if m.focusMode {
		return m, nil
	}
	if m.clicked(zoneRow(m.zonePrefix, 0), msg) {
		m.selectRef("")
		return m, nil
	}
	for i, unit := range m.visibleUnits() {
		if !m.clicked(zoneRow(m.zonePrefix, i+1), msg) {
			continue
		}
		m.selectRef(unit.Ref)
		if unit.Kind == kindTarget && m.clicked(zoneRestart(m.zonePrefix, i+1), msg) {
			return m, m.restart(unit.Ref)
		}
		return m, nil
	}
	return m, nil
}

func (m dashboardModel) clicked(id string, msg tea.MouseMsg) bool {
	return m.zones.Get(id).InBounds(msg)
}

func (m dashboardModel) dragLogs(msg tea.MouseMsg) (dashboardModel, tea.Cmd) {
	if !m.logs.selection.dragging {
		return m, nil
	}
	area := m.layout().logs.interior()
	m.pointerX, m.pointerY = msg.X-area.x, msg.Y-area.y
	m.logs.drag(m.logSource(), m.pointerX, m.pointerY)
	return m.scheduleEdgeTick()
}

func (m dashboardModel) releaseLogs() (dashboardModel, tea.Cmd) {
	if !m.logs.selection.dragging {
		return m, nil
	}
	m.logs.release()
	text := m.logs.selectedText(m.logSource())
	if text == "" {
		return m, nil
	}
	return m, m.copyLogs(text)
}

func (m dashboardModel) scrollPastEdge() (dashboardModel, tea.Cmd) {
	rows := m.rowsPastEdge()
	if rows == 0 {
		return m, nil
	}
	source := m.logSource()
	m.logs.scroll(source, rows)
	m.logs.drag(source, m.pointerX, m.pointerY)
	return m.scheduleEdgeTick()
}

func (m dashboardModel) scheduleEdgeTick() (dashboardModel, tea.Cmd) {
	if m.edgeTicking || m.rowsPastEdge() == 0 {
		return m, nil
	}
	m.edgeTicking = true
	return m, edgeTick()
}

func (m dashboardModel) rowsPastEdge() int {
	switch {
	case !m.logs.selection.dragging:
		return 0
	case m.pointerY < 0:
		return m.pointerY
	default:
		return max(0, m.pointerY-m.logs.height+1)
	}
}

func (m *dashboardModel) move(delta int) {
	if m.focusMode {
		m.logs.scroll(m.logSource(), delta)
		return
	}
	m.moveSelection(delta)
}

func (m *dashboardModel) moveSelection(delta int) {
	visible := m.visibleUnits()
	index := min(max(m.selectedIndex(visible)+delta, 0), len(visible))
	if index == 0 {
		m.selectRef("")
		return
	}
	m.selectRef(visible[index-1].Ref)
}

func (m *dashboardModel) selectMatch() {
	visible := m.visibleUnits()
	if m.filter == "" || len(visible) == 0 || m.selectedIndex(visible) > 0 {
		return
	}
	m.selectRef(visible[0].Ref)
}

func (m *dashboardModel) selectRef(ref string) {
	if m.selected == ref {
		return
	}
	m.selected = ref
	m.logs.reset()
}

func (m dashboardModel) visibleUnits() []unitState {
	ordered := orderUnits(m.state.units, m.state.showDependencies)
	if m.filter == "" {
		return ordered
	}
	filtered := make([]unitState, 0, len(ordered))
	for _, unit := range ordered {
		if subsequenceMatch(m.filter, unit.Ref) {
			filtered = append(filtered, unit)
		}
	}
	return filtered
}

func (m dashboardModel) selectedIndex(visible []unitState) int {
	for i, unit := range visible {
		if unit.Ref == m.selected {
			return i + 1
		}
	}
	return 0
}

func (m dashboardModel) selectedUnit() (unitState, bool) {
	for _, unit := range m.state.units {
		if unit.Ref == m.selected {
			return unit, true
		}
	}
	return unitState{}, false
}

func (m dashboardModel) logSource() logSource {
	if unit, ok := m.selectedUnit(); ok {
		return logSource{
			count: len(unit.Output),
			line:  func(index int) string { return unit.Output[index] },
		}
	}
	lines := m.state.bundleOutput
	prefixes, width := m.bundlePrefixes()
	return logSource{
		count:  len(lines),
		indent: width,
		line: func(index int) string {
			return prefixes[lines[index].ref] + lines[index].text
		},
	}
}

func (m dashboardModel) bundlePrefixes() (map[string]string, int) {
	tags := bundleTags(m.state.units)
	width := 0
	for _, tag := range tags {
		width = max(width, lipgloss.Width(tag.name))
	}
	prefixes := make(map[string]string, len(tags))
	for ref, tag := range tags {
		padding := strings.Repeat(" ", width-lipgloss.Width(tag.name)+1)
		prefixes[ref] = m.theme.bundle(tag.color).Render("["+tag.name+"]") + padding
	}
	return prefixes, width + len("[] ")
}

func subsequenceMatch(pattern, target string) bool {
	remaining := []rune(strings.ToLower(pattern))
	for _, r := range strings.ToLower(target) {
		if len(remaining) > 0 && remaining[0] == r {
			remaining = remaining[1:]
		}
	}
	return len(remaining) == 0
}

func formatDuration(d time.Duration) string {
	total := int(max(d, 0).Seconds())
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, total/60%60, total%60)
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}
