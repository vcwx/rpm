package integration

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	envruntime "github.com/vcwx/rpm/environments/runtime"
	"github.com/vcwx/rpm/environments/runtime/docker"
)

func TestIntegration_UpAndDownIgnoreNetworksWithSimilarNames(t *testing.T) {
	t.Parallel()
	shouldSkip(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	project := fmt.Sprintf("rpm-test-network-%d", time.Now().UnixNano())
	network := project + "-dev"
	similar := network + "-other"
	plan := &envruntime.Plan{Environment: envruntime.Environment{Name: "dev"}}
	cli := docker.NewCLI(docker.Options{Project: project})
	docker := func(args ...string) string {
		output, err := exec.Command("docker", args...).CombinedOutput()
		require.NoError(t, err, string(output))
		return strings.TrimSpace(string(output))
	}
	docker("network", "create", similar)
	defer func() { _ = exec.Command("docker", "network", "rm", similar, network).Run() }()
	list := func() []string {
		return strings.Fields(docker("network", "ls", "--filter", "name="+network, "--format", "{{.Name}}"))
	}

	_, err := cli.Up(ctx, "dev", plan)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{network, similar}, list())

	require.NoError(t, cli.Down(ctx, "dev", plan))
	assert.Equal(t, []string{similar}, list())

	require.NoError(t, cli.Down(ctx, "dev", plan))
	assert.Equal(t, []string{similar}, list())
}
