package kiro

import (
	"encoding/json"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestKiroProjectWritesCarryTheGuard(t *testing.T) {
	for _, shell := range []string{"on_boundary", "never"} {
		for _, writable := range []bool{true, false} {
			write := []string{}
			if writable {
				write = []string{"working_directory"}
			}
			run := &space.ResolvedAgentRun{
				AgentID:     "x",
				Approvals:   &decode.Approvals{ShellExecute: &shell},
				Permissions: &decode.Permissions{Filesystem: &decode.FilesystemPermissions{Write: &write}},
			}
			raw, _ := kiroAgentDoc(run, compatibility.Report{}, "")
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			if adapter.StringSetContains(stringSliceField(doc, "allowedTools"), "write") {
				t.Errorf("%s: write must not be allowed for every path", shell)
			}
			if err := reconcileKiroToolsSettings(run, doc); err != nil {
				t.Fatalf("%s writable=%v: %v", shell, writable, err)
			}
			_, hasHooks := doc["hooks"]
			settings := doc["toolsSettings"].(map[string]any)["write"].(map[string]any)
			if _, allowed := settings["allowedPaths"]; allowed != writable || hasHooks != writable {
				t.Errorf("%s writable=%v: write %v, guard %v", shell, writable, settings, hasHooks)
			}
			delete(doc, "hooks")
			if err := reconcileKiroToolsSettings(run, doc); (err != nil) != writable {
				t.Errorf("%s writable=%v without guard: %v", shell, writable, err)
			}
		}
	}
}
