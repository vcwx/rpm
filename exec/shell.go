package exec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"

	"github.com/vcwx/rpm/config"
	"github.com/vcwx/rpm/models"
	"github.com/vcwx/rpm/pathsafe"
)

type ShellOptions struct {
	WorkDir string
	Env     []string
	Shell   string
	Stop    config.StopConfig
	Stdout  io.Writer
	Stderr  io.Writer
}

func RunCommand(ctx context.Context, cmdStr string, opts *ShellOptions) error {
	process, err := StartForegroundProcess(ctx, cmdStr, opts)
	if err != nil {
		return err
	}
	if err = process.Wait(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("command exited with status %d", exitErr.ExitCode())
		}
		return err
	}
	return nil
}

func ResolveWorkDir(repoRoot string, target *models.Target) string {
	workDir := target.Config.WorkingDir
	switch workDir {
	case "", "local":
		return filepath.Join(repoRoot, target.BundlePath)
	case "repo_root":
		return repoRoot
	default:
		if filepath.IsAbs(workDir) {
			return workDir
		}
		resolved, err := pathsafe.Resolve(repoRoot, filepath.Join(target.BundlePath, workDir))
		if err != nil {
			return filepath.Join(repoRoot, target.BundlePath)
		}
		return resolved
	}
}
