package envtui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

func newLogDashboard(t *testing.T, width, rows int, refs ...string) dashboardModel {
	t.Helper()
	model, _ := newTestDashboard(t, nil)
	model.width = width
	model.height = rows + 4
	model.focusMode = true
	for _, ref := range refs {
		bundle, name, _ := strings.Cut(ref, ":")
		model = feed(model, envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: ref, Bundle: bundle, Name: name, Kind: "target", Status: "running"})
	}
	return model
}

func output(model dashboardModel, ref string, lines ...string) dashboardModel {
	for _, line := range lines {
		model = feed(model, envruntime.Event{Type: envruntime.EventProcessOutput, Ref: ref, Line: line})
	}
	return model
}

func numbered(count int) []string {
	lines := make([]string, count)
	for i := range lines {
		lines[i] = fmt.Sprintf("line-%04d", i)
	}
	return lines
}

func logLines(model dashboardModel) []string {
	rows := strings.Split(ansi.Strip(model.View()), "\n")
	area := model.layout().logs.interior()
	lines := make([]string, 0, area.height)
	for _, row := range rows[area.y : area.y+area.height] {
		cells := ansi.Cut(row, area.x, area.x+area.width)
		lines = append(lines, strings.TrimRight(cells, " "))
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func selectRow(model dashboardModel, ref string) dashboardModel {
	model.selectRef(ref)
	return model
}

func recordCopies(model dashboardModel) (dashboardModel, *[]string) {
	copies := &[]string{}
	model.copyText = func(text string) error {
		*copies = append(*copies, text)
		return nil
	}
	return model, copies
}

func mouse(model dashboardModel, action tea.MouseAction, button tea.MouseButton, column, row int) (dashboardModel, tea.Cmd) {
	area := model.layout().logs.interior()
	next, cmd := model.Update(tea.MouseMsg{X: area.x + column, Y: area.y + row, Action: action, Button: button})
	return next.(dashboardModel), cmd
}

func dragSelect(model dashboardModel, fromColumn, fromRow, toColumn, toRow int) (dashboardModel, tea.Cmd) {
	model, _ = mouse(model, tea.MouseActionPress, tea.MouseButtonLeft, fromColumn, fromRow)
	model, _ = mouse(model, tea.MouseActionMotion, tea.MouseButtonLeft, toColumn, toRow)
	return mouse(model, tea.MouseActionRelease, tea.MouseButtonLeft, toColumn, toRow)
}

func TestDashboardShowsAllBundlesByDefault(t *testing.T) {
	model := newLogDashboard(t, 60, 6, "api:serve", "billing:serve")
	model = output(model, "api:serve", "listening")
	model = output(model, "billing:serve", "ready")
	model = output(model, "api:serve", "request")

	assert.Equal(t, []string{
		"[api]     listening",
		"[billing] ready",
		"[api]     request",
	}, logLines(model))
	assert.Contains(t, model.View(), "All bundles")
}

func TestDashboardNamesTheTargetWhenABundleRunsSeveral(t *testing.T) {
	model := newLogDashboard(t, 60, 6, "api:serve", "api:worker", "web:dev")
	model = output(model, "api:serve", "one")
	model = output(model, "api:worker", "two")
	model = output(model, "web:dev", "three")

	assert.Equal(t, []string{
		"[api:serve]  one",
		"[api:worker] two",
		"[web]        three",
	}, logLines(model))
}

func TestDashboardAllBundlesShowsDependencyFailuresButNotTheirOutput(t *testing.T) {
	model := newLogDashboard(t, 60, 6, "api:serve")
	model = feed(model, envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "postgres", Kind: "dependency", Status: "running"})
	model = output(model, "postgres", "checkpoint complete")
	model = feed(model, envruntime.Event{Type: envruntime.EventDependencyFailed, Ref: "postgres", Error: "image not found"})

	assert.Equal(t, []string{"[postgres] image not found"}, logLines(model))
}

func TestDashboardSelectingATargetShowsOnlyItsLogs(t *testing.T) {
	model := newLogDashboard(t, 60, 6, "api:serve", "web:dev")
	model = output(model, "api:serve", "from api")
	model = output(model, "web:dev", "from web")

	model = press(press(press(model, "f"), "down"), "f")
	assert.Equal(t, []string{"from api"}, logLines(model))

	model = press(press(press(model, "f"), "up"), "f")
	assert.Equal(t, []string{"[api] from api", "[web] from web"}, logLines(model))
}

func TestDashboardScrollsBackThroughTheWholeHistory(t *testing.T) {
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrap=%t", wrap), func(t *testing.T) {
			model := selectRow(newLogDashboard(t, 60, 4, "api:serve"), "api:serve")
			model = output(model, "api:serve", numbered(3000)...)
			if wrap {
				model = press(model, "w")
			}

			for range 749 {
				model = press(model, "pgup")
			}
			assert.Equal(t, []string{"line-0000", "line-0001", "line-0002", "line-0003"}, logLines(model))

			model = press(model, "pgup")
			model = press(model, "pgdown")
			assert.Equal(t, []string{"line-0004", "line-0005", "line-0006", "line-0007"}, logLines(model))

			model = press(model, "G")
			assert.Equal(t, []string{"line-2996", "line-2997", "line-2998", "line-2999"}, logLines(model))

			model = press(model, "g")
			assert.Equal(t, []string{"line-0000", "line-0001", "line-0002", "line-0003"}, logLines(model))
		})
	}
}

