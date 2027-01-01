//go:build !windows

package pick

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// command runs a program that shows a window and writes the path. code is the one of its end.
func command(ctx context.Context, name string, args ...string) (path, said string, code int, err error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	var out, problems bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problems
	err = cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	}
	said = strings.TrimSpace(problems.String())
	if err != nil {
		err = fmt.Errorf("%s: %w: %.300s", name, err, said)
	}
	return strings.TrimSuffix(out.String(), "\n"), said, code, err
}
