package create_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rootconfig "github.com/vcwx/rpm/config"
	envconfig "github.com/vcwx/rpm/environments/config"
	envcreate "github.com/vcwx/rpm/environments/create"
	envspec "github.com/vcwx/rpm/environments/spec"
)

func TestRunCreateNonInteractiveWritesSortedBlueprint(t *testing.T) {
	repo := newTestRepo(t)

	err := envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name:           "local-stack",
		Targets:        []string{"ts-app:web", "go-app:echo-123"},
		ReloadEnabled:  true,
		NonInteractive: true,
	})

	require.NoError(t, err)
	blueprint, err := envconfig.LoadBlueprint(repo, "local-stack")
	require.NoError(t, err)
	assert.Equal(t, []string{"go-app:echo-123", "ts-app:web"}, []string{blueprint.Targets[0].Ref, blueprint.Targets[1].Ref})
	assert.True(t, blueprint.DependencyPolicy.Enabled)
	assert.Equal(t, []string{"mailhog", "postgres"}, blueprint.DependencyPolicy.Include)
	assert.Empty(t, blueprint.DependencyPolicy.Exclude)
	plan := resolveBlueprint(t, repo, "local-stack")
	assert.Equal(t, []string{"go-app:echo-123", "ts-app:web"}, []string{plan.Targets[0].Ref, plan.Targets[1].Ref})
}

func TestRunCreateNonInteractiveRequiresNameAndTargets(t *testing.T) {
	repo := newTestRepo(t)

	assert.ErrorIs(t, envcreate.RunCreate(repo, envcreate.CreateOptions{NonInteractive: true}), envcreate.ErrMissingBlueprintName)
	assert.ErrorIs(t, envcreate.RunCreate(repo, envcreate.CreateOptions{Name: "local", NonInteractive: true}), envcreate.ErrMissingTargets)
}

func TestRunCreateAndEditNonInteractiveBeforeTargets(t *testing.T) {
	repo := newTestRepo(t)

	err := envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name:           "local-stack",
		Targets:        []string{"go-app:echo-123"},
		Before:         []string{"go-app:web"},
		ReloadEnabled:  true,
		NonInteractive: true,
	})
	require.NoError(t, err)

	err = envcreate.RunEdit(repo, envcreate.EditOptions{
		Name:           "local-stack",
		AddBefore:      []string{"python-app:echo-456"},
		RemoveBefore:   []string{"go-app:web"},
		NonInteractive: true,
	})
	require.NoError(t, err)

	blueprint, err := envconfig.LoadBlueprint(repo, "local-stack")
	require.NoError(t, err)
	assert.Equal(t, []string{"python-app:echo-456"}, blueprint.Before)
	plan := resolveBlueprint(t, repo, "local-stack")
	assert.Equal(t, []string{"python-app:echo-456"}, []string{plan.BeforeTargets[0].Ref})
}

func TestRunCreateNonInteractiveRejectsUnknownTargetReloadRef(t *testing.T) {
	repo := newTestRepo(t)

	err := envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name:           "local-stack",
		Targets:        []string{"go-app:echo-123"},
		ReloadEnabled:  true,
		TargetReload:   map[string]bool{"missing:echo-123": false},
		NonInteractive: true,
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown blueprint target ref")
}

func TestRunEditNonInteractiveAddsTarget(t *testing.T) {
	repo := newTestRepo(t)
	require.NoError(t, envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name:           "local-stack",
		Targets:        []string{"go-app:echo-123"},
		ReloadEnabled:  true,
		NonInteractive: true,
	}))

	err := envcreate.RunEdit(repo, envcreate.EditOptions{
		Name:           "local-stack",
		AddTargets:     []string{"python-app:echo-456"},
		NonInteractive: true,
	})

	require.NoError(t, err)
	blueprint, err := envconfig.LoadBlueprint(repo, "local-stack")
	require.NoError(t, err)
	assert.Equal(t, []string{"go-app:echo-123", "python-app:echo-456"}, []string{blueprint.Targets[0].Ref, blueprint.Targets[1].Ref})
	assert.Equal(t, []string{"postgres", "redis"}, blueprint.DependencyPolicy.Include)
}

func TestRunEditNonInteractiveClearsLegacyDependencyExcludes(t *testing.T) {
	repo := newTestRepo(t)
	require.NoError(t, envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name:           "local-stack",
		Targets:        []string{"go-app:echo-123"},
		ReloadEnabled:  true,
		NonInteractive: true,
	}))

	err := envcreate.RunEdit(repo, envcreate.EditOptions{
		Name:           "local-stack",
		ExcludeDeps:    []string{"postgres"},
		NonInteractive: true,
	})

	require.NoError(t, err)
	blueprint, err := envconfig.LoadBlueprint(repo, "local-stack")
	require.NoError(t, err)
	assert.True(t, blueprint.DependencyPolicy.Enabled)
	assert.Equal(t, []string{"postgres"}, blueprint.DependencyPolicy.Include)
	assert.Empty(t, blueprint.DependencyPolicy.Exclude)
}

