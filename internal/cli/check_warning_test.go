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
	restore := cli.SetCheckHostsForTest(committed.New(
		stubHostPath,
		func(string) (string, error) { return "9.9.9", nil },
	))
	defer restore()
	out.Reset()
	errb.Reset()
	_ = cli.Main([]string{"a2h", "--home", home, "check", "dev-studio/release-notes", "--host", "claude-code", "--project", t.TempDir()}, &out, &errb)
	text := errb.String()
	if !strings.Contains(text, "9.9.9") {
		t.Fatalf("missing version in warning: %s", text)
	}
	if !strings.Contains(text, "2.1.") {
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
