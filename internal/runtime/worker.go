package runtime

import (
	"syscall"
	"time"
)

const (
	workerPoll  = 100 * time.Millisecond
	workerStart = 10 * time.Second
)

// workerGrace is how long a worker may take to end. Kiro CLI 2.21.0 needed less
// than half a second in real sessions, but ignored the signal while it waited
// for more piped input.
var workerGrace = 3 * time.Second

// processID is a process number with its start time, because numbers are reused.
type processID struct {
	pid     int
	started int64
}

type processInfo struct {
	processID
	parent int
	name   string
}

func (id processID) alive() bool {
	return id.started != 0 && processStarted(id.pid) == id.started
}

// hostWorker is the program that does the work when the Host command only
// starts it. kiro-cli starts kiro-cli-chat and waits for it, but on SIGTERM it
// ends at once and tells nobody. kiro-cli-chat would then go on without the
// session's files, and so without the Agent's hooks. For the other Hosts there
// is no such program, and only started can be set.
type hostWorker struct {
	launcher int
	name     string
	id       processID
	// started holds what ran in the session when it was told to stop.
	started []processID
}

// find keeps the last worker it saw: a launcher that is gone has no children.
func (w *hostWorker) find() {
	if w.name == "" {
		return
	}
	for _, p := range processTable() {
		if p.parent == w.launcher && p.name == w.name {
			w.id = p.processID
		}
	}
}

// signal reports whether there was a worker to send the signal to.
func (w *hostWorker) signal(sig syscall.Signal) bool {
	if !w.id.alive() {
		return false
	}
	w.started = append(w.started, descendants(w.id.pid)...)
	return syscall.Kill(w.id.pid, sig) == nil
}

// stop runs after the launcher has ended and before the session's files are
// removed. It ends a worker that is still there, and the commands that a
// stopped session left behind. After a normal end there is nothing to do.
func (w *hostWorker) stop() {
	if w.signal(syscall.SIGTERM) {
		end(w.id)
	}
	end(w.started...)
}

// end asks the processes to stop, and kills those that do not in time.
func end(ids ...processID) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		for _, id := range ids {
			if id.alive() {
				_ = syscall.Kill(id.pid, sig)
			}
		}
		for late := time.Now().Add(workerGrace); ; time.Sleep(10 * time.Millisecond) {
			if !anyAlive(ids) {
				return
			}
			if time.Now().After(late) {
				break
			}
		}
	}
}

func anyAlive(ids []processID) bool {
	for _, id := range ids {
		if id.alive() {
			return true
		}
	}
	return false
}

// descendants lists the processes that root started, directly or not.
func descendants(root int) []processID {
	table, family := processTable(), map[int]bool{root: true}
	var found []processID
	for more := true; more; {
		more = false
		for _, p := range table {
			if family[p.parent] && !family[p.pid] {
				family[p.pid], more = true, true
				found = append(found, p.processID)
			}
		}
	}
	return found
}