func TestDashboardScrollingUpPausesAndTheArrowResumes(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 4, "api:serve"), "api:serve")
	model = output(model, "api:serve", numbered(20)...)
	assert.NotContains(t, model.View(), pauseIcon)
	assert.NotContains(t, model.View(), "↓")

	model, _ = mouse(model, tea.MouseActionPress, tea.MouseButtonWheelUp, 3, 1)
	before := logLines(model)
	assert.Equal(t, []string{"line-0013", "line-0014", "line-0015", "line-0016"}, before)

	model = output(model, "api:serve", "newest")
	assert.Equal(t, before, logLines(model))
	assert.Contains(t, model.View(), pauseIcon)
	assert.Contains(t, model.View(), "↓ Jump to latest · 4 lines below")

	latest := model.zonePrefix + zoneLatest
	require.Eventually(t, func() bool { return !model.zones.Get(latest).IsZero() }, time.Second, time.Millisecond)
	info := model.zones.Get(latest)
	next, _ := model.Update(tea.MouseMsg{X: info.StartX, Y: info.StartY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	model = next.(dashboardModel)

	assert.Equal(t, []string{"line-0017", "line-0018", "line-0019", "newest"}, logLines(model))
	assert.NotContains(t, model.View(), "↓")
}

func TestDashboardScrollingBackDownResumes(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 4, "api:serve"), "api:serve")
	model = output(model, "api:serve", numbered(20)...)
	model, _ = mouse(model, tea.MouseActionPress, tea.MouseButtonWheelUp, 3, 1)
	model, _ = mouse(model, tea.MouseActionPress, tea.MouseButtonWheelDown, 3, 1)

	model = output(model, "api:serve", "newest")

	assert.Contains(t, logLines(model), "newest")
	assert.NotContains(t, model.View(), pauseIcon)
}

func TestDashboardAutoScrollPausePreservesLogWindow(t *testing.T) {
	model := selectRow(newLogDashboard(t, 32, 4, "api:serve"), "api:serve")
	model = output(model, "api:serve", numbered(12)...)

	model = press(press(press(model, "w"), "s"), "pgup")
	before := logLines(model)
	model = output(model, "api:serve", "newest-"+strings.Repeat("x", 52))

	assert.Equal(t, before, logLines(model))
	assert.Contains(t, model.View(), pauseIcon)

	model = press(model, "s")
	assert.Contains(t, strings.Join(logLines(model), "\n"), "newest")
	assert.NotContains(t, model.View(), pauseIcon)
}

func TestDashboardAutoScrollCanBePausedAtTheLatestLine(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 4, "api:serve"), "api:serve")
	model = output(model, "api:serve", numbered(12)...)
	before := logLines(model)

	model = output(press(model, "s"), "api:serve", "newest")

	assert.Equal(t, before, logLines(model))
}

