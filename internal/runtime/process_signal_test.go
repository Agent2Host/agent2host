package runtime

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
)

// TestSessionHelper is not a test of its own. The tests below run it as a
// separate process, because real signals stop or end it.
func TestSessionHelper(t *testing.T) {
	home := os.Getenv("A2H_TEST_SESSION_HOME")
	if home == "" {
		t.Skip("only runs as a helper process")
	}
	p, err := Prepare(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := sampleReport()
	auth := mustAuth(r, adapter.Plans{Launch: adapter.LaunchPlan{Executable: filepath.Join(home, "host")}})
	out, err := Execute(p, auth, r, ExecOpts{
		Getenv:         os.Getenv,
		OnHostStarting: func() { fmt.Println("starting") },
	})
	if err != nil {
		t.Fatal(err)
	}
	os.Exit(out.ExitCode)
}

type session struct {
	t    *testing.T
	home string
	pid  int
}

// startSession starts Execute with a shell script as the Host, in a process
// group of its own like a shell job. It returns when the script is ready.
func startSession(t *testing.T, prefix, script string, stdout *os.File) session {
	t.Helper()
	home := t.TempDir()
	body := "#!/bin/sh\ncd '" + home + "'\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(home, "host"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", prefix+`exec "$0" -test.run='^TestSessionHelper$'`, os.Args[0])
	cmd.Env = append(os.Environ(), "A2H_TEST_SESSION_HOME="+home)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if stdout != nil {
		cmd.Stdout = stdout
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := session{t: t, home: home, pid: cmd.Process.Pid}
	t.Cleanup(func() { _ = syscall.Kill(-s.pid, syscall.SIGKILL) })
	for end := time.Now().Add(20 * time.Second); !s.has("ready"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the Host did not start")
		}
	}
	return s
}

func (s session) has(name string) bool {
	_, err := os.Stat(filepath.Join(s.home, name))
	return err == nil
}

// next waits until Agent2Host stops or ends, as its shell does.
func (s session) next() syscall.WaitStatus {
	s.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		var ws syscall.WaitStatus
		if pid, err := syscall.Wait4(s.pid, &ws, syscall.WNOHANG|syscall.WUNTRACED, nil); err != nil {
			s.t.Fatal(err)
		} else if pid == s.pid {
			return ws
		}
	}
	s.t.Fatal("Agent2Host neither stopped nor ended")
	return 0
}

func (s session) wantCleanExit(code int) {
	s.t.Helper()
	if ws := s.next(); !ws.Exited() || ws.ExitStatus() != code {
		s.t.Fatalf("want exit code %d, got status %#x", code, int(ws))
	}
	if left, err := os.ReadDir(filepath.Join(s.home, runsDirName)); err != nil || len(left) != 0 {
		s.t.Fatalf("run folders left: %v %v", left, err)
	}
}

func TestClosedTerminalStillCleansUp(t *testing.T) {
	// Only Agent2Host gets the signal, so it has to pass it on.
	s := startSession(t, "", "trap 'sleep 0.3; touch saved; exit 0' HUP; touch ready; while :; do sleep 0.05; done", nil)
	if err := syscall.Kill(s.pid, syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	s.wantCleanExit(0)
	if !s.has("saved") {
		t.Fatal("the Host was not told that the terminal closed, or not waited for")
	}
}

func TestIgnoredHangupStaysIgnored(t *testing.T) {
	s := startSession(t, `trap "" HUP; `, "touch ready; sleep 0.5; touch finished", nil)
	if err := syscall.Kill(-s.pid, syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	s.wantCleanExit(0)
	if !s.has("finished") {
		t.Fatal("a session started with nohup ended with the terminal")
	}
}

func TestSuspendedHostGivesTheTerminalBack(t *testing.T) {
	s := startSession(t, "", "touch ready; kill -STOP $$; touch resumed; exit 3", nil)
	// On macOS, WaitStatus.Stopped leaves SIGSTOP out.
	if ws := s.next(); ws&0xff != 0x7f {
		t.Fatalf("Agent2Host did not stop with the Host: status %#x", int(ws))
	}
	if s.has("resumed") {
		t.Fatal("the Host was not suspended")
	}
	// The shell's fg.
	if err := syscall.Kill(-s.pid, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	s.wantCleanExit(3)
	if !s.has("resumed") {
		t.Fatal("the Host did not continue")
	}
}

func TestClosedOutputPipeStillCleansUp(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	defer w.Close()
	s := startSession(t, "", "touch ready", w)
	s.wantCleanExit(0)
}

// signalSelf sends a real signal to this process and gives it time to arrive.
func signalSelf(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), sig); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
}

func TestSignalDuringCleanupDoesNotStopIt(t *testing.T) {
	old := wipeSecretsAfterRun
	t.Cleanup(func() { wipeSecretsAfterRun = old })
	wiped := false
	wipeSecretsAfterRun = func(p Prepared, plan adapter.NativeProjectionPlan, secrets map[string]string) error {
		signalSelf(t, syscall.SIGHUP)
		wiped = true
		return old(p, plan, secrets)
	}
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := sampleReport()
	auth := mustAuth(r, adapter.Plans{Launch: adapter.LaunchPlan{Executable: "/usr/bin/true"}})
	if out, err := Execute(p, auth, r, ExecOpts{Getenv: os.Getenv}); err != nil || out.Class != ClassHostProcess {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if _, err := os.Stat(p.Root); !wiped || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wiped=%v, run folder: %v", wiped, err)
	}
}

func TestSignalBeforeStartKeepsHostFromStarting(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	host := filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(host, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sent := false
	getenv := func(key string) string {
		if !sent {
			sent = true
			signalSelf(t, syscall.SIGTERM)
		}
		return os.Getenv(key)
	}
	r := sampleReport()
	auth := mustAuth(r, adapter.Plans{Launch: adapter.LaunchPlan{Executable: host}})
	out, err := Execute(p, auth, r, ExecOpts{Getenv: getenv, OnHostStarting: func() { t.Error("announced a start") }})
	if err == nil || out.Class != ClassPreLaunch || out.Stage != "interrupted" || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	for _, path := range []string{marker, p.Root} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: %v", path, err)
		}
	}
}
