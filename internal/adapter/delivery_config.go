package adapter

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// This file reads generated Host config back into plain commands, so the
// delivery check looks at what the Host will load and not at loose text.

type deliveredCommand struct {
	command string
	args    []string
	env     []string
	tools   []string
}

func parseConfig(rel string, raw []byte) (map[string]any, error) {
	if strings.HasSuffix(rel, ".md") {
		return parseCardServers(rel, raw)
	}
	if strings.HasSuffix(rel, ".toml") {
		doc, err := ParseTOMLMap(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrDeliveryIncomplete, rel, err)
		}
		return doc, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrDeliveryIncomplete, rel, err)
	}
	return doc, nil
}

// parseCardServers reads the tool servers out of a generated role card, where
// they are one line of JSON, into the shape other Host config has.
func parseCardServers(rel string, raw []byte) (map[string]any, error) {
	servers := map[string]any{}
	for _, line := range frontmatter(string(raw)) {
		value, ok := strings.CutPrefix(line, "mcpServers:")
		if !ok {
			continue
		}
		var list []map[string]any
		if err := json.Unmarshal([]byte(value), &list); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrDeliveryIncomplete, rel, err)
		}
		for _, entry := range list {
			name, _ := entry["name"].(string)
			if _, twice := servers[name]; name == "" || twice {
				return nil, fmt.Errorf("%w: %s lists a tool server without its own name", ErrDeliveryIncomplete, rel)
			}
			servers[name] = entry
		}
	}
	return map[string]any{"mcpServers": servers}, nil
}

// deliveredHooks returns the hook commands per portable event, in Host order.
func deliveredHooks(hostID string, doc map[string]any) map[string][]deliveredCommand {
	out := map[string][]deliveredCommand{}
	add := func(event string, raw any) {
		entry, ok := raw.(map[string]any)
		if !ok || event == "" || entry["type"] != "command" {
			return
		}
		// Only Agent2Host's own checks name a tool. The Kiro check confirms them.
		if _, own := entry["matcher"]; own && hostID == HostKiro && event == HookBeforeToolCall {
			return
		}
		command, _ := entry["command"].(string)
		out[event] = append(out[event], deliveredCommand{command: command, env: mapKeys(entry["env"])})
	}
	grouped := func(event string, groups any) {
		for _, raw := range anyList(groups) {
			group, _ := raw.(map[string]any)
			// Grok's first PreToolUse group blocks extra tools published
			// by a declared MCP server. Its complete matcher and command
			// are verified by Grok's semantic check.
			if hostID == HostGrok && event == HookBeforeToolCall && grokMCPGuard(group) {
				continue
			}
			for _, entry := range anyList(group["hooks"]) {
				add(event, entry)
			}
		}
	}
	native := map[string]string{
		"SessionStart": HookSessionStart, "PreToolUse": HookBeforeToolCall,
		"PostToolUse": HookAfterToolCall, "Stop": HookAgentStop,
	}
	switch hostID {
	case HostClaudeCode, HostCodex, HostGrok:
		hooks, _ := doc["hooks"].(map[string]any)
		for name, event := range native {
			grouped(event, hooks[name])
		}
	case HostAntigravityCLI:
		names := mapKeys(doc)
		sort.Strings(names)
		for _, key := range names {
			if key == AntigravityMessageHook {
				continue // Agent2Host's own. The Antigravity check confirms it.
			}
			named, _ := doc[key].(map[string]any)
			for name, event := range native {
				if event == HookBeforeToolCall || event == HookAfterToolCall {
					grouped(event, named[name])
					continue
				}
				for _, entry := range anyList(named[name]) {
					add(event, entry)
				}
			}
		}
	case HostKiro:
		if list, ok := doc["hooks"].([]any); ok {
			for _, raw := range list {
				item, _ := raw.(map[string]any)
				trigger, _ := item["trigger"].(string)
				add(native[trigger], item["action"])
			}
			break
		}
		hooks, _ := doc["hooks"].(map[string]any)
		for name, event := range map[string]string{
			"agentSpawn": HookSessionStart, "preToolUse": HookBeforeToolCall,
			"postToolUse": HookAfterToolCall, "stop": HookAgentStop,
		} {
			for _, entry := range anyList(hooks[name]) {
				add(event, entry)
			}
		}
	}
	return out
}

func grokMCPGuard(group map[string]any) bool {
	matcher, _ := group["matcher"].(string)
	handlers := anyList(group["hooks"])
	if !strings.HasPrefix(matcher, "^mcp__(?!(?:") || len(handlers) != 1 {
		return false
	}
	handler, _ := handlers[0].(map[string]any)
	return handler["type"] == "command" && handler["command"] == "exit 2" && handler["failClosed"] == true
}

// deliveredServers returns the MCP servers in Host config. Claude keeps its
// tool allow-list in settings.json, so tools stay empty here for that Host.
func deliveredServers(hostID string, doc map[string]any) map[string]deliveredCommand {
	key := "mcpServers"
	if hostID == HostCodex || hostID == HostGrok {
		key = "mcp_servers"
	}
	servers, _ := doc[key].(map[string]any)
	out := map[string]deliveredCommand{}
	for id, raw := range servers {
		entry, _ := raw.(map[string]any)
		if hostID == HostCodex && CodexServerOff(entry) {
			continue
		}
		srv := deliveredCommand{args: stringList(entry["args"]), env: mapKeys(entry["env"])}
		srv.command, _ = entry["command"].(string)
		switch hostID {
		case HostCodex:
			srv.tools = stringList(entry["enabled_tools"])
			srv.env = stringList(entry["env_vars"])
		case HostGrok:
			permissions, _ := TOMLTable(doc, "permission")
			prefix := "MCPTool(" + id + "__"
			for _, rule := range stringList(permissions["allow"]) {
				if name, ok := strings.CutPrefix(rule, prefix); ok && strings.HasSuffix(name, ")") {
					srv.tools = append(srv.tools, strings.TrimSuffix(name, ")"))
				}
			}
		case HostAntigravityCLI:
			srv.tools = stringList(entry["enabledTools"])
		case HostKiro:
			srv.tools = toolsWithPrefix(stringList(doc["tools"]), "@"+id+"/")
		}
		out[id] = srv
	}
	return out
}

func toolsWithPrefix(names []string, prefix string) []string {
	var out []string
	for _, name := range names {
		if tool, ok := strings.CutPrefix(name, prefix); ok {
			out = append(out, tool)
		}
	}
	return out
}

func anyList(v any) []any {
	list, _ := v.([]any)
	return list
}

func stringList(v any) []string {
	var out []string
	for _, item := range anyList(v) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func mapKeys(v any) []string {
	m, _ := v.(map[string]any)
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func uniqueStrings(list []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range list {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
