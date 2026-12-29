package adapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent2host/agent2host/internal/source/skilldoc"
)

// ErrLoadCheck is a projected Host config the current binary cannot load.
var ErrLoadCheck = fmt.Errorf("adapter: projected Host config failed load-check")

// LoadCheck verifies the projection against the dialect this Host still speaks.
// Test probes skip native Host commands. check must not write under A2H_HOME.
func LoadCheck(probe ProbeResult, plans Plans) error {
	if !probe.Found {
		return nil
	}
	if err := localLoadCheck(probe, plans); err != nil {
		return err
	}
	if isTestHostVersion(probe.HostVersion) || probe.Capabilities.Assumed {
		return nil
	}
	return nativeLoadCheck(probe, plans)
}

func localLoadCheck(probe ProbeResult, plans Plans) error {
	if err := checkSkillHeaders(plans.Projection); err != nil {
		return err
	}
	switch probe.HostID {
	case HostClaudeCode:
		return checkClaudeProjection(probe, plans)
	case HostCodex:
		return checkCodexProjection(probe, plans)
	case HostKiro:
		return checkKiroProjection(probe, plans)
	case HostGrok:
		return checkGrokProjection(probe, plans)
	case HostAntigravityCLI:
		return checkAntigravityProjection(probe, plans)
	default:
		return nil
	}
}

func checkSkillHeaders(projection NativeProjectionPlan) error {
	layout := projection.Layout
	if layout == nil {
		return nil // CheckProjectedDelivery requires a layout for every real run.
	}
	seen := make(map[string]bool)
	for _, f := range projection.Files {
		id, ok := layout.SkillID(f)
		if !ok {
			continue
		}
		description, included := layout.SkillDescriptions[id]
		if seen[id] || !included {
			return fmt.Errorf("%w: unexpected or duplicate %s", ErrLoadCheck, f.RelPath)
		}
		// Check both the exact generated shape (no extensions or merges) and
		// the string values a YAML reader will actually see.
		if !bytes.HasPrefix(f.Content, skillHeader(id, description)) || !skilldoc.Matches(f.Content, id, description) {
			return fmt.Errorf("%w: %s frontmatter must contain only the Skill ID as name and the description from system.json", ErrLoadCheck, f.RelPath)
		}
		seen[id] = true
	}
	for id := range layout.SkillDescriptions {
		if !seen[id] {
			return fmt.Errorf("%w: missing SKILL.md for %s", ErrLoadCheck, id)
		}
	}
	return nil
}

func checkCardDescription(card []byte) error {
	fields, _ := skilldoc.Split(card)
	d := fields["description"]
	if d.ShortTag() != "!!str" || strings.TrimSpace(d.Value) == "" {
		return fmt.Errorf("%w: role card requires a non-empty description", ErrLoadCheck)
	}
	return nil
}

func checkClaudeProjection(probe ProbeResult, plans Plans) error {
	raw, ok := ProjectionContent(plans.Projection, "host-config/settings.json")
	if !ok {
		return fmt.Errorf("%w: missing Claude settings.json", ErrLoadCheck)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: Claude settings.json: %v", ErrLoadCheck, err)
	}
	if _, ok := doc["permissions"]; !ok {
		return fmt.Errorf("%w: Claude settings.json missing permissions", ErrLoadCheck)
	}
	if probe.Capabilities.Dialect != "" && probe.Capabilities.Dialect != DialectClaudeSettings {
		return fmt.Errorf("%w: Claude selected unknown format %s", ErrLoadCheck, probe.Capabilities.Dialect)
	}
	if !LaunchArgPresent(plans.Launch.Args, "--settings") || !LaunchArgPresent(plans.Launch.Args, "--agent") {
		return fmt.Errorf("%w: Claude launch is missing --settings or --agent", ErrLoadCheck)
	}
	if !LaunchArgPresent(plans.Launch.Args, "--strict-mcp-config") || !LaunchArgPresent(plans.Launch.Args, "--mcp-config") {
		return fmt.Errorf("%w: Claude launch must load only the session's own tool servers", ErrLoadCheck)
	}
	name, _ := LaunchArgValue(plans.Launch.Args, "--agent")
	for _, f := range plans.Projection.Files {
		if f.Class == DestProjection && f.RelPath == ".claude/agents/"+name+".md" {
			return checkCardDescription(f.Content)
		}
	}
	return fmt.Errorf("%w: missing Claude role card", ErrLoadCheck)
}

