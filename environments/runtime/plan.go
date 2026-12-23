package runtime

import (
	"slices"
	"time"
)

type Plan struct {
	Environment   Environment
	Dependencies  []Dependency
	BeforeTargets []TargetProcess
	DepTargets    []TargetProcess
	Targets       []TargetProcess
	Watches       []Watch
	RunOrder      []string
	DependencyEnv map[string]string
}

func (p *Plan) AllTargets() []TargetProcess {
	return slices.Concat(p.BeforeTargets, p.DepTargets, p.Targets)
}

func (p *Plan) MapTargets(change func(TargetProcess) TargetProcess) *Plan {
	next := *p
	next.BeforeTargets = mapTargets(p.BeforeTargets, change)
	next.DepTargets = mapTargets(p.DepTargets, change)
	next.Targets = mapTargets(p.Targets, change)
	return &next
}

func mapTargets(targets []TargetProcess, change func(TargetProcess) TargetProcess) []TargetProcess {
	changed := make([]TargetProcess, 0, len(targets))
	for _, target := range targets {
		changed = append(changed, change(target))
	}
	return changed
}

type Environment struct {
	Name       string
	Variables  map[string]string
	LiveReload ReloadPolicy
}

type ReloadPolicy struct {
	Enabled  bool
	Debounce string
}

type Dependency struct {
	Ref          string
	Name         string
	Image        string
	Env          map[string]string
	Ports        []string
	Volumes      []string
	ReadinessCmd string
	StopTimeout  *time.Duration
}

type TargetProcess struct {
	Ref          string
	Command      string
	WorkingDir   string
	ReadinessCmd string
	Env          map[string]string
	BaseEnv      map[string]string
	DotenvEnv    map[string]string
	DotenvFiles  []string
	Reload       bool
}

type Watch struct {
	Target  string
	Roots   []string
	Ignore  []string
	Reload  bool
	Enabled bool
}
