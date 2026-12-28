package envtui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/vcwx/rpm/environments/metrics"
	envruntime "github.com/vcwx/rpm/environments/runtime"
)

const (
	spinnerInterval = 100 * time.Millisecond
	edgeInterval    = 50 * time.Millisecond
	noticeDuration  = 3 * time.Second
	metricsInterval = time.Second
)

type eventsMsg []envruntime.Event

type metricsMsg struct {
	snapshot metrics.Snapshot
}

type tickMsg struct{}

type edgeTickMsg struct{}

type noticeMsg string

type noticeExpiredMsg struct {
	serial int
}

type runnerDoneMsg struct {
	err error
}

func tick() tea.Cmd {
	return tea.Tick(spinnerInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

func edgeTick() tea.Cmd {
	return tea.Tick(edgeInterval, func(time.Time) tea.Msg { return edgeTickMsg{} })
}

func expireNotice(serial int) tea.Cmd {
	return tea.Tick(noticeDuration, func(time.Time) tea.Msg { return noticeExpiredMsg{serial: serial} })
}