func checkCodexProjection(probe ProbeResult, plans Plans) error {
	raw, ok := ProjectionContent(plans.Projection, "codex-home/config.toml")
	if !ok {
		return fmt.Errorf("%w: missing Codex config.toml", ErrLoadCheck)
	}
	if _, err := ParseTOMLMap(raw); err != nil {
		return fmt.Errorf("%w: Codex config.toml: %v", ErrLoadCheck, err)
	}
	switch probe.Capabilities.Dialect {
	case DialectCodexSandboxMode:
		if !LaunchArgPresent(plans.Launch.Args, "--sandbox") {
			return fmt.Errorf("%w: Codex launch is missing --sandbox", ErrLoadCheck)
		}
	default:
		if !LaunchArgPresent(plans.Launch.Args, "--ask-for-approval") {
			return fmt.Errorf("%w: Codex launch is missing --ask-for-approval", ErrLoadCheck)
		}
	}
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		return fmt.Errorf("%w: Codex -c overrides: %v", ErrLoadCheck, err)
	}
	verified, err := CodexVerifiedLaunchOverrides(plans.Launch.Args, overrides)
	if err != nil {
		return fmt.Errorf("%w: Codex launch -c overrides do not match projected config", ErrLoadCheck)
	}
	if err := checkCodexFilesystemOverride(raw, verified); err != nil {
		return err
	}
	if err := checkCodexAddDir(raw, plans); err != nil {
		return err
	}
	if plans.Launch.Env["HOME"] != PrivateToken+"/codex-user-home" {
		return fmt.Errorf("%w: Codex launch must set HOME to the per-run session home", ErrLoadCheck)
	}
	if plans.Launch.Env["CODEX_HOME"] != UserHomeToken+"/.codex" {
		return fmt.Errorf("%w: Codex launch must keep the user's Codex home", ErrLoadCheck)
	}
	if plans.Launch.WorkingDirClass != DestWorkingDir {
		return fmt.Errorf("%w: Codex cwd must be the approved working directory", ErrLoadCheck)
	}
	return nil
}

func checkCodexFilesystemOverride(raw []byte, overrides []string) error {
	doc, err := ParseTOMLMap(raw)
	if err != nil {
		return fmt.Errorf("%w: Codex config.toml: %v", ErrLoadCheck, err)
	}
	perms, ok := TOMLTable(doc, "permissions")
	if !ok {
		return nil
	}
	for profileName, profileVal := range perms {
		profile, ok := profileVal.(map[string]any)
		if !ok {
			continue
		}
		fs, ok := TOMLTable(profile, "filesystem")
		if !ok {
			continue
		}
		wantPrefix := "permissions." + profileName + ".filesystem="
		found := ""
		for i := 0; i < len(overrides); i++ {
			if overrides[i] != "-c" || i+1 >= len(overrides) {
				continue
			}
			pair := overrides[i+1]
			i++
			if strings.Contains(pair, `.filesystem."`) {
				return fmt.Errorf("%w: Codex filesystem -c keys must not use quoted dotted paths", ErrLoadCheck)
			}
			if strings.HasPrefix(pair, wantPrefix) {
				found = strings.TrimPrefix(pair, wantPrefix)
			}
		}
		if found == "" {
			return fmt.Errorf("%w: Codex launch is missing permissions.%s.filesystem inline table", ErrLoadCheck, profileName)
		}
		parsed, err := ParseTOMLMap([]byte("filesystem = " + found))
		if err != nil {
			return fmt.Errorf("%w: Codex filesystem -c inline table: %v", ErrLoadCheck, err)
		}
		got, ok := TOMLTable(parsed, "filesystem")
		if !ok {
			return fmt.Errorf("%w: Codex filesystem -c value is not a table", ErrLoadCheck)
		}
		if !tomlTablesEqual(fs, got) {
			return fmt.Errorf("%w: Codex filesystem -c inline table does not match config.toml", ErrLoadCheck)
		}
	}
	return nil
}

