package envtui

import (
	"io"

	"github.com/charmbracelet/lipgloss"
)

var (
	colAccent    = lipgloss.AdaptiveColor{Light: "#2563eb", Dark: "#7aa2f7"}
	colToggled   = lipgloss.AdaptiveColor{Light: "#0284c7", Dark: "#7dcfff"}
	colText      = lipgloss.AdaptiveColor{Light: "#1e293b", Dark: "#d5daea"}
	colMuted     = lipgloss.AdaptiveColor{Light: "#64748b", Dark: "#7f88a8"}
	colBorder    = lipgloss.AdaptiveColor{Light: "#cbd5e1", Dark: "#3b4261"}
	colOnAccent  = lipgloss.AdaptiveColor{Light: "#ffffff", Dark: "#16161e"}
	colRow       = lipgloss.AdaptiveColor{Light: "#e2e8f0", Dark: "#292e42"}
	colSelection = lipgloss.AdaptiveColor{Light: "#bfdbfe", Dark: "#3d59a1"}
	colRunning   = lipgloss.AdaptiveColor{Light: "#15803d", Dark: "#9ece6a"}
	colBusy      = lipgloss.AdaptiveColor{Light: "#b45309", Dark: "#e0af68"}
	colFailed    = lipgloss.AdaptiveColor{Light: "#dc2626", Dark: "#f7768e"}
)

var bundleColors = []lipgloss.AdaptiveColor{
	{Light: "#0e7490", Dark: "#7dcfff"},
	{Light: "#7e22ce", Dark: "#bb9af7"},
	{Light: "#b45309", Dark: "#e0af68"},
	{Light: "#0f766e", Dark: "#73daca"},
	{Light: "#be185d", Dark: "#ff9bcf"},
	{Light: "#1d4ed8", Dark: "#7aa2f7"},
	{Light: "#4d7c0f", Dark: "#b9d977"},
	{Light: "#c2410c", Dark: "#ff9e64"},
}

type theme struct {
	r *lipgloss.Renderer

	text      lipgloss.Style
	strong    lipgloss.Style
	muted     lipgloss.Style
	accent    lipgloss.Style
	toggled   lipgloss.Style
	failed    lipgloss.Style
	badge     lipgloss.Style
	border    lipgloss.Style
	cursor    lipgloss.Style
	selection lipgloss.Style
	overlay   lipgloss.Style
}

func newTheme(w io.Writer) *theme {
	r := lipgloss.NewRenderer(w)
	r.HasDarkBackground()
	accent := r.NewStyle().Bold(true).Foreground(colAccent)
	return &theme{
		r:         r,
		text:      r.NewStyle(),
		strong:    r.NewStyle().Bold(true),
		muted:     r.NewStyle().Foreground(colMuted),
		accent:    accent,
		toggled:   r.NewStyle().Foreground(colToggled),
		failed:    r.NewStyle().Foreground(colFailed),
		badge:     r.NewStyle().Bold(true).Foreground(colOnAccent).Background(colAccent).Padding(0, 1),
		border:    r.NewStyle().Foreground(colBorder),
		cursor:    r.NewStyle().Bold(true).Foreground(colText).Background(colRow),
		selection: r.NewStyle().Foreground(colText).Background(colSelection),
		overlay:   r.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colAccent).Padding(0, 2),
	}
}

func (t *theme) status(status unitStatus) lipgloss.Style {
	style := t.r.NewStyle()
	switch status {
	case statusRunning, statusExited:
		return style.Foreground(colRunning)
	case statusReloading, statusStarting:
		return style.Foreground(colBusy)
	case statusFailed:
		return style.Foreground(colFailed)
	default:
		return style.Foreground(colMuted)
	}
}

func (t *theme) bundle(index int) lipgloss.Style {
	return t.r.NewStyle().Bold(true).Foreground(bundleColors[index%len(bundleColors)])
}

func statusGlyph(status unitStatus, frame int) string {
	switch status {
	case statusRunning:
		return "●"
	case statusReloading, statusStarting:
		return spinnerFrames[frame%len(spinnerFrames)]
	case statusFailed:
		return "✕"
	case statusExited:
		return "✓"
	default:
		return "○"
	}
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func groupLabel(kind unitKind) string {
	switch kind {
	case kindDependency:
		return "DEPENDENCIES"
	case kindBefore:
		return "BEFORE"
	case kindDepTarget:
		return "BUILD"
	case kindTarget:
		return "TARGETS"
	default:
		return "ENVIRONMENT"
	}
}