func TestRunCreateInteractiveWritesBlueprint(t *testing.T) {
	repo := newTestRepo(t)

	err := envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name: "local-stack",
		In:   strings.NewReader("go-app:app_dev,ts-app:app_dev\n\nn\n"),
	})

	require.NoError(t, err)
	blueprint, err := envconfig.LoadBlueprint(repo, "local-stack")
	require.NoError(t, err)
	assert.Equal(t, []string{"go-app:app_dev", "ts-app:app_dev"}, []string{blueprint.Targets[0].Ref, blueprint.Targets[1].Ref})
	assert.True(t, blueprint.ReloadPolicy.Enabled)
	assert.Nil(t, blueprint.Targets[0].Reload)
	assert.Nil(t, blueprint.Targets[1].Reload)
	assert.True(t, blueprint.DependencyPolicy.Enabled)
	assert.Equal(t, []string{"mailhog", "postgres"}, blueprint.DependencyPolicy.Include)
}

func TestRunCreateInteractiveCanGloballyDisableLiveReload(t *testing.T) {
	repo := newTestRepo(t)

	err := envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name: "local-stack",
		In:   strings.NewReader("go-app:app_dev\n\ny\nn\n"),
	})

	require.NoError(t, err)
	blueprint, err := envconfig.LoadBlueprint(repo, "local-stack")
	require.NoError(t, err)
	assert.False(t, blueprint.ReloadPolicy.Enabled)
	assert.Nil(t, blueprint.Targets[0].Reload)
}

func TestRunEditInteractiveRewritesBlueprint(t *testing.T) {
	repo := newTestRepo(t)
	require.NoError(t, envcreate.RunCreate(repo, envcreate.CreateOptions{
		Name:           "local-stack",
		Targets:        []string{"go-app:echo-123"},
		ReloadEnabled:  true,
		NonInteractive: true,
	}))

	err := envcreate.RunEdit(repo, envcreate.EditOptions{
		Name: "local-stack",
		In:   strings.NewReader("go-app:app_dev,python-app:app_dev\n\n\n\n\n"),
	})

	require.NoError(t, err)
	blueprint, err := envconfig.LoadBlueprint(repo, "local-stack")
	require.NoError(t, err)
	assert.Equal(t, []string{"go-app:app_dev", "python-app:app_dev"}, []string{blueprint.Targets[0].Ref, blueprint.Targets[1].Ref})
	plan := resolveBlueprint(t, repo, "local-stack")
	assert.Equal(t, []string{"go-app:app_dev", "python-app:app_dev"}, []string{plan.Targets[0].Ref, plan.Targets[1].Ref})
}

func newTestRepo(t *testing.T) *rootconfig.Config {
	t.Helper()
	repoRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repoRoot, "repo.yml"), []byte(`
project:
  name: test-project
shell: /bin/sh
env:
  deps:
    - name: postgres
      image: postgres:16
    - name: mailhog
      image: mailhog/mailhog:v1.0.1
    - name: redis
      image: redis:7
`), 0644))
	writeBundle(t, repoRoot, "go-app", "postgres")
	writeBundle(t, repoRoot, "ts-app", "mailhog")
	writeBundle(t, repoRoot, "python-app", "redis")
	return rootconfig.NewConfigWithRepoFile(filepath.Join(repoRoot, "repo.yml"))
}

func writeBundle(t *testing.T, repoRoot string, name string, dep string) {
	t.Helper()
	bundleRoot := filepath.Join(repoRoot, "apps", name)
	require.NoError(t, os.MkdirAll(bundleRoot, 0755))
	echoTarget := "echo-123"
	if name == "python-app" {
		echoTarget = "echo-456"
	}
	require.NoError(t, os.WriteFile(filepath.Join(bundleRoot, "rpm.yml"), []byte(`
name: `+name+`
env:
  deps:
    - `+dep+`
targets:
  - name: `+echoTarget+`
    cmd: echo `+echoTarget+`
  - name: app_dev
    cmd: echo app_dev
  - name: web
    cmd: echo web
`), 0644))
}

func resolveBlueprint(t *testing.T, repo *rootconfig.Config, name string) *envspec.ResolvedEnvironment {
	t.Helper()
	blueprint, err := envconfig.LoadBlueprint(repo, name)
	require.NoError(t, err)
	resolved, err := envspec.Resolve(repo, blueprint)
	require.NoError(t, err)
	return resolved
}