func checkCodexAddDir(raw []byte, plans Plans) error {
	doc, err := ParseTOMLMap(raw)
	if err != nil {
		return fmt.Errorf("%w: Codex config.toml: %v", ErrLoadCheck, err)
	}
	writable := true
	if mode, ok := TOMLString(doc, "sandbox_mode"); ok {
		writable = mode != "read-only"
	}
	var fs map[string]any
	if name, ok := TOMLString(doc, "default_permissions"); ok {
		perms, _ := TOMLTable(doc, "permissions")
		profile, _ := TOMLTable(perms, name)
		fs, _ = TOMLTable(profile, "filesystem")
	}
	if fs != nil {
		access, _ := TOMLString(fs, ":workspace_roots")
		writable = access == "write"
	}
	count := 0
	value := ""
	for i, a := range plans.Launch.Args {
		if a == "--add-dir" || a == "-add-dir" || strings.HasPrefix(a, "--add-dir=") || strings.HasPrefix(a, "-add-dir=") {
			count++
			if a == "--add-dir" || a == "-add-dir" {
				if i+1 < len(plans.Launch.Args) {
					value = plans.Launch.Args[i+1]
				}
			} else if _, v, ok := strings.Cut(a, "="); ok {
				value = v
			}
		}
	}
	if !writable {
		if count != 0 {
			return fmt.Errorf("%w: Codex --add-dir is not allowed when write permission is denied", ErrLoadCheck)
		}
		return nil
	}
	if count != 1 || value != WorkingDirToken {
		return fmt.Errorf("%w: writable Codex launch must pass --add-dir %s exactly once", ErrLoadCheck, WorkingDirToken)
	}
	return nil
}

func tomlTablesEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok {
			return false
		}
		am, aMap := av.(map[string]any)
		bm, bMap := bv.(map[string]any)
		if aMap || bMap {
			if !aMap || !bMap || !tomlTablesEqual(am, bm) {
				return false
			}
			continue
		}
		if fmt.Sprint(av) != fmt.Sprint(bv) {
			return false
		}
	}
	return true
}

func kiroAgentCard(plans Plans) []byte {
	for _, f := range plans.Projection.Files {
		if layout := plans.Projection.Layout; layout != nil && (f.Class != DestNativeHome || f.RelPath != layout.HintsRel) {
			continue
		}
		if strings.HasPrefix(f.RelPath, "agents/") && strings.HasSuffix(f.RelPath, ".json") {
			return f.Content
		}
	}
	return nil
}

