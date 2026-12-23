package config

import (
	"cmp"
	"path"
	"strings"
	"time"

	"github.com/vcwx/rpm/glob"
)

type RepoConfig struct {
	Project ProjectConfig `koanf:"project"`
	Shell   string        `koanf:"shell"`
	Stop    StopConfig    `koanf:"stop"`
	Env     RepoEnvConfig `koanf:"env"`
	Init    []InitStep    `koanf:"init"`
	Ignore  []string      `koanf:"ignore"`
	Logger  LoggerConfig  `koanf:"logger"`
	Logs    LogsConfig    `koanf:"logs"`
}

type ProjectConfig struct {
	Name string `koanf:"name"`
}

type StopConfig struct {
	Interrupt *time.Duration `koanf:"interrupt"`
	Timeout   *time.Duration `koanf:"timeout"`
	Reload    *time.Duration `koanf:"reload"`
}

type RepoEnvConfig struct {
	Vars         map[string]string       `koanf:"vars"`
	Deps         []EnvironmentDependency `koanf:"deps"`
	CleanVolumes *bool                   `koanf:"clean-volumes"`
}

type InitStep struct {
	Label      string `koanf:"label"`
	CheckCmd   string `koanf:"check_cmd"`
	InstallCmd string `koanf:"install_cmd"`
}

type EnvironmentDependency struct {
	Name         string            `koanf:"name"`
	Image        string            `koanf:"image"`
	Env          map[string]string `koanf:"env"`
	Ports        []string          `koanf:"ports"`
	Volumes      []string          `koanf:"volumes"`
	ReadinessCmd string            `koanf:"readiness-cmd"`
	StopTimeout  *time.Duration    `koanf:"stop-timeout"`
}

type LoggerConfig struct {
	DateTime LoggerDateTimeConfig `koanf:"datetime"`
}

type LoggerDateTimeConfig struct {
	Format string `koanf:"format"`
}

type LogsConfig struct {
	Enabled bool            `koanf:"enabled"`
	Build   LogOutputConfig `koanf:"build"`
	Test    LogOutputConfig `koanf:"test"`
	Dev     LogOutputConfig `koanf:"dev"`
	Env     LogOutputConfig `koanf:"env"`
}

type LogOutputConfig struct {
	Out string `koanf:"out"`
}

func (l LogsConfig) filePatterns() []string {
	fileName := strings.Repeat("[0-9]", 13) + ".txt"
	var patterns []string
	for _, output := range []LogOutputConfig{l.Build, l.Test, l.Dev, l.Env} {
		patterns = append(patterns, "//"+path.Join(glob.Escape(output.Out), "**", fileName))
	}
	return patterns
}

func (r *RepoConfig) SetDefaults() {
	r.Shell = cmp.Or(r.Shell, "/bin/sh")
	r.Stop.SetDefaults()
	if r.Env.Vars == nil {
		r.Env.Vars = make(map[string]string)
	}
	if r.Env.Deps == nil {
		r.Env.Deps = []EnvironmentDependency{}
	}
	for i := range r.Env.Deps {
		r.Env.Deps[i].SetDefaults()
	}
	if r.Env.CleanVolumes == nil {
		clean := true
		r.Env.CleanVolumes = &clean
	}
	if r.Init == nil {
		r.Init = []InitStep{}
	}
	if r.Ignore == nil {
		r.Ignore = make([]string, 0)
	}
	r.Logger.DateTime.Format = cmp.Or(r.Logger.DateTime.Format, time.RFC3339)
	r.Logs.Build.Out = cmp.Or(r.Logs.Build.Out, "log/rpm/build")
	r.Logs.Test.Out = cmp.Or(r.Logs.Test.Out, "log/rpm/test")
	r.Logs.Dev.Out = cmp.Or(r.Logs.Dev.Out, "log/rpm/dev")
	r.Logs.Env.Out = cmp.Or(r.Logs.Env.Out, "log/rpm/env")
}

func (s *StopConfig) SetDefaults() {
	s.Interrupt = cmp.Or(s.Interrupt, new(10*time.Second))
	s.Timeout = cmp.Or(s.Timeout, new(20*time.Second))
	s.Reload = cmp.Or(s.Reload, new(5*time.Second))
}

func (d *EnvironmentDependency) SetDefaults() {
	if d.Env == nil {
		d.Env = make(map[string]string)
	}
	if d.Ports == nil {
		d.Ports = []string{}
	}
	if d.Volumes == nil {
		d.Volumes = []string{}
	}
}
