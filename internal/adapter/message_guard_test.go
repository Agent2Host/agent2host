package adapter

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestCheckGuardedMessage(t *testing.T) {
	old := guardedMessageWait
	guardedMessageWait = 300 * time.Millisecond
	t.Cleanup(func() { guardedMessageWait = old })

	const start = `{"conversationId":"child-1","rootConversationId":"main-1"}`
	call := func(to string) string {
		raw, _ := json.Marshal(to)
		return `{"conversationId":"child-1","rootConversationId":"main-1","toolCall":{"name":"send_message","args":{"Recipient":` + string(raw) + `,"Message":"hello"}}}`
	}
	for _, tc := range []struct {
		name, payload string
		allowed       bool
	}{
		{"start", start, true},
		{"to the agent that started it", call("main-1"), true},
		{"to its own subagents", call("@children"), true},
		{"to a subagent that reported before", call("child-2"), true},
		{"to another conversation", call("foreign-1"), false},
		{"to a file outside the list", call("../foreign-1"), false},
		{"to the list itself", call("."), false},
		{"to nobody", call(""), false},
		{"to everybody", call("@all"), false},
		{"without a recipient", `{"conversationId":"child-1","rootConversationId":"main-1","toolCall":{"name":"send_message","args":{}}}`, false},
		{"not JSON", "hello", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			dir := filepath.Join(base, "conversations")
			if err := CheckGuardedMessage(dir, []byte(`{"conversationId":"child-2","rootConversationId":"main-1"}`)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(base, "foreign-1"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := CheckGuardedMessage(dir, []byte(tc.payload)); (err == nil) != tc.allowed {
				t.Fatalf("allowed must be %v, got %v", tc.allowed, err)
			}
		})
	}

	t.Run("to a subagent that is just starting", func(t *testing.T) {
		dir := t.TempDir()
		go func() {
			time.Sleep(60 * time.Millisecond)
			_ = CheckGuardedMessage(dir, []byte(`{"conversationId":"late-1","rootConversationId":"main-1"}`))
		}()
		if err := CheckGuardedMessage(dir, []byte(call("late-1"))); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a list that cannot be written", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if CheckGuardedMessage(file, []byte(call("main-1"))) == nil {
			t.Fatal("a check that cannot work must refuse")
		}
	})
}

// Antigravity CLI makes the call after any answer that is not JSON, so a check
// that fails must still print a refusal.
func TestAntigravityMessageGuardRefusesWhenTheCheckFails(t *testing.T) {
	raw, _ := json.Marshal(AntigravityMessageGuard())
	var entry struct {
		SessionStart []struct{ Type, Command string }
		PreToolUse   []struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	if len(entry.SessionStart) != 1 || len(entry.PreToolUse) != 1 || entry.PreToolUse[0].Matcher != "send_message" || len(entry.PreToolUse[0].Hooks) != 1 {
		t.Fatalf("%s", raw)
	}
	command := entry.PreToolUse[0].Hooks[0].Command
	if entry.SessionStart[0].Command != command || !strings.Contains(command, MessageGuardCommand) {
		t.Fatalf("both events must run the same check: %s", raw)
	}
	exe, _ := os.Executable()
	for name, tc := range map[string]struct{ program, want string }{
		"no program":        {filepath.Join(t.TempDir(), "gone"), "deny"},
		"failing program":   {"/usr/bin/false", "deny"},
		"answering program": {"/bin/echo", "conversations"},
	} {
		cmd := strings.Replace(command, ShellQuote(exe), ShellQuote(tc.program), 1)
		out, err := exec.Command("/bin/sh", "-c", cmd).Output()
		if err != nil || !strings.Contains(string(out), tc.want) {
			t.Errorf("%s: %v %q", name, err, out)
		}
		if tc.want == "deny" && !json.Valid(out) {
			t.Errorf("%s: not JSON: %q", name, out)
		}
	}
}

func TestHasLimits(t *testing.T) {
	project, none := []string{"working_directory"}, []string{}
	for name, tc := range map[string]struct {
		read, write []string
		network     string
		shell       string
		want        bool
	}{
		"may do everything": {project, project, "allow", "on_boundary", false},
		"never asks":        {project, project, "allow", "never", false},
		"asks every time":   {project, project, "allow", "always", true},
		"no network":        {project, project, "deny", "never", true},
		"no writes":         {project, none, "allow", "never", true},
		"no reads":          {none, project, "allow", "never", true},
	} {
		run := &space.ResolvedAgentRun{AgentID: "x", Approvals: &decode.Approvals{ShellExecute: &tc.shell}, Permissions: &decode.Permissions{
			Filesystem: &decode.FilesystemPermissions{Read: &tc.read, Write: &tc.write}, Network: &decode.NetworkPermissions{Default: &tc.network},
		}}
		if got := HasLimits(run); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
