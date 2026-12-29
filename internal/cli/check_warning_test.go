package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/cli"
)

func TestCLICheckUnverifiedVersionWarningHasReason(t *testing.T) {
	src := officialSystem(t, "dev-studio")
	home := t.TempDir()
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatalf("register %s", errb.String())
	}
	restore := cli.SetCheckHostsForTest(startupFixture(t, "codex", "codex-cli 9.9.9").Registry)
	defer restore()
	out.Reset()
	errb.Reset()
	if code := cli.Main([]string{"a2h", "--home", home, "check", "dev-studio/release-notes", "--host", "codex", "--project", t.TempDir()}, &out, &errb); code != cli.ExitOK {
		t.Fatalf("check exit %d, %s", code, errb.String())
	}
	text := errb.String()
	if !strings.Contains(text, "9.9.9") {
		t.Fatalf("missing version in warning: %s", text)
	}
	if !strings.Contains(text, "0.180.") {
		t.Fatalf("unverified version warning must name the verified family: %s", text)
	}
}

func TestCLICheckDoesNotNeedSecondProbeForWarning(t *testing.T) {
	src := officialSystem(t, "dev-studio")
	home := t.TempDir()
	var out, errb bytes.Buffer
	if cli.Main([]string{"a2h", "--home", home, "register", src}, &out, &errb) != 0 {
		t.Fatalf("register %s", errb.String())
	}
	var probes int
	restore := cli.SetCheckHostsForTest(committed.New(
		stubHostPath,
		func(string) (string, error) {
			probes++
			return "1.0.0-test", nil
		},
	))
	defer restore()
	out.Reset()
	errb.Reset()
	code := cli.Main([]string{"a2h", "--home", home, "check", "dev-studio/release-notes", "--host", "claude-code", "--project", t.TempDir()}, &out, &errb)
	if code != 0 {
		t.Fatalf("check exit %d stderr=%s", code, errb.String())
	}
	if probes != 1 {
		t.Fatalf("check probed host %d times, want 1", probes)
	}
}

func TestCheckConciseAndVerbose(t *testing.T) {
	home, restore := registerOfficialCLI(t, "dev-studio")
	defer restore()
	reset := cli.SetCheckHostsForTest(startupFixture(t, "codex", "codex-cli 0.180.0").Registry)
	defer reset()
	project := t.TempDir()
	for _, verbose := range []bool{false, true} {
		var out, errb bytes.Buffer
		args := []string{"a2h", "--home", home, "check", "dev-studio/release-notes", "--host", "codex", "--project", project}
		if verbose {
			args = append(args, "--verbose")
		}
		if code := cli.Main(args, &out, &errb); code != 0 {
			t.Fatalf("code %d %s %s", code, out.String(), errb.String())
		}
		text := out.String() + errb.String()
		for _, want := range []string{"Ready to run dev-studio/release-notes in Codex", project} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q: %s", want, text)
			}
		}
		for _, detail := range []string{"allowed_with_warnings", "primary_mapped", "mapped_activation", "Planned files", "0.180.0"} {
			if strings.Contains(text, detail) != verbose {
				t.Fatalf("verbose=%v %q: %s", verbose, detail, text)
			}
		}
		if strings.Contains(text, "[y/N]") || strings.Contains(text, "insufficient_evidence") {
			t.Fatalf("unexpected warning %s", text)
		}
	}
	assertNoRunDirs(t, home)
}
