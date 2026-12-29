package adapter

import (
	"strconv"
	"strings"
)

const (
	DialectClaudeSettings         = "claude-settings"
	DialectCodexPermissionProfile = "codex-permission-profile"
	DialectCodexSandboxMode       = "codex-sandbox-mode"
	DialectKiroAgentJSONV2        = "kiro-agent-json-v2"
	DialectKiroAgentJSONV3        = "kiro-agent-json-v3"
	DialectAntigravitySettings    = "antigravity-settings"
)

// FormatSpec is one Host writing Agent2Host already knows how to emit.
// Newer formats come first so SelectFormat can prefer them.
type FormatSpec struct {
	ID       string
	Required []string
}

func registeredFormats(hostID string) []FormatSpec {
	switch hostID {
	case HostClaudeCode:
		return []FormatSpec{{
			ID:       DialectClaudeSettings,
			Required: []string{"--agent", "--settings", "--add-dir", "--disallowedTools", "--mcp-config", "--strict-mcp-config"},
		}}
	case HostCodex:
		return []FormatSpec{
			{ID: DialectCodexPermissionProfile, Required: []string{"--ask-for-approval", "--add-dir"}},
			{ID: DialectCodexSandboxMode, Required: []string{"--sandbox", "--add-dir"}},
		}
	case HostKiro:
		return []FormatSpec{
			{ID: DialectKiroAgentJSONV3, Required: []string{"--agent"}},
			{ID: DialectKiroAgentJSONV2, Required: []string{"--agent"}},
		}
	case HostAntigravityCLI:
		return []FormatSpec{{
			ID:       DialectAntigravitySettings,
			Required: []string{"--agent", "--settings", "--add-dir", "--sandbox", "--mode", "--no-server"},
		}}
	default:
		return nil
	}
}

func formatAvailable(hostID, version, help string, spec FormatSpec) bool {
	for _, flag := range spec.Required {
		if !helpHasFlag(help, flag) && !helpHasAlias(help, flag) {
			return false
		}
	}
	switch spec.ID {
	case DialectCodexPermissionProfile:
		// Legacy --sandbox ignores default_permissions. Prefer the profile
		// writing whenever the Host still accepts approval flags.
		return helpHasFlag(help, "--ask-for-approval")
	case DialectCodexSandboxMode:
		return helpHasFlag(help, "--sandbox")
	case DialectKiroAgentJSONV3:
		return kiroPrefersV3(version, help)
	case DialectKiroAgentJSONV2:
		return kiroAcceptsV2(version, help)
	default:
		return true
	}
}

func kiroPrefersV3(version, help string) bool {
	major, _, ok := hostMajorMinor(version)
	if ok && major >= 3 {
		return true
	}
	// 2.x can launch V3 with --v3, but 2.20/2.21 dropped V3-only agent
	// fields. Keep V2 as the selected writing until the Host defaults to V3.
	_ = help
	return false
}

func kiroAcceptsV2(version, help string) bool {
	if !helpHasFlag(help, "--agent") && !strings.Contains(help, "--agent") {
		return false
	}
	major, _, ok := hostMajorMinor(version)
	if ok && major >= 3 {
		return helpHasFlag(help, "--v2")
	}
	return true
}

func availableFormats(hostID, version, help string) []string {
	var out []string
	for _, spec := range registeredFormats(hostID) {
		if formatAvailable(hostID, version, help, spec) {
			out = append(out, spec.ID)
		}
	}
	return out
}

// SelectFormat picks the newest registered writing this Host still accepts.
func SelectFormat(available []string) string {
	if len(available) == 0 {
		return ""
	}
	return available[0]
}

func formatRequiredFlags(hostID, dialect string) []string {
	for _, spec := range registeredFormats(hostID) {
		if spec.ID == dialect {
			return spec.Required
		}
	}
	return requiredFlags(hostID)
}

func hostMajorMinor(version string) (major, minor int, ok bool) {
	v := normalizeHostVersion(version)
	if v == "" || v == "unknown" {
		return 0, 0, false
	}
	v = strings.TrimSuffix(v, "-test")
	parts := strings.Split(v, ".")
	if len(parts) == 0 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	if len(parts) > 1 {
		minor, _ = strconv.Atoi(parts[1])
	}
	return major, minor, true
}

func preferredFormat(hostID string) string {
	formats := registeredFormats(hostID)
	if len(formats) == 0 {
		return ""
	}
	// Test hosts keep the historically verified writing so existing fixtures stay stable.
	switch hostID {
	case HostKiro:
		return DialectKiroAgentJSONV2
	case HostCodex:
		return DialectCodexPermissionProfile
	case HostClaudeCode:
		return DialectClaudeSettings
	case HostAntigravityCLI:
		return DialectAntigravitySettings
	default:
		return formats[0].ID
	}
}
