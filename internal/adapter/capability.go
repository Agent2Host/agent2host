package adapter

import (
	"os/exec"
	"sort"
	"strings"
)

// HelpFunc reads Host help text from an executable. Tests inject a fake.
type HelpFunc func(exe string) (string, error)

// CapabilitySnapshot is what this installed Host can still do.
// Version is recorded separately; admission uses these facts.
type CapabilitySnapshot struct {
	Discovered bool
	Assumed    bool
	Dialect    string
	Available  []string
	Flags      []string
	Missing    []string
	HelpDigest string
}

func (s CapabilitySnapshot) Satisfied() bool {
	return s.Discovered && len(s.Missing) == 0 && s.Dialect != ""
}

func (s CapabilitySnapshot) Digest() string {
	parts := []string{s.Dialect, strings.Join(s.Available, ","), strings.Join(s.Flags, ","), strings.Join(s.Missing, ","), s.HelpDigest}
	if s.Assumed {
		parts = append(parts, "assumed")
	}
	if s.Discovered {
		parts = append(parts, "discovered")
	}
	return strings.Join(parts, "|")
}

func DiscoverCapabilities(hostID, exe, version string, help HelpFunc) CapabilitySnapshot {
	if isTestHostVersion(version) {
		return assumedCapabilities(hostID)
	}
	if help == nil && hostID == HostGrok {
		help = grokHelp
	}
	if help == nil {
		help = defaultHelp
	}
	text, err := help(exe)
	if err != nil || strings.TrimSpace(text) == "" {
		return CapabilitySnapshot{
			Discovered: false,
			Missing:    requiredCapabilityIDs(hostID),
		}
	}
	return snapshotFromHelp(hostID, version, text)
}

func assumedCapabilities(hostID string) CapabilitySnapshot {
	dialect := preferredFormat(hostID)
	spec, _ := formatSpec(hostID, dialect)
	return CapabilitySnapshot{
		Discovered: true,
		Assumed:    true,
		Dialect:    dialect,
		Available:  []string{dialect},
		Flags:      append(append([]string{}, spec.Required...), spec.Optional...),
	}
}

func snapshotFromHelp(hostID, version, help string) CapabilitySnapshot {
	available := availableFormats(hostID, version, help)
	dialect := SelectFormat(available)
	flags := formatRequiredFlags(hostID, dialect)
	if dialect == "" {
		flags = requiredFlags(hostID)
	}
	var missing []string
	for _, flag := range flags {
		if !helpHasFlag(help, flag) && !helpHasAlias(help, flag) {
			missing = append(missing, "flag:"+flag)
		}
	}
	if dialect == "" {
		missing = append(missing, "dialect:unsupported-format")
	}
	sort.Strings(missing)
	spec, _ := formatSpec(hostID, dialect)
	return CapabilitySnapshot{
		Discovered: true,
		Dialect:    dialect,
		Available:  available,
		Flags:      append(flagsPresent(help, flags), flagsPresent(help, spec.Optional)...),
		Missing:    missing,
		HelpDigest: Fingerprint(help),
	}
}

func flagsPresent(help string, flags []string) []string {
	var out []string
	for _, flag := range flags {
		if helpHasFlag(help, flag) || helpHasAlias(help, flag) {
			out = append(out, flag)
		}
	}
	return out
}

func requiredCapabilityIDs(hostID string) []string {
	var out []string
	for _, flag := range requiredFlags(hostID) {
		out = append(out, "flag:"+flag)
	}
	if d := preferredFormat(hostID); d != "" {
		out = append(out, "dialect:"+d)
	}
	return out
}

func requiredFlags(hostID string) []string {
	switch hostID {
	case HostClaudeCode:
		return []string{"--agent", "--settings", "--add-dir", "--disallowedTools", "--mcp-config", "--strict-mcp-config"}
	case HostCodex:
		return []string{"--ask-for-approval", "--add-dir"}
	case HostKiro:
		return []string{"--agent"}
	case HostGrok:
		return []string{"--sandbox", "--permission-mode", "--no-memory", "--trust", "--no-leader", "--no-subagents", "--disallowed-tools", "--disable-web-search"}
	case HostAntigravityCLI:
		return []string{"--agent", "--settings", "--add-dir", "--sandbox", "--mode", "--no-server"}
	default:
		return nil
	}
}

func helpHasAlias(help, flag string) bool {
	switch flag {
	case "--allowedTools":
		return helpHasFlag(help, "--allowed-tools")
	case "--disallowedTools":
		return helpHasFlag(help, "--disallowed-tools")
	default:
		return false
	}
}

func helpHasFlag(help, flag string) bool {
	if flag == "" {
		return false
	}
	for _, line := range strings.Split(help, "\n") {
		if flagTokenPresent(line, flag) {
			return true
		}
	}
	return flagTokenPresent(help, flag)
}

func flagTokenPresent(text, flag string) bool {
	start := 0
	for {
		i := strings.Index(text[start:], flag)
		if i < 0 {
			return false
		}
		i += start
		beforeOK := i == 0 || !isFlagChar(rune(text[i-1]))
		after := i + len(flag)
		afterOK := after == len(text) || !isFlagChar(rune(text[after]))
		if beforeOK && afterOK {
			return true
		}
		start = i + len(flag)
	}
}

func isFlagChar(r rune) bool {
	return r == '-' || r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
}

func isTestHostVersion(version string) bool {
	return strings.HasSuffix(normalizeHostVersion(version), "-test")
}

func defaultHelp(exe string) (string, error) {
	var b strings.Builder
	for _, args := range [][]string{{"--help"}, {"--help-all"}, {"chat", "--help"}} {
		text, err := runHelp(exe, args...)
		if err != nil && text == "" {
			continue
		}
		if text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(text)
		}
	}
	if b.Len() == 0 {
		return "", exec.ErrNotFound
	}
	return b.String(), nil
}

func runHelp(exe string, args ...string) (string, error) {
	res := runBounded(boundedCommand{Exe: exe, Args: args, Env: checkProcessEnv()})
	text := strings.TrimSpace(res.Stdout + "\n" + res.Stderr)
	if text != "" {
		return text, nil
	}
	return "", res.Err
}
