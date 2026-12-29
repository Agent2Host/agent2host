package runtime

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

func TestInvalidateSystemKeepsRecordWhenRunDeleteFailsThenRetrySucceeds(t *testing.T) {
	home := t.TempDir()
	sys := "dev-studio"
	runID := "delfail-run-0001"
	root := filepath.Join(home, "runs", runID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("keep-until-retry\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "records"), 0o700); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(Record{RunID: runID, SystemID: sys, AgentID: "release-notes"})
	if err := os.WriteFile(recordPath(home, runID), body, 0o600); err != nil {
		t.Fatal(err)
	}
	otherID := "other-sys-run-0001"
	otherRoot := filepath.Join(home, "runs", otherID)
	if err := os.MkdirAll(otherRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	otherBody, _ := json.Marshal(Record{RunID: otherID, SystemID: "ops-desk", AgentID: "runbook-writer"})
	if err := os.WriteFile(recordPath(home, otherID), otherBody, 0o600); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(home, "runs", "unknown-run")
	if err := os.MkdirAll(unknown, 0o700); err != nil {
		t.Fatal(err)
	}
	liveID := "live-run-id-0002"
	liveRoot := filepath.Join(home, "runs", liveID)
	if err := os.MkdirAll(liveRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(liveRoot, "live.lock"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	liveBody, _ := json.Marshal(Record{RunID: liveID, SystemID: sys, AgentID: "release-notes"})
	if err := os.WriteFile(recordPath(home, liveID), liveBody, 0o600); err != nil {
		t.Fatal(err)
	}

	runs := filepath.Join(home, "runs")
	if err := os.Chmod(runs, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(runs, 0o700) })

	if err := InvalidateSystem(home, sys); err == nil {
		t.Fatal("InvalidateSystem must return the run-directory delete failure")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("failed delete must leave the run directory")
	}
	if _, err := os.Stat(recordPath(home, runID)); err != nil {
		t.Fatal("failed delete must keep the matching record")
	}
	if _, err := os.Stat(liveRoot); err != nil {
		t.Fatal("live run dir must stay")
	}
	if _, err := os.Stat(recordPath(home, liveID)); err != nil {
		t.Fatal("live run record must stay")
	}
	if _, err := os.Stat(unknown); err != nil {
		t.Fatal("unknown run dir must stay")
	}
	if _, err := os.Stat(otherRoot); err != nil {
		t.Fatal("other system run dir must stay")
	}
	if _, err := os.Stat(recordPath(home, otherID)); err != nil {
		t.Fatal("other system record must stay")
	}

	if err := os.Chmod(runs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := InvalidateSystem(home, sys); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); err == nil {
		t.Fatal("retry must remove the inactive run directory")
	}
	if _, err := os.Stat(recordPath(home, runID)); err == nil {
		t.Fatal("retry must remove the matching record only after the directory is gone")
	}
	if _, err := os.Stat(liveRoot); err != nil {
		t.Fatal("live run dir must stay after retry")
	}
	if _, err := os.Stat(otherRoot); err != nil {
		t.Fatal("other system run dir must stay after retry")
	}
}

func TestExpandJSONHookCommandWithSpecialWorkspacePath(t *testing.T) {
	base := t.TempDir()
	workspace := filepath.Join(base, `ws 'quote' "dq" \slash dir`)
	scriptDir := filepath.Join(workspace, "hooks")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(scriptDir, "record-args.sh")
	outFile := filepath.Join(t.TempDir(), "argv.json")
	scriptBody := "#!/bin/sh\nprintf '%s\\n' \"$0\" \"$1\" \"$2\" > \"" + outFile + "\"\n"
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}

	p := Prepared{
		Workspace:   workspace,
		Private:     filepath.Join(base, "priv"),
		Home:        filepath.Join(base, "home"),
		AuthProfile: filepath.Join(base, "auth"),
		WorkingDir:  filepath.Join(base, "work"),
		UserHome:    filepath.Join(base, "user"),
	}
	argv := []string{adapter.WorkspaceToken + "/hooks/record-args.sh", "arg with space", `quote"and\slash`}
	jsonBody, err := json.Marshal(map[string]string{"command": adapter.ShellJoin(argv)})
	if err != nil {
		t.Fatal(err)
	}
	got := expandFilePaths(p, jsonBody, false)
	var doc map[string]string
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatalf("expanded JSON must stay valid: %v\n%s", err, got)
	}
	wantCmd := adapter.ShellJoin([]string{script, "arg with space", `quote"and\slash`})
	if doc["command"] != wantCmd {
		t.Fatalf("expanded command %q want %q", doc["command"], wantCmd)
	}
	if !strings.Contains(p.Workspace, `'`) || !strings.Contains(p.Workspace, " ") || !strings.Contains(p.Workspace, `"`) || !strings.Contains(p.Workspace, `\`) {
		t.Fatal("workspace fixture must contain single quote, space, double quote, and backslash")
	}

	cmd := exec.Command("/bin/sh", "-c", doc["command"])
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("expanded hook command failed: %v\n%s\ncommand=%s", err, out, doc["command"])
	}
	recorded, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(recorded), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("script argv lines %q", recorded)
	}
	if lines[0] != script {
		t.Fatalf("script path %q want %q", lines[0], script)
	}
	if lines[1] != "arg with space" || lines[2] != `quote"and\slash` {
		t.Fatalf("script args %q", lines[1:])
	}

	p.Private = `/tmp/priv'quote`
	shell := []byte(`command = "` + adapter.ShellJoin([]string{adapter.PrivateToken + "/hook.sh", "arg with space"}) + `"` + "\n")
	expanded := expandFilePaths(p, shell, true)
	docTOML, err := adapter.ParseTOMLMap(expanded)
	if err != nil {
		t.Fatalf("expanded TOML must stay valid: %v\n%s", err, expanded)
	}
	tomlCmd, _ := docTOML["command"].(string)
	if !strings.Contains(tomlCmd, `'\''`) {
		t.Fatalf("TOML hook command must keep shell escaping: %q", tomlCmd)
	}

	p.Workspace = `/tmp/has-$A2H_PRIVATE-token`
	p.Private = `/tmp/private-real`
	again := string(expandFilePaths(p, []byte(adapter.WorkspaceToken+"/file"), false))
	if again != p.Workspace+"/file" {
		t.Fatalf("token values must not be expanded twice: %q", again)
	}

	p.Workspace = `/tmp/work space`
	mid := expandLaunchArgs(p, []string{"--config=prefix-" + adapter.WorkspaceToken + "/hooks/mid.py-suffix"})
	if len(mid) != 1 || mid[0] != "--config=prefix-/tmp/work space/hooks/mid.py-suffix" {
		t.Fatalf("token in the middle of an argument must expand: %q", mid)
	}
}
