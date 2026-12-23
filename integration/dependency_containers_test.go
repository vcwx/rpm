package integration

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

const dependencyContainerImage = "nginx:1.27-alpine"

func TestIntegration_UpRecoversAfterDependencyHostPortConflict(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	hostPort := listener.Addr().(*net.TCPAddr).Port
	project, container := dependencyContainerProject("port-conflict")
	plan := dependencyContainerPlan(strconv.Itoa(hostPort) + ":80")
	cli := docker.NewCLI(docker.Options{Project: project})
	defer func() { assert.NoError(t, cli.Down(context.Background(), "dev", plan)) }()

	_, err = cli.Up(ctx, "dev", plan)
	require.Error(t, err)
	assert.Empty(t, dockerOutput(t, "ps", "-aq", "--filter", "name="+container))

	require.NoError(t, listener.Close())
	_, err = cli.Up(ctx, "dev", plan)
	require.NoError(t, err)
	assert.Equal(t, project+"-dev", containerNetworks(t, container))
}

func dependencyContainerProject(name string) (string, string) {
	project := fmt.Sprintf("rpm-test-%s-%d", name, time.Now().UnixNano())
	return project, project + "-dev-web"
}

func dependencyContainerPlan(ports ...string) *envruntime.Plan {
	return &envruntime.Plan{
		Environment: envruntime.Environment{Name: "dev"},
		Dependencies: []envruntime.Dependency{{
			Ref:   "web",
			Name:  "web",
			Image: dependencyContainerImage,
			Ports: ports,
		}},
	}
}

func containerNetworks(t *testing.T, container string) string {
	t.Helper()
	return dockerOutput(t, "inspect", "--format", "{{range $name, $_ := .NetworkSettings.Networks}}{{$name}} {{end}}", container)
}

func dockerOutput(t *testing.T, args ...string) string {
	t.Helper()
	output, err := exec.Command("docker", args...).CombinedOutput()
	require.NoError(t, err, string(output))
	return strings.TrimSpace(string(output))
}