func TestDashboardPausedLogIgnoresStatusAndOtherUnitOutput(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 4, "api:serve", "web:serve"), "api:serve")
	model = output(model, "api:serve", numbered(10)...)
	model = press(press(model, "s"), "pgup")
	before := logLines(model)

	model = feed(model, envruntime.Event{Type: envruntime.EventReloadStarted, Ref: "api:serve"})
	model = output(model, "web:serve", "web-newest")

	assert.Equal(t, before, logLines(model))
}

func TestDashboardWrapShowsAndScrollsLongLines(t *testing.T) {
	model := selectRow(newLogDashboard(t, 32, 8, "api:serve"), "api:serve")
	model = output(model, "api:serve", "HEAD"+strings.Repeat("x", 230)+"TAIL", "LATEST")

	assert.NotContains(t, strings.Join(logLines(model), "\n"), "TAIL")

	model = press(model, "w")
	assert.Contains(t, strings.Join(logLines(model), "\n"), "TAIL")
	assert.NotContains(t, strings.Join(logLines(model), "\n"), "HEAD")

	model = press(model, "pgup")
	assert.Contains(t, strings.Join(logLines(model), "\n"), "HEAD")
	assert.NotContains(t, strings.Join(logLines(model), "\n"), "LATEST")

	model = press(model, "w")
	assert.NotContains(t, strings.Join(logLines(model), "\n"), "TAIL")
	assert.Contains(t, strings.Join(logLines(model), "\n"), "LATEST")
}

func TestDashboardWrappedLinesStayAlignedWithTheirBundle(t *testing.T) {
	model := newLogDashboard(t, 26, 4, "api:serve")
	model = press(output(model, "api:serve", "abcdefghijklmnopqrstuvwxyz"), "w")

	assert.Equal(t, []string{
		"[api] abcdefghijklmn",
		"      opqrstuvwxyz",
	}, logLines(model))
}

func TestDashboardLayoutChangesKeepThePausedPosition(t *testing.T) {
	resize := func(width, height int) func(dashboardModel) dashboardModel {
		return func(model dashboardModel) dashboardModel {
			next, _ := model.Update(tea.WindowSizeMsg{Width: width, Height: height})
			return next.(dashboardModel)
		}
	}
	tests := []struct {
		name   string
		update func(dashboardModel) dashboardModel
	}{
		{name: "focus", update: func(model dashboardModel) dashboardModel { return press(model, "f") }},
		{name: "wrap", update: func(model dashboardModel) dashboardModel { return press(model, "w") }},
		{name: "width", update: resize(80, 30)},
		{name: "height", update: resize(100, 20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := selectRow(newLogDashboard(t, 100, 26, "api:serve"), "api:serve")
			model = output(model, "api:serve", numbered(200)...)
			model = press(press(model, "pgup"), "pgup")
			first := logLines(model)[0]

			model = tt.update(model)

			assert.Equal(t, first, logLines(model)[0])
			assert.Contains(t, model.View(), pauseIcon)
		})
	}
}

func TestDashboardCopiesTheLastFiftyLines(t *testing.T) {
	model := newLogDashboard(t, 60, 4, "api:serve", "web:dev")
	model, copies := recordCopies(model)
	model = output(model, "web:dev", "\x1b[32mready\x1b[0m\tnow")
	model = output(model, "api:serve", numbered(80)...)
	model = output(model, "web:dev", "\x1b[32mdone\x1b[0m")

	next, cmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	require.NotNil(t, cmd)
	next, _ = next.Update(cmd())
	all := strings.Split((*copies)[0], "\n")
	assert.Len(t, all, 50)
	assert.Equal(t, "[api] line-0031", all[0])
	assert.Equal(t, "[web] done", all[49])
	assert.Contains(t, next.View(), "Copied 50 lines")

	_, cmd = selectRow(model, "web:dev").Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, "ready\tnow\ndone", (*copies)[1])
}

