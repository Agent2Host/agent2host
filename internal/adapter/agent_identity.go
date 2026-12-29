package adapter

import (
	"strings"

	"github.com/agent2host/agent2host/internal/space"
)

// namedAgentInstructionPrefix states which Agent the user started. It must read
// as plain setup text: telling a Host to deny its own identity makes Kiro treat
// the whole SOP as a prompt injection and refuse the task.
func namedAgentInstructionPrefix(run *space.ResolvedAgentRun) string {
	if run == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("The user started this session as the \"")
	b.WriteString(run.AgentID)
	b.WriteString("\" agent. If asked which agent this is, answer \"")
	b.WriteString(run.AgentID)
	b.WriteString("\".\n")
	if run.Description != "" {
		b.WriteString("Role: ")
		b.WriteString(run.Description)
		b.WriteByte('\n')
	}
	b.WriteString("Use the available file, shell, and MCP tools when the user's request needs them.\n\n")
	return b.String()
}

func WrapNamedAgentSOP(run *space.ResolvedAgentRun, sop []byte) []byte {
	prefix := namedAgentInstructionPrefix(run)
	if len(sop) == 0 {
		return []byte(prefix)
	}
	var b strings.Builder
	b.WriteString(prefix)
	b.Write(sop)
	if sop[len(sop)-1] != '\n' {
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// WrapSOP keeps each snapshot interval aligned when adding the identity text.
func (f *ProjectionFile) WrapSOP(run *space.ResolvedAgentRun) {
	n := len(namedAgentInstructionPrefix(run))
	f.Content = WrapNamedAgentSOP(run, f.Content)
	for i := range f.Verbatim {
		f.Verbatim[i].Start += n
		f.Verbatim[i].End += n
	}
}
