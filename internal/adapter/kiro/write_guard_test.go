package kiro

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestKiroGuards(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		read, write, network bool
		shell                string
		want                 []string
	}{
		{"writer", true, true, true, "on_boundary", []string{"fs_write", "delegate"}},
		{"writer that never asks", true, true, true, "never", []string{"fs_write", "delegate"}},
		{"writer without network", true, true, false, "on_boundary", []string{"fs_write", "web_search", "web_fetch", "use_aws", "delegate"}},
		{"reader", true, false, true, "never", []string{"code", "delegate"}},
		{"reader without network that always asks", true, false, false, "always", []string{"code", "web_search", "web_fetch", "use_aws", "subagent", "delegate"}},
		{"no files", false, false, true, "on_boundary", []string{"fs_read", "glob", "grep", "code", "knowledge", "delegate"}},
		{"only new files", false, true, true, "on_boundary", []string{"fs_write", "fs_read", "glob", "grep", "code", "knowledge", "delegate"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read, write, network := []string{}, []string{}, "deny"
			if tc.read {
				read = []string{"working_directory"}
			}
			if tc.write {
				write = []string{"working_directory"}
			}
			if tc.network {
				network = "allow"
			}
			run := &space.ResolvedAgentRun{
				AgentID:   "x",
				Approvals: &decode.Approvals{ShellExecute: &tc.shell},
				Permissions: &decode.Permissions{
					Filesystem: &decode.FilesystemPermissions{Read: &read, Write: &write},
					Network:    &decode.NetworkPermissions{Default: &network},
				},
			}
			raw, _ := kiroAgentDoc(run, compatibility.Report{}, "")
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			// Kiro does not accept null here and would start its default agent.
			if _, list := doc["allowedTools"].([]any); !list {
				t.Errorf("allowedTools must be a list, got %v", doc["allowedTools"])
			}
			if adapter.StringSetContains(stringSliceField(doc, "allowedTools"), "write") {
				t.Error("write must not be allowed for every path")
			}
			settings := doc["toolsSettings"].(map[string]any)
			if _, allowed := settings["write"].(map[string]any)["allowedPaths"]; allowed != tc.write {
				t.Errorf("write settings %v", settings["write"])
			}
			if got := settings["subagent"]; !reflect.DeepEqual(got, map[string]any{"availableAgents": []any{"x"}}) {
				t.Errorf("subagents must be copies of this Agent, got %v", got)
			}
			hooks := doc["hooks"].(map[string]any)
			list := hooks["preToolUse"].([]any)
			var got []string
			for _, entry := range list {
				got = append(got, entry.(map[string]any)["matcher"].(string))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("checks for %v, want %v", got, tc.want)
			}
			if err := reconcileKiroToolsSettings(run, doc); err != nil {
				t.Fatal(err)
			}
			for i := range list {
				hooks["preToolUse"] = slices.Delete(slices.Clone(list), i, i+1)
				if reconcileKiroToolsSettings(run, doc) == nil {
					t.Errorf("the check for %s is missing and nobody noticed", got[i])
				}
				hooks["preToolUse"] = append(slices.Clone(list), list[i])
				if reconcileKiroToolsSettings(run, doc) == nil {
					t.Errorf("the check for %s is there twice and nobody noticed", got[i])
				}
			}
		})
	}
}
