package envtui

import "slices"

type keyHint struct {
	keys  string
	label string
}

type keySection struct {
	title string
	hints []keyHint
}

var dashboardHints = []keyHint{
	{"?", "help"},
	{"q", "quit"},
	{"/", "filter"},
	{"r", "restart"},
	{"c", "copy"},
	{"s", "auto-scroll"},
	{"w", "wrap"},
	{"f", "focus"},
	{"R", "restart all"},
	{"d", "deps"},
}

var dashboardHelp = []keySection{
	{"PROCESSES", []keyHint{
		{"↑/↓ k/j", "select a process, scroll in focus mode"},
		{"/", "filter by name"},
		{"d", "show or hide dependencies"},
		{"r", "restart the selected target"},
		{"R", "restart all targets"},
	}},
	{"LOGS", []keyHint{
		{"wheel pgup/pgdn", "scroll"},
		{"g/G home/end", "jump to the oldest or latest line"},
		{"s", "toggle auto-scroll"},
		{"w", "toggle wrap"},
		{"f", "toggle focus"},
		{"c", "copy the last 50 lines"},
		{"mouse drag", "select and copy"},
	}},
	{"GENERAL", []keyHint{
		{"esc", "clear selection, filter or focus"},
		{"?", "toggle help"},
		{"q", "stop the environment and quit"},
	}},
}

var pickerHints = []keyHint{
	{"↑/↓", "move"},
	{"space", "toggle"},
	{"→/←", "expand"},
	{"enter", "confirm"},
	{"esc", "cancel"},
}

func matchKey(key string, candidates ...string) bool {
	return slices.Contains(candidates, key)
}
