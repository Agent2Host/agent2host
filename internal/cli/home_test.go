package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/cli"
)

func runHomeCLI(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out, errb bytes.Buffer
	if code := cli.Main(append([]string{"a2h"}, args...), &out, &errb); code != want {
		t.Fatalf("a2h %v: code=%d, want %d, stdout=%q stderr=%q", args, code, want, out.String(), errb.String())
	}
	return errb.String()
}

func TestCLIHomeUsesSelectedDirectory(t *testing.T) {
	src := writeMiniSystem(t, `{"mode":"invocation"}`)
	for _, name := range []string{"missing", "empty", "finder"} {
		t.Run(name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), ".a2h-trial")
			if name != "missing" {
				if err := os.Mkdir(home, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			finder := filepath.Join(home, ".DS_Store")
			if name == "finder" {
				if err := os.WriteFile(finder, []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			runHomeCLI(t, cli.ExitOK, "--home", home, "register", src)
			runHomeCLI(t, cli.ExitOK, "--home", home, "inspect", "mini-sys/demo")
			if _, err := os.Stat(filepath.Join(home, "space", "registry.json")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(home, ".a2h")); !os.IsNotExist(err) {
				t.Fatal("unexpected nested data home")
			}
			if name == "finder" {
				if b, err := os.ReadFile(finder); err != nil || string(b) != "keep" {
					t.Fatalf("changed .DS_Store: %q, %v", b, err)
				}
			}
		})
	}
}

func TestCLIHomeRejectsMixedDirectoryBeforeChanges(t *testing.T) {
	src := writeMiniSystem(t, `{"mode":"invocation"}`)
	home := t.TempDir()
	t.Setenv("A2H_HOME", home)
	path := filepath.Join(home, "mine.json")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--home", home, "register", src}, {"list"}, {"remove", "mini-sys"},
		{"--home", home, "clean", "--runtime"}, {"clean", "--dry-run"},
		{"--accept-warnings", "run", "mini-sys/demo", "--host", "claude-code"},
	} {
		msg := runHomeCLI(t, cli.ExitPrecondition, args...)
		if !strings.Contains(msg, "mine.json") || !strings.Contains(msg, "empty directory") || !strings.Contains(msg, ".a2h") {
			t.Fatalf("expected safe home suggestion, got %q", msg)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "keep" {
		t.Fatalf("changed unrelated file: %q, %v", b, err)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 1 {
		t.Fatalf("wrote into unrelated directory: %v %v", entries, err)
	}
}

func TestCLIHomeRecheckedAfterAuthorization(t *testing.T) {
	home, stub := registerLaunchRun(t)
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) {
			// A new file appears while the preflight is running.
			return "1.0.0-test", os.WriteFile(filepath.Join(home, "notes.txt"), []byte("keep"), 0o600)
		},
	))
	defer restore()
	msg := runHomeCLI(t, cli.ExitPrecondition, "--home", home, "run", "launch-ok/plain-agent", "--host", "claude-code", "--accept-warnings")
	if !strings.Contains(msg, "notes.txt") {
		t.Fatalf("expected refusal for the new file, got %q", msg)
	}
	assertNoRunDirs(t, home)
}

func TestCLIHomeRejectsInternalWorkRootBeforeRecoveryOrProbe(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("A2H_HOME", "")
	home := filepath.Join(user, ".a2h")
	alias := filepath.Join(user, "alias")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(home, "runs", "0123456789abcdef")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(left, "begun")
	if err := os.WriteFile(marker, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(func(string) (string, error) {
		t.Fatal("Host probe attempted for an internal work root")
		return "", nil
	}, nil))
	defer restore()
	refuse := func(args ...string) {
		t.Helper()
		for _, cmd := range []string{"check", "run"} {
			base := []string{cmd, "mini-sys/demo", "--host", "claude-code"}
			if cmd == "run" {
				base = append(base, "--accept-warnings")
			}
			msg := runHomeCLI(t, cli.ExitPrecondition, append(base, args...)...)
			if !strings.Contains(msg, "Agent2Host home") || !strings.Contains(msg, "outside") {
				t.Fatalf("%s: unexpected error %q", cmd, msg)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("%s recovered a run before rejecting the work root: %v", cmd, err)
			}
		}
	}
	runHomeCLI(t, cli.ExitOK, "register", writeMiniSystem(t, `{"mode":"invocation"}`))
	for _, project := range []string{home, filepath.Dir(left), left, filepath.Join(home, "space"), filepath.Join(alias, "runs")} {
		refuse("--project", project)
	}
	refuse("--home", alias, "--project", home)
	// The invocation directory is the work root when --project is absent.
	func() {
		start, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(left); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Chdir(start); err != nil {
				t.Fatal(err)
			}
		}()
		refuse()
	}()
	runHomeCLI(t, cli.ExitOK, "remove", "mini-sys")
	runHomeCLI(t, cli.ExitOK, "register", writeMiniSystem(t, `{"mode":"fixed","path_from_home":"alias/runs/future"}`))
	refuse()
	if _, err := os.Stat(filepath.Join(home, "runs", "future")); !os.IsNotExist(err) {
		t.Fatal("created a rejected fixed work root")
	}
}

func TestCLIHomeAllowsProjectContainingDataHome(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("A2H_HOME", "")
	runHomeCLI(t, cli.ExitOK, "register", writeMiniSystem(t, `{"mode":"invocation"}`))
	stub := filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(stub, []byte(stubHostScript("exit 0")), 0o755); err != nil {
		t.Fatal(err)
	}
	restore := cli.SetCheckHostsForTest(committed.New(
		func(string) (string, error) { return stub, nil },
		func(string) (string, error) { return "1.0.0-test", nil },
	))
	defer restore()
	runHomeCLI(t, cli.ExitOK, "check", "mini-sys/demo", "--host", "claude-code", "--project", user)
	runHomeCLI(t, cli.ExitOK, "run", "mini-sys/demo", "--host", "claude-code", "--project", user, "--accept-warnings")
}
