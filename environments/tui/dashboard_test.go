package envtui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vcwx/rpm/environments/metrics"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

type fakeController struct {
	restarted  []string
	restialled int
	stopped    int
}

func (c *fakeController) Restart(_ context.Context, ref string) error {
	c.restarted = append(c.restarted, ref)
	return nil
}

func (c *fakeController) RestartAll(context.Context) error {
	c.restialled++
	return nil
}

func (c *fakeController) Stop() {
	c.stopped++
}

func newTestDashboard(t *testing.T, controller Controller) (dashboardModel, *zone.Manager) {
	t.Helper()
	manager := zone.New()
	t.Cleanup(manager.Close)
	model := newDashboardModel(newTheme(io.Discard), manager, controller, "local-stack", false)
	return model, manager
}

func feed(model dashboardModel, events ...envruntime.Event) dashboardModel {
	for _, event := range events {
		next, _ := model.Update(eventsMsg{event})
		model = next.(dashboardModel)
	}
	return model
}

func press(model dashboardModel, key string) dashboardModel {
	next, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return next.(dashboardModel)
}

func isQuitCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestDashboardViewRendersRoster(t *testing.T) {
	model, _ := newTestDashboard(t, &fakeController{})
	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "postgres", Kind: "dependency", Status: "running"},
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "pending"},
		envruntime.Event{Type: envruntime.EventProcessStarted, Ref: "api:serve"},
	)
	view := model.View()
	for _, want := range []string{"RPM", "TARGETS", "api:serve", "LOGS"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q\n%s", want, view)
		}
	}
}

func TestDashboardQuitHandshake(t *testing.T) {
	controller := &fakeController{}
	model, _ := newTestDashboard(t, controller)
	next, cmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
	model = next.(dashboardModel)
	if !model.stopping {
		t.Fatal("expected stopping after q")
	}
	if cmd == nil {
		t.Fatal("first q must dispatch a stop command")
	}
	if _, ok := cmd().(tea.QuitMsg); ok {
		t.Fatal("first q must not quit before runner drains")
	}
	if controller.stopped != 1 {
		t.Fatalf("expected Stop dispatched once, got %d", controller.stopped)
	}
	done, doneCmd := model.Update(runnerDoneMsg{err: nil})
	if !isQuitCmd(doneCmd) {
		t.Fatal("runnerDoneMsg must return tea.Quit")
	}
	if !done.(dashboardModel).finished {
		t.Fatal("expected finished after runnerDoneMsg")
	}
}

func TestDashboardRestartOnlyTargets(t *testing.T) {
	controller := &fakeController{}
	model, _ := newTestDashboard(t, controller)
	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "postgres", Kind: "dependency", Status: "running"},
	)
	model.selected = "postgres"
	if cmd := model.restartSelected(); cmd != nil {
		t.Fatal("dependency restart must be a no-op")
	}

	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"},
	)
	model.selected = "api:serve"
	cmd := model.restartSelected()
	if cmd == nil {
		t.Fatal("target restart must dispatch")
	}
	cmd()
	if len(controller.restarted) != 1 || controller.restarted[0] != "api:serve" {
		t.Fatalf("expected restart of api:serve, got %v", controller.restarted)
	}
}

func TestDashboardDepsToggleHidesDependencies(t *testing.T) {
	model, _ := newTestDashboard(t, &fakeController{})
	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "postgres", Kind: "dependency", Status: "running"},
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"},
	)
	next, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	model = next.(dashboardModel)
	for _, unit := range model.visibleUnits() {
		if unit.Kind == kindDependency {
			t.Fatal("dependencies should be hidden after d")
		}
	}
}

func TestDashboardFilterNarrowsRoster(t *testing.T) {
	model, _ := newTestDashboard(t, &fakeController{})
	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"},
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "web:dev", Kind: "target", Status: "running"},
	)
	next, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	model = next.(dashboardModel)
	for _, r := range "web" {
		next, _ = model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		model = next.(dashboardModel)
	}
	visible := model.visibleUnits()
	if len(visible) != 1 || visible[0].Ref != "web:dev" {
		t.Fatalf("filter should keep only web:dev, got %v", refsOf(visible))
	}
}

func TestDashboardSingleTickChain(t *testing.T) {
	manager := zone.New()
	t.Cleanup(manager.Close)
	model := newDashboardModel(newTheme(io.Discard), manager, &fakeController{}, "x", true)

	next, cmd := model.Update(eventsMsg{envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "reloading"}})
	model = next.(dashboardModel)
	if cmd == nil || !model.ticking {
		t.Fatal("first state change must start the tick chain")
	}

	next, cmd = model.Update(eventsMsg{envruntime.Event{Type: envruntime.EventProcessOutput, Ref: "api:serve", Line: "hello"}})
	model = next.(dashboardModel)
	if cmd != nil {
		t.Fatal("a second event must not start a parallel tick chain")
	}

	next, cmd = model.Update(tickMsg{})
	model = next.(dashboardModel)
	if cmd == nil || !model.ticking {
		t.Fatal("tick should re-arm while a unit is still reloading")
	}
}

