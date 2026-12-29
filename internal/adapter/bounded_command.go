package adapter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

var (
	// boundedTimeout limits every Host inspection command.
	boundedTimeout = 8 * time.Second
	// boundedPipeWait is how long to wait for output after the command itself
	// ended, in case a child still holds the pipe.
	boundedPipeWait = time.Second
)

var errInterrupted = errors.New("interrupted")

// StopSignals lists the signals that ask Agent2Host to end. One that was
// ignored when Agent2Host started stays ignored, so a session started with
// nohup survives a closed terminal.
func StopSignals() []os.Signal {
	var out []os.Signal
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(sig) {
			out = append(out, sig)
		}
	}
	return out
}

type boundedCommand struct {
	Exe  string
	Args []string
	Env  []string
	Dir  string
}

type boundedResult struct {
	Stdout, Stderr string
	Err            error
	label          string
	timedOut       bool
}

// runBounded runs one Host inspection command with a time limit. The command
// gets its own process group, so nothing it started is left behind when it
// hangs or leaves a child holding the output.
func runBounded(c boundedCommand) boundedResult {
	// The command does not get the terminal's Ctrl-C, so pass it on.
	base, stop := signal.NotifyContext(context.Background(), StopSignals()...)
	defer stop()
	ctx, cancel := context.WithTimeout(base, boundedTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Exe, c.Args...)
	cmd.Env, cmd.Dir = c.Env, c.Dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	killGroup := func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Cancel = killGroup
	cmd.WaitDelay = boundedPipeWait
	err := cmd.Run()
	res := boundedResult{Stdout: stdout.String(), Stderr: stderr.String(), Err: err, label: strings.Join(c.Args, " ")}
	if len(c.Args) > 3 {
		res.label = strings.Join(c.Args[len(c.Args)-3:], " ")
	}
	childLeft := errors.Is(err, exec.ErrWaitDelay)
	if childLeft {
		// The command ended, but a child of it still holds the output.
		_ = killGroup()
	}
	switch {
	case base.Err() != nil:
		// The signal was taken from the user, so it must never get lost.
		res.Err = errInterrupted
	case ctx.Err() != nil && err != nil:
		res.timedOut, res.Err = true, ctx.Err()
	case childLeft:
		res.Err = nil
	}
	return res
}

// reason explains a failure in one line without echoing the full command.
func (r boundedResult) reason() string {
	if r.timedOut {
		return fmt.Sprintf("%q did not finish within %s", r.label, boundedTimeout)
	}
	if line, _, _ := strings.Cut(strings.TrimSpace(r.Stderr), "\n"); line != "" {
		return fmt.Sprintf("%q failed: %s", r.label, line)
	}
	return fmt.Sprintf("%q failed: %v", r.label, r.Err)
}