func TestDashboardCopiesTheMouseSelection(t *testing.T) {
	tests := []struct {
		name  string
		width int
		wrap  bool
		from  [2]int
		to    [2]int
		want  string
	}{
		{name: "part of a line", width: 60, from: [2]int{6, 0}, to: [2]int{10, 0}, want: "world"},
		{name: "right to left", width: 60, from: [2]int{10, 0}, to: [2]int{6, 0}, want: "world"},
		{name: "several lines", width: 60, from: [2]int{6, 0}, to: [2]int{5, 1}, want: "world and more text\nsecond"},
		{name: "bottom to top", width: 60, from: [2]int{5, 1}, to: [2]int{6, 0}, want: "world and more text\nsecond"},
		{name: "past the end", width: 60, from: [2]int{0, 1}, to: [2]int{50, 3}, want: "second line"},
		{name: "a wrapped line", width: 26, wrap: true, from: [2]int{0, 0}, to: [2]int{19, 2}, want: "hello world and more text\nsecond line"},
		{name: "across a wrap", width: 26, wrap: true, from: [2]int{6, 0}, to: [2]int{3, 1}, want: "world and more tex"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := selectRow(newLogDashboard(t, tt.width, 4, "api:serve"), "api:serve")
			model, copies := recordCopies(model)
			model = output(model, "api:serve", "\x1b[33mhello\x1b[0m world and more text", "second line")
			if tt.wrap {
				model = press(model, "w")
			}

			model, cmd := dragSelect(model, tt.from[0], tt.from[1], tt.to[0], tt.to[1])

			require.NotNil(t, cmd)
			next, _ := model.Update(cmd())
			assert.Equal(t, []string{tt.want}, *copies)
			assert.Contains(t, next.View(), "Copied")
		})
	}
}

func TestDashboardSelectionStaysOnItsTextWhileLogsArrive(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 4, "api:serve"), "api:serve")
	model, copies := recordCopies(model)
	model = output(model, "api:serve", numbered(10)...)

	model, _ = mouse(model, tea.MouseActionPress, tea.MouseButtonLeft, 0, 1)
	model = output(model, "api:serve", "newest")
	model, _ = mouse(model, tea.MouseActionMotion, tea.MouseButtonLeft, 8, 0)
	model = output(model, "api:serve", "newer still")
	model, cmd := mouse(model, tea.MouseActionRelease, tea.MouseButtonLeft, 8, 0)

	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, []string{"line-0007"}, *copies)
	assert.Contains(t, logLines(model), "newer still")
}

func TestDashboardDraggingPastTheTopKeepsSelecting(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 4, "api:serve"), "api:serve")
	model, copies := recordCopies(model)
	model = output(model, "api:serve", numbered(10)...)

	model, _ = mouse(model, tea.MouseActionPress, tea.MouseButtonLeft, 8, 0)
	model, cmd := mouse(model, tea.MouseActionMotion, tea.MouseButtonLeft, 0, -1)
	require.NotNil(t, cmd)
	next, cmd := model.Update(edgeTickMsg{})
	require.NotNil(t, cmd)
	next, _ = next.Update(edgeTickMsg{})
	_, cmd = mouse(next.(dashboardModel), tea.MouseActionRelease, tea.MouseButtonLeft, 0, -1)

	require.NotNil(t, cmd)
	cmd()
	assert.Equal(t, []string{"line-0004\nline-0005\nline-0006"}, *copies)
}

func TestDashboardClickWithoutDraggingCopiesNothing(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 4, "api:serve"), "api:serve")
	model = output(model, "api:serve", "hello")

	model, _ = mouse(model, tea.MouseActionPress, tea.MouseButtonLeft, 2, 0)
	_, cmd := mouse(model, tea.MouseActionRelease, tea.MouseButtonLeft, 2, 0)

	assert.Nil(t, cmd)
}

func TestDashboardRendersControlSequencesSafely(t *testing.T) {
	model := selectRow(newLogDashboard(t, 60, 6, "api:serve"), "api:serve")
	model = output(model, "api:serve",
		"a\tb",
		"progress 10%\rprogress 100%",
		"\x1b[2J\x1b[Hcleared",
		"\x1b]0;title\x07titled",
		"windows\r",
	)

	assert.Equal(t, []string{"a       b", "progress 100%", "cleared", "titled", "windows"}, logLines(model))
}

func TestDashboardHelpShowsLogControls(t *testing.T) {
	model, _ := newTestDashboard(t, nil)
	model.width = 140
	model.height = 40
	model = press(model, "?")

	view := model.View()
	require.Regexp(t, `\bw\s+toggle wrap`, view)
	require.Regexp(t, `\bs\s+toggle auto-scroll`, view)
	require.Regexp(t, `\bc\s+copy the last 50 lines`, view)
}
