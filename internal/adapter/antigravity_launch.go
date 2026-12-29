package adapter

import (
	"fmt"
	"strings"
)

// AntigravityExpectedMode is the only launch/settings mode Agent2Host emits.
// Read-only runs keep accept-edits; write denial stays in permissions.
const AntigravityExpectedMode = "accept-edits"

// AntigravitySettingsRel is the projected session settings path.
const AntigravitySettingsRel = "host-config/settings.json"

// AntigravityNoForeignTools is the role card line that keeps every tool server
// outside the card out of the session, and out of its subagents.
const AntigravityNoForeignTools = "inheritMcp: false"

// AntigravitySettingsLaunchPath is the session settings file passed to --settings.
func AntigravitySettingsLaunchPath() string {
	return PrivateToken + "/" + AntigravitySettingsRel
}

// AntigravityAgentCardRel is the projected role card path for one Agent.
func AntigravityAgentCardRel(agentID string) string {
	return ".agents/agents/" + agentID + "/agent.md"
}

// IsAntigravityRoleCardRel reports whether rel is an actual Antigravity role
// card. Ordinary files named agent.md under contexts/ or mcp/ are not cards.
func IsAntigravityRoleCardRel(rel string) bool {
	const prefix = ".agents/agents/"
	const suffix = "/agent.md"
	if !strings.HasPrefix(rel, prefix) || !strings.HasSuffix(rel, suffix) {
		return false
	}
	id := strings.TrimSuffix(strings.TrimPrefix(rel, prefix), suffix)
	return id != "" && !strings.Contains(id, "/")
}

// AntigravitySessionAgent is the name of the role for one run. Antigravity CLI
// takes a role with the same name from the project before the session's own, so
// the session's role gets a name that exists only once.
func AntigravitySessionAgent(agentID string) string {
	return agentID + "-" + RunIDToken
}

// AntigravityLaunchArgs is the exact generated Antigravity argv after the executable.
func AntigravityLaunchArgs(agentID string) []string {
	return []string{
		"--agent", AntigravitySessionAgent(agentID),
		"--settings", AntigravitySettingsLaunchPath(),
		"--add-dir", WorkspaceToken,
		"--sandbox",
		"--mode", AntigravityExpectedMode,
		"--no-server",
	}
}

// VerifyAntigravityLaunchArgs rejects any argv that is not exactly the generated
// plan, including extra flags, single-dash aliases, and --flag=value forms.
func VerifyAntigravityLaunchArgs(args []string, wantAgent string) error {
	if strings.TrimSpace(wantAgent) == "" || strings.HasPrefix(wantAgent, "-") {
		return fmt.Errorf("antigravity: --agent must name a role")
	}
	want := AntigravityLaunchArgs(wantAgent)
	if len(args) != len(want) {
		return fmt.Errorf("antigravity: launch args must match the generated plan exactly")
	}
	for i := range want {
		if args[i] != want[i] {
			return fmt.Errorf("antigravity: launch args must match the generated plan exactly")
		}
	}
	return nil
}

// AntigravityLaunchAgentID returns the Agent started by an exact generated launch.
func AntigravityLaunchAgentID(args []string) (string, error) {
	if len(args) < 2 || args[0] != "--agent" || !strings.HasSuffix(args[1], "-"+RunIDToken) {
		return "", fmt.Errorf("antigravity: launch args must match the generated plan exactly")
	}
	agent := strings.TrimSuffix(args[1], "-"+RunIDToken)
	if err := VerifyAntigravityLaunchArgs(args, agent); err != nil {
		return "", err
	}
	return agent, nil
}

// VerifyAntigravityExpectedMode requires the generated accept-edits mode.
// Matching --mode to settings agentMode is not enough if both were changed.
func VerifyAntigravityExpectedMode(mode string) error {
	if mode != AntigravityExpectedMode {
		return fmt.Errorf("antigravity: mode must be %s", AntigravityExpectedMode)
	}
	return nil
}
