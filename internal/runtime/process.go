package runtime

import (
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
)

var hostStartHooks sync.Map // *exec.Cmd → func(pid int)

// HostProcessResult records facts observed while Agent2Host waited for the Host.
// It records Ctrl-C itself rather than inferring it from a Host exit code:
// Hosts are free to use any exit code after an interrupt.
type HostProcessResult struct {
	Interrupted bool
}

// runHostProcess keeps Agent2Host alive when the terminal interrupts it or is
// closed, so it can wait for the Host to exit and run finalization (including
// host-auth persistence). The Host remains in the foreground process group: an
// interactive Host must be able to read the terminal.
func runHostProcess(cmd *exec.Cmd, launch adapter.LaunchPlan) (HostProcessResult, error) {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, adapter.StopSignals()...)
	defer signal.Stop(signals)
	return runHostProcessWithSignalsAndStarted(cmd, launch, signals, nil)
}

// runHostProcessWithSignalsAndStarted exists so the signal-to-Host path can be
// verified without delivering an interrupt to the test process.
func runHostProcessWithSignalsAndStarted(cmd *exec.Cmd, launch adapter.LaunchPlan, signals <-chan os.Signal, started chan<- *os.Process) (HostProcessResult, error) {
	changed := make(chan os.Signal, 1)
	signal.Notify(changed, syscall.SIGCHLD)
	defer signal.Stop(changed)
	if err := cmd.Start(); err != nil {
		return HostProcessResult{}, err
	}
	notifyHostStarted(cmd)
	if started != nil {
		started <- cmd.Process
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	result := HostProcessResult{}
	w := hostWorker{launcher: cmd.Process.Pid, name: launch.Worker}
	var look, tooLong <-chan time.Time
	if w.name != "" {
		look = time.After(workerPoll)
	}
	begun := time.Now()
	for {
		select {
		case err := <-done:
			w.stop()
			return result, err
		case <-look:
			if w.find(); time.Since(begun) < workerStart {
				look = time.After(workerPoll)
			}
		case <-tooLong:
			w.signal(syscall.SIGKILL)
		case <-changed:
			// A Host can suspend only itself. The shell waits for Agent2Host,
			// so without this the terminal would hang.
			if hostSuspended(cmd.Process.Pid) {
				_ = syscall.Kill(os.Getpid(), syscall.SIGSTOP)
			}
		case sig := <-signals:
			// Ctrl-C is delivered by the terminal to Agent2Host and the Host
			// together. Do not send it a second time: Claude uses the first
			// Ctrl-C to cancel work and the second to exit.
			if sig == os.Interrupt {
				result.Interrupted = true
				continue
			}
			if launch.LeavesCommands {
				w.started = append(w.started, descendants(w.launcher)...)
			}
			if w.find(); w.signal(sig.(syscall.Signal)) {
				// The launcher ends by itself after its worker.
				if tooLong == nil {
					tooLong = time.After(workerGrace)
				}
				continue
			}
			// If this fails, the Host still runs and still needs its files. Only
			// its end may lead to the cleanup.
			_ = cmd.Process.Signal(sig)
		}
	}
}

// hostSuspended looks twice: just after the shell continues both processes, the
// Host can still look stopped for a moment.
func hostSuspended(pid int) bool {
	if !processStopped(pid) {
		return false
	}
	time.Sleep(100 * time.Millisecond)
	return processStopped(pid)
}

func notifyHostStarted(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if v, ok := hostStartHooks.Load(cmd); ok {
		if fn, ok := v.(func(int)); ok && fn != nil {
			fn(cmd.Process.Pid)
		}
	}
}

var runHostProcessFn = runHostProcess