func checkKiroProjection(probe ProbeResult, plans Plans) error {
	card := kiroAgentCard(plans)
	if len(card) == 0 {
		return fmt.Errorf("%w: missing Kiro agent JSON", ErrLoadCheck)
	}
	var doc map[string]any
	if err := json.Unmarshal(card, &doc); err != nil {
		return fmt.Errorf("%w: Kiro agent JSON: %v", ErrLoadCheck, err)
	}
	if _, ok := doc["name"]; !ok {
		return fmt.Errorf("%w: Kiro agent JSON missing name", ErrLoadCheck)
	}
	if probe.Capabilities.Dialect == DialectKiroAgentJSONV3 {
		if _, ok := doc["permissions"]; !ok {
			return fmt.Errorf("%w: Kiro V3 agent JSON missing permissions", ErrLoadCheck)
		}
	}
	if probe.Capabilities.Dialect == DialectKiroAgentJSONV2 {
		if _, ok := doc["toolsSettings"]; !ok {
			return fmt.Errorf("%w: Kiro V2 agent JSON missing toolsSettings", ErrLoadCheck)
		}
	}
	if !LaunchArgPresent(plans.Launch.Args, "--agent") {
		return fmt.Errorf("%w: Kiro launch is missing --agent", ErrLoadCheck)
	}
	if StringSetContains(probe.Capabilities.Flags, KiroEngineFlag) {
		engine, _ := LaunchArgValue(plans.Launch.Args, KiroEngineFlag)
		dialect := probe.Capabilities.Dialect
		if plans.Launch.Args[0] != "chat" || engine != kiroEngine(dialect, false) && engine != kiroEngine(dialect, true) {
			return fmt.Errorf("%w: Kiro launch must name the engine its files are written for", ErrLoadCheck)
		}
	}
	if plans.Launch.Env["KIRO_HOME"] != PrivateToken+"/kiro-home" {
		return fmt.Errorf("%w: Kiro launch must set KIRO_HOME to the per-run session home", ErrLoadCheck)
	}
	if include, ok := doc["includeMcpJson"].(bool); !ok || include {
		return fmt.Errorf("%w: Kiro agent must set includeMcpJson false so user MCP is not loaded", ErrLoadCheck)
	}
	return nil
}

func checkAntigravityProjection(probe ProbeResult, plans Plans) error {
	raw, err := uniqueAntigravitySettings(plans.Projection)
	if err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: Antigravity settings.json: %v", ErrLoadCheck, err)
	}
	if err := checkAntigravitySettingsDoc(doc); err != nil {
		return err
	}
	if probe.Capabilities.Dialect != "" && probe.Capabilities.Dialect != DialectAntigravitySettings {
		return fmt.Errorf("%w: Antigravity selected unknown format %s", ErrLoadCheck, probe.Capabilities.Dialect)
	}
	agent, err := AntigravityLaunchAgentID(plans.Launch.Args)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrLoadCheck, err)
	}
	if err := VerifyAntigravityExpectedMode(stringField(doc, "agentMode")); err != nil {
		return fmt.Errorf("%w: %v", ErrLoadCheck, err)
	}
	perms, _ := doc["permissions"].(map[string]any)
	deny := stringList(perms["deny"])
	return checkAntigravityRoleCard(plans.Projection, agent, StringSetContains(deny, "read_url(*)"), StringSetContains(deny, "read_file(*)"))
}

func uniqueAntigravitySettings(np NativeProjectionPlan) ([]byte, error) {
	var raw []byte
	count := 0
	for _, f := range np.Files {
		if f.RelPath != AntigravitySettingsRel {
			continue
		}
		count++
		if f.Class != DestHostPrivate {
			return nil, fmt.Errorf("%w: Antigravity settings.json must be host_private", ErrLoadCheck)
		}
		raw = f.Content
	}
	if count != 1 {
		return nil, fmt.Errorf("%w: Antigravity settings.json must appear exactly once", ErrLoadCheck)
	}
	return raw, nil
}

func checkAntigravityRoleCard(np NativeProjectionPlan, agentID string, networkOff, readOff bool) error {
	want := AntigravityAgentCardRel(agentID)
	count := 0
	var card []byte
	for _, f := range np.Files {
		if !IsAntigravityRoleCardRel(f.RelPath) {
			continue
		}
		count++
		if f.RelPath != want {
			return fmt.Errorf("%w: Antigravity role card must be %s", ErrLoadCheck, want)
		}
		if f.Class != DestProjection {
			return fmt.Errorf("%w: Antigravity role card must stay in the workspace projection", ErrLoadCheck)
		}
		card = f.Content
	}
	if count != 1 {
		return fmt.Errorf("%w: Antigravity role card must appear exactly once", ErrLoadCheck)
	}
	if err := checkCardDescription(card); err != nil {
		return err
	}
	head := frontmatter(string(card))
	if name := AntigravitySessionAgent(agentID); !StringSetContains(head, "name: "+name) {
		return fmt.Errorf("%w: Antigravity role card name must be %s", ErrLoadCheck, name)
	}
	if !StringSetContains(head, AntigravityNoForeignTools) {
		return fmt.Errorf("%w: Antigravity role card must set %s so other tool servers are not loaded", ErrLoadCheck, AntigravityNoForeignTools)
	}
	return checkAntigravityCardTools(string(card), networkOff, readOff)
}

