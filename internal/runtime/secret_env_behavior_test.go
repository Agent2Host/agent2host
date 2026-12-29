package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

func TestExecuteSecretEnvCannotOverrideLaunchKeys(t *testing.T) {
	home := t.TempDir()
	userHome := t.TempDir()
	p, err := Prepare(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(t.TempDir(), "env.txt")
	stub := filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nenv > \""+dump+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := sampleReport()
	r.Host.ID = adapter.HostCodex
	auth := mustAuth(r, adapter.Plans{
		Projection: adapter.NativeProjectionPlan{HostID: adapter.HostCodex},
		Launch: adapter.LaunchPlan{
			Executable: stub,
			Env: map[string]string{
				"HOME":       adapter.PrivateToken + "/codex-user-home",
				"CODEX_HOME": adapter.UserHomeToken + "/.codex",
			},
			Secrets: []adapter.SecretRef{
				{Name: "HOME", Consumer: "/environment", Required: true, DeliverProcessEnv: true},
				{Name: "PATH", Consumer: "/environment", Required: true, DeliverProcessEnv: true},
				{Name: "CODEX_HOME", Consumer: "/environment", Required: true, DeliverProcessEnv: true},
				{Name: "KIRO_HOME", Consumer: "/environment", Required: true, DeliverProcessEnv: true},
				{Name: "CLAUDE_CONFIG_DIR", Consumer: "/environment", Required: true, DeliverProcessEnv: true},
			},
		},
	})
	if _, err := Execute(p, auth, r, ExecOpts{Getenv: func(k string) string {
		switch k {
		case "PATH":
			return "/bin:/usr/bin"
		case "HOME":
			return userHome
		case "CODEX_HOME":
			return "stolen-codex-home"
		case "KIRO_HOME":
			return "stolen-kiro-home"
		case "CLAUDE_CONFIG_DIR":
			return "stolen-claude-config"
		default:
			return ""
		}
	}}); err == nil {
		t.Fatal("required secrets that collide with protected launch keys must not be silently ignored")
	}

	p, err = Prepare(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	auth = mustAuth(r, adapter.Plans{
		Projection: adapter.NativeProjectionPlan{HostID: adapter.HostCodex},
		Launch: adapter.LaunchPlan{
			Executable: stub,
			Env: map[string]string{
				"HOME":       adapter.PrivateToken + "/codex-user-home",
				"CODEX_HOME": adapter.UserHomeToken + "/.codex",
			},
			Secrets: []adapter.SecretRef{
				{Name: "SAFE_AGENT_TOKEN", Consumer: "/environment", Required: true, DeliverProcessEnv: true},
			},
		},
	})
	if _, err := Execute(p, auth, r, ExecOpts{Getenv: func(k string) string {
		switch k {
		case "PATH":
			return "/bin:/usr/bin"
		case "HOME":
			return userHome
		case "SAFE_AGENT_TOKEN":
			return "ok-token-value"
		default:
			return ""
		}
	}}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, line := range strings.Split(string(body), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		got[k] = append(got[k], v)
	}
	wantHome := filepath.Join(p.Private, "codex-user-home")
	if len(got["HOME"]) != 1 || got["HOME"][0] != wantHome {
		t.Fatalf("child HOME=%v want [%s]", got["HOME"], wantHome)
	}
	if len(got["PATH"]) != 1 || got["PATH"][0] != "/bin:/usr/bin" {
		t.Fatalf("child PATH=%v", got["PATH"])
	}
	wantCodex := filepath.Join(userHome, ".codex")
	if len(got["CODEX_HOME"]) != 1 || got["CODEX_HOME"][0] != wantCodex {
		t.Fatalf("child CODEX_HOME=%v want [%s]", got["CODEX_HOME"], wantCodex)
	}
	if len(got["KIRO_HOME"]) != 0 {
		t.Fatalf("secret must not inject KIRO_HOME: %v", got["KIRO_HOME"])
	}
	if len(got["CLAUDE_CONFIG_DIR"]) != 0 {
		t.Fatalf("secret must not inject CLAUDE_CONFIG_DIR: %v", got["CLAUDE_CONFIG_DIR"])
	}
	if len(got["SAFE_AGENT_TOKEN"]) != 1 || got["SAFE_AGENT_TOKEN"][0] != "ok-token-value" {
		t.Fatalf("allowed secret missing from child env")
	}
}

func TestExpandJSONAndShellPathsStayValid(t *testing.T) {
	p := Prepared{
		Workspace:   `/tmp/ws"quote\slash`,
		Private:     `/tmp/priv'quote`,
		Home:        `/tmp/home`,
		AuthProfile: `/tmp/auth`,
		WorkingDir:  `/tmp/work`,
		UserHome:    `/tmp/user`,
	}
	jsonBody := []byte(`{"command":"` + adapter.ShellQuote(adapter.WorkspaceToken+"/hooks/before-tool.py") + `","cwd":"` + adapter.PrivateToken + `"}`)
	got := expandFilePaths(p, jsonBody, false)
	var doc map[string]string
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatalf("expanded JSON must stay valid: %v\n%s", err, got)
	}
	if doc["cwd"] != p.Private {
		t.Fatalf("JSON cwd %q want %q", doc["cwd"], p.Private)
	}
	if !strings.Contains(doc["command"], p.Workspace) {
		t.Fatalf("JSON command missing expanded workspace: %q", doc["command"])
	}
	if strings.Contains(p.Workspace, `"`) && strings.Contains(string(got), p.Workspace) && !strings.Contains(string(got), `\"`) {
		t.Fatalf("JSON expansion must escape workspace quotes:\n%s", got)
	}

	shell := []byte(`command = "` + adapter.ShellQuote(adapter.PrivateToken+"/hook.sh") + `"` + "\n")
	expanded := expandFilePaths(p, shell, true)
	docTOML, err := adapter.ParseTOMLMap(expanded)
	if err != nil {
		t.Fatalf("expanded TOML must stay valid: %v\n%s", err, expanded)
	}
	cmd, _ := docTOML["command"].(string)
	escapedPrivate := strings.ReplaceAll(p.Private, "'", `'\''`)
	if !strings.Contains(cmd, escapedPrivate) {
		t.Fatalf("TOML command missing shell-escaped private path: %q", cmd)
	}
	if strings.Contains(p.Private, `'`) && !strings.Contains(cmd, `'\''`) {
		t.Fatalf("single-quoted hook path must escape embedded quotes: %q", cmd)
	}

	// A workspace path that itself contains another token must not be rewritten again.
	p.Workspace = `/tmp/has-$A2H_PRIVATE-token`
	p.Private = `/tmp/private-real`
	again := string(expandFilePaths(p, []byte(adapter.WorkspaceToken+"/file"), false))
	if again != p.Workspace+"/file" {
		t.Fatalf("token values must not be expanded twice: %q", again)
	}
}

func TestEmptyHomeDoesNotBecomeRootCodexHome(t *testing.T) {
	p := Prepared{UserHome: ""}
	got := expandTokens(p, adapter.UserHomeToken+"/.codex")
	if got == "/.codex" || strings.HasPrefix(got, "/.codex") {
		t.Fatalf("empty HOME must not expand to /.codex, got %q", got)
	}
	env := expandLaunchEnv(p, map[string]string{"CODEX_HOME": adapter.UserHomeToken + "/.codex"})
	for _, kv := range env {
		if kv == "CODEX_HOME=/.codex" {
			t.Fatal("empty HOME produced CODEX_HOME=/.codex")
		}
	}
}

func TestExecuteEmptyHomeRefusesCodexRootFallback(t *testing.T) {
	home := t.TempDir()
	p, err := Prepare(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(t.TempDir(), "env.txt")
	stub := filepath.Join(t.TempDir(), "host")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nenv > \""+dump+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := sampleReport()
	r.Host.ID = adapter.HostCodex
	auth := mustAuth(r, adapter.Plans{
		Projection: adapter.NativeProjectionPlan{HostID: adapter.HostCodex},
		Launch: adapter.LaunchPlan{
			Executable: stub,
			Env: map[string]string{
				"HOME":       adapter.PrivateToken + "/codex-user-home",
				"CODEX_HOME": adapter.UserHomeToken + "/.codex",
			},
		},
	})
	_, err = Execute(p, auth, r, ExecOpts{Getenv: func(k string) string {
		if k == "PATH" {
			return "/bin:/usr/bin"
		}
		return ""
	}})
	if err == nil {
		body, _ := os.ReadFile(dump)
		t.Fatalf("empty HOME must refuse Codex launch, child env:\n%s", body)
	}
}

func TestInvalidateSystemUsesRecordsDirAndKeepsUnknownLiveDirs(t *testing.T) {
	home := t.TempDir()
	sys := "dev-studio"
	runID := "abc123deadbeef00"
	if err := os.MkdirAll(filepath.Join(home, "records"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "runs", runID), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := Record{RunID: runID, SystemID: sys, AgentID: "release-notes"}
	body, _ := json.Marshal(rec)
	if err := os.WriteFile(recordPath(home, runID), body, 0o600); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(home, "runs", "unknown-run")
	if err := os.MkdirAll(unknown, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unknown, "note.txt"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	liveID := "live-run-id-0001"
	liveRoot := filepath.Join(home, "runs", liveID)
	if err := os.MkdirAll(liveRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(liveRoot, "live.lock"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	liveRec := Record{RunID: liveID, SystemID: sys, AgentID: "release-notes"}
	liveBody, _ := json.Marshal(liveRec)
	if err := os.WriteFile(recordPath(home, liveID), liveBody, 0o600); err != nil {
		t.Fatal(err)
	}
	orphanID := "orphan-record-0001"
	orphanBody, _ := json.Marshal(Record{RunID: orphanID, SystemID: sys, AgentID: "release-notes"})
	if err := os.WriteFile(recordPath(home, orphanID), orphanBody, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := InvalidateSystem(home, sys); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "runs", runID)); err == nil {
		t.Fatal("matched inactive run dir must be removed")
	}
	if _, err := os.Stat(recordPath(home, runID)); err == nil {
		t.Fatal("matched record must be removed")
	}
	if _, err := os.Stat(recordPath(home, orphanID)); err == nil {
		t.Fatal("orphan record for this system must be removed")
	}
	if _, err := os.Stat(unknown); err != nil {
		t.Fatal("unknown run dir must stay")
	}
	if _, err := os.Stat(liveRoot); err != nil {
		t.Fatal("live run dir must stay")
	}
	if _, err := os.Stat(recordPath(home, liveID)); err != nil {
		t.Fatal("live run record must stay")
	}
}

func TestCodexSessionHomeKeepsSymlinkedUserSkills(t *testing.T) {
	userHome := t.TempDir()
	realSkill := filepath.Join(t.TempDir(), "user-skill")
	if err := os.MkdirAll(realSkill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realSkill, "SKILL.md"), []byte("user skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skills := filepath.Join(userHome, ".agents", "skills")
	if err := os.MkdirAll(skills, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realSkill, filepath.Join(skills, "user-skill")); err != nil {
		t.Fatal(err)
	}
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.HostID = adapter.HostCodex
	p.UserHome = userHome
	p.SkillIDs = []string{"changelog-draft"}
	if err := os.MkdirAll(p.Private, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := prepareCodexSessionHome(p); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(p.Private, "codex-user-home", ".agents", "skills", "user-skill", "SKILL.md")
	got, err := os.ReadFile(linked)
	if err != nil || string(got) != "user skill\n" {
		t.Fatalf("symlinked user skill must remain visible: %q %v", got, err)
	}
}
