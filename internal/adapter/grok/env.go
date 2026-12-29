package grok

import (
	"bytes"

	"github.com/agent2host/agent2host/internal/adapter"
)

func envAssignment(name string) string {
	return "env." + adapter.QuoteTOMLString(name) + " = " + adapter.QuoteTOMLString(adapter.HostEnvInterpolation(name)) + "\n"
}

// DropOmittedMCPEnvVars operates only on generated requirements.toml.
// Grok 2.0.25 passes an unresolved ${NAME} literally to the MCP process.
// Each generated binding occupies one complete line. Keep every other byte,
// including command arguments, unchanged. Never write the resolved values.
func DropOmittedMCPEnvVars(policy []byte, omitted []string) []byte {
	if len(omitted) == 0 {
		return policy
	}
	drop := make(map[string]bool, len(omitted))
	for _, name := range omitted {
		drop[envAssignment(name)] = true
	}
	var out bytes.Buffer
	inServer := false
	for _, line := range bytes.SplitAfter(policy, []byte("\n")) {
		if len(line) > 0 && line[0] == '[' {
			inServer = bytes.HasPrefix(line, []byte(`[mcp_servers."`))
		}
		if !inServer || !drop[string(line)] {
			out.Write(line)
		}
	}
	return out.Bytes()
}