func checkAntigravityCardTools(body string, networkOff, readOff bool) error {
	want := antigravityLoadCheckTools()
	if !readOff {
		want = append(want, "generate_image")
	}
	subagents := []string{"invoke_subagent", "send_message", "manage_subagents"}
	if !networkOff {
		want = append(want, "search_web")
	}
	if !networkOff && !readOff {
		subagents = append(subagents, "define_subagent")
	}
	var got []string
	inTools := false
	for _, line := range strings.Split(body, "\n") {
		if line == "tools:" {
			inTools = true
			continue
		}
		if inTools {
			if strings.HasPrefix(line, "  - ") {
				got = append(got, strings.TrimPrefix(line, "  - "))
				continue
			}
			break
		}
	}
	if !StringSetEqual(got, want) && !StringSetEqual(got, append(want, subagents...)) {
		return fmt.Errorf("%w: Antigravity role card tools must match the native tool list", ErrLoadCheck)
	}
	return nil
}

func antigravityLoadCheckTools() []string {
	return []string{
		"read_file", "write_file", "edit_file", "list_dir", "grep_search", "find_by_name",
		"run_command", "manage_task", "schedule", "ask_question",
	}
}

func checkAntigravitySettingsDoc(doc map[string]any) error {
	if _, ok := doc["permissions"]; !ok {
		return fmt.Errorf("%w: Antigravity settings.json missing permissions", ErrLoadCheck)
	}
	perms, ok := doc["permissions"].(map[string]any)
	if !ok {
		return fmt.Errorf("%w: Antigravity settings.json permissions must be an object", ErrLoadCheck)
	}
	for _, key := range []string{"deny", "ask", "allow"} {
		if _, ok := perms[key]; !ok {
			return fmt.Errorf("%w: Antigravity settings.json permissions missing %s", ErrLoadCheck, key)
		}
	}
	if got, _ := doc["toolPermission"].(string); got != "request-review" && got != "proceed-in-sandbox" {
		return fmt.Errorf("%w: Antigravity settings.json toolPermission must be request-review or proceed-in-sandbox", ErrLoadCheck)
	}
	enabled, ok := doc["enableTerminalSandbox"].(bool)
	if !ok || !enabled {
		return fmt.Errorf("%w: Antigravity settings.json must enable the terminal sandbox", ErrLoadCheck)
	}
	allowNonWorkspace, present := doc["allowNonWorkspaceAccess"]
	if !present {
		return fmt.Errorf("%w: Antigravity settings.json missing allowNonWorkspaceAccess", ErrLoadCheck)
	}
	allow, ok := allowNonWorkspace.(bool)
	if !ok || allow {
		return fmt.Errorf("%w: Antigravity settings.json allowNonWorkspaceAccess must be false", ErrLoadCheck)
	}
	if strings.TrimSpace(stringField(doc, "agentMode")) == "" {
		return fmt.Errorf("%w: Antigravity settings.json missing agentMode", ErrLoadCheck)
	}
	return nil
}

func stringField(doc map[string]any, key string) string {
	s, _ := doc[key].(string)
	return s
}

// withoutDisabledServers drops the entries that turn the user's own servers
// off. The empty config home used for this check does not have those servers.
func withoutDisabledServers(overrides []string) []string {
	var out []string
	for i := 0; i+1 < len(overrides); i += 2 {
		if key, value, _ := strings.Cut(overrides[i+1], "="); strings.HasPrefix(key, "mcp_servers.") && strings.HasSuffix(key, ".enabled") && value == "false" {
			continue
		}
		out = append(out, overrides[i], overrides[i+1])
	}
	return out
}