func TestDashboardRendersMetrics(t *testing.T) {
	manager := zone.New()
	t.Cleanup(manager.Close)
	model := newDashboardModel(newTheme(io.Discard), manager, &fakeController{}, "local-stack", false)
	model.width = 140
	model.height = 30
	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "postgres", Kind: "dependency", Status: "running"},
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"},
	)

	next, _ := model.Update(metricsMsg{snapshot: metrics.Snapshot{
		Targets: map[string]metrics.Sample{"api:serve": {CPU: 12.3, MemBytes: 256 * 1024 * 1024}},
		Total:   metrics.Sample{CPU: 12.3, MemBytes: 256 * 1024 * 1024},
	}})
	model = next.(dashboardModel)

	view := model.View()
	for _, want := range []string{"CPU", "MEM", "12.3%", "256MB", "—"} {
		if !strings.Contains(view, want) {
			t.Fatalf("metrics view missing %q\n%s", want, view)
		}
	}
}

func TestDashboardFailureShowsFailedPill(t *testing.T) {
	model, _ := newTestDashboard(t, &fakeController{})
	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"},
		envruntime.Event{Type: envruntime.EventProcessExited, Ref: "api:serve", Error: "exit status 1"},
	)
	if !strings.Contains(model.View(), "1 failed") {
		t.Fatalf("failed unit should surface a failed count\n%s", model.View())
	}
}

func TestDashboardCtrlCStopsWhileFilteringOrReadingHelp(t *testing.T) {
	for _, mode := range []string{"/", "?"} {
		t.Run(mode, func(t *testing.T) {
			controller := &fakeController{}
			model, _ := newTestDashboard(t, controller)
			model = press(model, mode)

			next, cmd := model.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			require.NotNil(t, cmd)
			cmd()

			assert.Equal(t, 1, controller.stopped)
			assert.Contains(t, next.(dashboardModel).View()+press(next.(dashboardModel), "esc").View(), "stopping")
		})
	}
}

func TestDashboardRowsKeepTheirPlaceWhenStatusChanges(t *testing.T) {
	model, _ := newTestDashboard(t, nil)
	model = feed(model,
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"},
		envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "web:dev", Kind: "target", Status: "running"},
	)
	before := refsOf(model.visibleUnits())

	model = feed(model, envruntime.Event{Type: envruntime.EventReloadStarted, Ref: "web:dev"})

	assert.Equal(t, before, refsOf(model.visibleUnits()))
}

func TestDashboardReportsFailedRestart(t *testing.T) {
	model, _ := newTestDashboard(t, &failingController{})
	model = feed(model, envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"})
	model = press(model, "down")

	next, cmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	require.NotNil(t, cmd)
	next, _ = next.Update(cmd())

	assert.Contains(t, next.View(), "Restart failed: port in use")
}

func TestDashboardViewFillsTheTerminalExactly(t *testing.T) {
	for _, size := range [][2]int{{200, 50}, {120, 30}, {90, 24}, {89, 24}, {60, 20}, {40, 12}, {24, 8}} {
		for _, mode := range []string{"", "f", "?", "/", "s", "w"} {
			t.Run(fmt.Sprintf("%dx%d%s", size[0], size[1], mode), func(t *testing.T) {
				model, _ := newTestDashboard(t, nil)
				next, _ := model.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				model = feed(next.(dashboardModel),
					envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "postgres", Kind: "dependency", Status: "running"},
					envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "a-rather-long-bundle:with-a-long-target", Bundle: "a-rather-long-bundle", Kind: "target", Status: "failed"},
				)
				for range 40 {
					model = feed(model, envruntime.Event{Type: envruntime.EventProcessOutput, Ref: "a-rather-long-bundle:with-a-long-target", Line: "\x1b[31m日本語\x1b[0m\tline " + strings.Repeat("x", 150)})
				}
				if mode != "" {
					model = press(model, mode)
				}

				lines := strings.Split(model.View(), "\n")

				assert.Len(t, lines, size[1])
				for _, line := range lines {
					assert.Equal(t, size[0], lipgloss.Width(line), line)
				}
			})
		}
	}
}

func TestDashboardHeaderShowsTheEnvironmentAndItsDuration(t *testing.T) {
	model, _ := newTestDashboard(t, nil)
	model = feed(model, envruntime.Event{Type: envruntime.EventUnitDeclared, Ref: "api:serve", Kind: "target", Status: "running"})

	assert.Regexp(t, `● local-stack \d\d:\d\d  CPU 0\.0%  MEM 0B`, model.View())
	assert.NotContains(t, model.View(), "running")
}

type failingController struct {
	fakeController
}

func (*failingController) Restart(context.Context, string) error {
	return errors.New("port in use")
}
