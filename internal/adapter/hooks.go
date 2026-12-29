package adapter

import (
	"fmt"

	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

// Portable hook events, as they appear in a report ref.
const (
	HookSessionStart   = "/hooks/session_start"
	HookBeforeToolCall = "/hooks/before_tool_call"
	HookAfterToolCall  = "/hooks/after_tool_call"
	HookAgentStop      = "/hooks/agent_stop"
)

// HookBinding is one hook this run delivers, in Source order.
type HookBinding struct {
	Ref   string
	Event string
	// Command is the shell command string written into Host config. Paths
	// still carry WorkspaceToken.
	Command string
	EnvVars []string
	Files   []string
}

// IncludedHookBindings lists every hook the report includes. Adapters write
// Host config from this list and the delivery check reads the config back
// against it, so both sides agree on which hooks and commands are expected.
func IncludedHookBindings(hostID string, run *space.ResolvedAgentRun, report compatibility.Report) []HookBinding {
	if run == nil || run.Hooks == nil {
		return nil
	}
	keep := IncludedHooks(report)
	evalHooks := len(report.Capabilities.Hooks.Items) > 0
	var out []HookBinding
	for _, group := range []struct {
		event   string
		entries *[]decode.HookEntry
	}{
		{HookSessionStart, run.Hooks.SessionStart},
		{HookBeforeToolCall, run.Hooks.BeforeToolCall},
		{HookAfterToolCall, run.Hooks.AfterToolCall},
		{HookAgentStop, run.Hooks.AgentStop},
	} {
		if group.entries == nil {
			continue
		}
		for i, h := range *group.entries {
			ref := fmt.Sprintf("%s/%d", group.event, i)
			if evalHooks && !keep[ref] {
				continue
			}
			files := DerefFiles(h.Files)
			cmd, args := BindWorkspaceArgv(h.Command, DerefArgs(h.Args), PackedFilesFromMCP(files))
			b := HookBinding{
				Ref:     ref,
				Event:   group.event,
				Command: hookCommand(hostID, group.event, append([]string{cmd}, args...)),
				Files:   files,
			}
			if h.Environment != nil {
				for _, e := range *h.Environment {
					b.EnvVars = append(b.EnvVars, e.ValueFrom.Environment)
				}
			}
			out = append(out, b)
		}
	}
	return out
}

// HookFiles projects the packed files of each binding. Hooks may share a file;
// CoalesceProjectionFiles merges the copies.
func HookFiles(run *space.ResolvedAgentRun, bindings []HookBinding) []ProjectionFile {
	var out []ProjectionFile
	for _, b := range bindings {
		for _, f := range b.Files {
			out = append(out, File(f, run, f, nil))
		}
	}
	return out
}

// antigravityDenyBridge turns exit status 2 into the deny answer Antigravity
// CLI understands. Claude Code and Kiro block a tool call on exit 2, but
// Antigravity CLI treats every non-zero exit as a broken hook and runs the
// tool. Any other result, including the hook's own JSON, passes through.
const antigravityDenyBridge = `out=$("$@"); rc=$?; ` +
	`if [ "$rc" -eq 2 ]; then printf "%s\n" "{\"decision\":\"deny\",\"reason\":\"Blocked by the Agent before_tool_call hook.\"}"; exit 0; fi; ` +
	`printf "%s" "$out"; exit "$rc"`

func hookCommand(hostID, event string, argv []string) string {
	if hostID == HostAntigravityCLI && event == HookBeforeToolCall {
		argv = append([]string{"/bin/sh", "-c", antigravityDenyBridge, "a2h-before-tool"}, argv...)
	}
	return ShellJoin(argv)
}