// checkPathTokens fills path tokens in Codex arguments with folders below dir,
// because Codex accepts only absolute paths in its permission profile. As at
// the real launch, only the value after -c is TOML.
func checkPathTokens(args []string, dir string) []string {
	return (LaunchPlan{}).checkPathTokens(args, dir)
}

func (lp LaunchPlan) checkPathTokens(args []string, dir string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		var prefix string
		if i > 0 && args[i-1] == "-c" {
			prefix, arg = lp.SplitOverride(arg)
		}
		out[i] = prefix + ReplacePathTokens(arg, func(token string, _ TokenForm) (string, bool) {
			if token == RunIDToken {
				return "0", true
			}
			path := filepath.Join(dir, strings.TrimPrefix(token, "$"))
			if i > 0 && args[i-1] == "-c" {
				path = TOMLStringInterior(path)
			}
			return path, true
		})
	}
	return out
}

func nativeLoadCheck(probe ProbeResult, plans Plans) error {
	if probe.HostID == HostGrok {
		return nativeGrokLoadCheck(probe, plans)
	}
	if probe.Executable == "" {
		return nil
	}
	if _, err := os.Stat(probe.Executable); err != nil {
		return nil
	}
	switch probe.HostID {
	case HostCodex:
		return nativeCodexLoadCheck(probe, plans)
	case HostKiro:
		return nativeKiroLoadCheck(probe, plans)
	default:
		return nil
	}
}

// nativeKiroLoadCheck lets Kiro read the agent file. With a file that it cannot
// use, Kiro does not stop: it starts its default agent, without this Agent's
// instructions and limits. "agent validate" ends with 0 either way.
func nativeKiroLoadCheck(probe ProbeResult, plans Plans) error {
	if probe.Capabilities.Dialect != DialectKiroAgentJSONV2 {
		return nil
	}
	dir, err := os.MkdirTemp("", "a2h-kiro-load-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "agent.json")
	if err := os.WriteFile(file, kiroAgentCard(plans), 0o600); err != nil {
		return err
	}
	res := runBounded(boundedCommand{Exe: probe.Executable, Args: []string{"agent", "validate", "--path", file}, Env: append(checkProcessEnv(), "KIRO_HOME="+dir)})
	if res.Err != nil {
		return fmt.Errorf("%w: Kiro could not check the agent file: %s", ErrLoadCheck, res.reason())
	}
	if _, why, bad := strings.Cut(res.Stdout+res.Stderr, " is invalid: "); bad {
		why, _, _ = strings.Cut(why, "\n")
		return fmt.Errorf("%w: Kiro does not accept the agent file: %s", ErrLoadCheck, why)
	}
	return nil
}

func nativeCodexLoadCheck(probe ProbeResult, plans Plans) error {
	raw, ok := ProjectionContent(plans.Projection, "codex-home/config.toml")
	if !ok {
		return fmt.Errorf("%w: missing Codex config.toml", ErrLoadCheck)
	}
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		return fmt.Errorf("%w: Codex -c overrides: %v", ErrLoadCheck, err)
	}
	verified, err := CodexVerifiedLaunchOverrides(plans.Launch.Args, overrides)
	if err != nil {
		return fmt.Errorf("%w: Codex launch -c overrides do not match projected config", ErrLoadCheck)
	}
	dir, err := os.MkdirTemp("", "a2h-codex-load-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	args := plans.Launch.checkPathTokens(append([]string{"features", "list"}, withoutDisabledServers(verified)...), dir)
	res := runBounded(boundedCommand{Exe: probe.Executable, Args: args, Env: append(checkProcessEnv(), "CODEX_HOME="+dir)})
	if res.Err != nil {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" || res.timedOut {
			msg = res.reason()
		}
		return fmt.Errorf("%w: Codex rejected projected config: %s", ErrLoadCheck, msg)
	}
	return nil
}
