package adapter

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/space"
)

// ErrDeliveryIncomplete is a Project failure: a reported include is missing
// from the generated files, config, or launch plan.
var ErrDeliveryIncomplete = errors.New("adapter: projected delivery incomplete")

// DeliveryLayout names where an Adapter wrote each part of the session. The
// Adapter that generates the files supplies it, so the delivery check does not
// keep its own copy of Host paths.
type DeliveryLayout struct {
	SOPRel    string // file that carries the SOP body
	SkillsDir string // directory that holds <id>/SKILL.md
	HintsRel  string // file whose text names context and schema paths
	HooksRel  string // config file that carries hooks; empty when the Host gets none
	MCPRel    string // config file that carries MCP servers
}

// CoalesceProjectionFiles merges files that several declarations share, such as
// one script used by two hooks. The same destination with different content or
// a different execute bit is a conflict, never a silent overwrite.
func CoalesceProjectionFiles(files []ProjectionFile) ([]ProjectionFile, error) {
	seen := map[string]int{}
	out := make([]ProjectionFile, 0, len(files))
	for _, f := range files {
		if f.RelPath == "" {
			return nil, fmt.Errorf("%w: empty projection path", ErrDeliveryIncomplete)
		}
		f.RelPath = canonicalRel(f.RelPath)
		key := destinationKey(f.Class, f.RelPath)
		i, exists := seen[key]
		if !exists {
			seen[key] = len(out)
			out = append(out, f)
			continue
		}
		if !bytes.Equal(out[i].Content, f.Content) {
			return nil, fmt.Errorf("%w: conflicting content for %s", ErrDeliveryIncomplete, f.RelPath)
		}
		if out[i].Executable != f.Executable {
			return nil, fmt.Errorf("%w: conflicting execute permission for %s", ErrDeliveryIncomplete, f.RelPath)
		}
	}
	return out, nil
}

// destinationKey separates files that live under different roots. The two
// workspace classes share one root.
func destinationKey(class DestinationClass, rel string) string {
	if class == "" || class == DestWorkspace {
		class = DestProjection
	}
	return string(class) + "\x00" + canonicalRel(rel)
}

type deliveredFiles map[string]ProjectionFile

func (d deliveredFiles) workspace(rel string) (ProjectionFile, bool) {
	f, ok := d[destinationKey(DestProjection, rel)]
	return f, ok
}

func (d deliveredFiles) anywhere(rel string) (ProjectionFile, bool) {
	for _, class := range []DestinationClass{DestProjection, DestHostPrivate, DestNativeHome} {
		if f, ok := d[destinationKey(class, rel)]; ok {
			return f, true
		}
	}
	return ProjectionFile{}, false
}

// CheckProjectedDelivery verifies that every capability the report includes is
// really present in the generated files and Host config. Host dialect checks
// stay in LoadCheck.
func CheckProjectedDelivery(run *space.ResolvedAgentRun, report compatibility.Report, plans Plans) error {
	if run == nil {
		return fmt.Errorf("%w: nil run", ErrDeliveryIncomplete)
	}
	merged, err := CoalesceProjectionFiles(plans.Projection.Files)
	if err != nil {
		return err
	}
	if len(merged) != len(plans.Projection.Files) {
		return fmt.Errorf("%w: duplicate projection path", ErrDeliveryIncomplete)
	}
	files := deliveredFiles{}
	for _, f := range merged {
		files[destinationKey(f.Class, f.RelPath)] = f
	}
	layout := plans.Projection.Layout
	if layout == nil {
		return fmt.Errorf("%w: Host %s did not describe its session layout", ErrDeliveryIncomplete, plans.Projection.HostID)
	}
	same := func(what, source string, f ProjectionFile, ok bool) error {
		if !ok {
			return fmt.Errorf("%w: %s is included but %s was not projected", ErrDeliveryIncomplete, what, source)
		}
		if !bytes.Equal(f.Content, run.Content[source]) {
			return fmt.Errorf("%w: %s file %s does not match the registered source", ErrDeliveryIncomplete, what, source)
		}
		return nil
	}

	if SOPIncluded(report) && run.SOP != "" {
		f, ok := files.anywhere(layout.SOPRel)
		loaded := f.Content
		if ok && plans.Projection.HostID == HostCodex {
			doc, err := parseConfig(layout.SOPRel, f.Content)
			if err != nil {
				return err
			}
			text, _ := doc["developer_instructions"].(string)
			loaded = []byte(text)
		}
		if !ok || !bytes.Contains(loaded, bytes.TrimSpace(run.Content[run.SOP])) {
			return fmt.Errorf("%w: SOP %s is included but %s does not carry it", ErrDeliveryIncomplete, run.SOP, layout.SOPRel)
		}
	}

	keepSkills := IncludedSkills(report)
	for _, sk := range run.Skills {
		if !keepSkills[sk.ID] {
			continue
		}
		skillMD := layout.SkillsDir + "/" + sk.ID + "/SKILL.md"
		if f, ok := files.anywhere(skillMD); !ok {
			return fmt.Errorf("%w: skill %s is included but SKILL.md was not projected", ErrDeliveryIncomplete, sk.ID)
		} else if body := bytes.TrimSpace(run.Content[sk.Document]); len(body) == 0 || !bytes.Contains(f.Content, body) {
			return fmt.Errorf("%w: skill %s is included but SKILL.md does not carry its document", ErrDeliveryIncomplete, sk.ID)
		}
		for _, member := range skillCollateral(sk) {
			rel, err := SkillMemberRel(skillMD, member)
			if err != nil {
				return fmt.Errorf("%w: skill %s member %s: %v", ErrDeliveryIncomplete, sk.ID, member, err)
			}
			f, ok := files.anywhere(rel)
			if err := same("skill "+sk.ID, member, f, ok); err != nil {
				return err
			}
		}
	}

	var named []string
	for ctx := range IncludedContexts(report) {
		f, ok := files.workspace(ctx)
		if err := same("context "+ctx, ctx, f, ok); err != nil {
			return err
		}
		named = append(named, ctx)
	}
	if schema := includedOutputSchema(run, report); schema != "" {
		f, ok := files.workspace(schema)
		if err := same("output schema", schema, f, ok); err != nil {
			return err
		}
		named = append(named, schema)
	}
	if err := checkPathHints(plans.Projection.HostID, layout.HintsRel, files, named); err != nil {
		return err
	}
	if err := checkHookDelivery(run, report, plans.Projection.HostID, *layout, files, same); err != nil {
		return err
	}
	if err := checkMCPDelivery(run, report, plans, *layout, files, same); err != nil {
		return err
	}
	return checkSecretDelivery(run, report, plans)
}

func includedOutputSchema(run *space.ResolvedAgentRun, report compatibility.Report) string {
	if run == nil || run.Output == nil || run.Output.Schema == "" {
		return ""
	}
	if d := report.Capabilities.OutputSchema.Disposition; d != "" && d != "include" {
		return ""
	}
	return run.Output.Schema
}

func skillCollateral(sk space.ResolvedSkill) []string {
	var out []string
	out = append(out, sk.Scripts...)
	out = append(out, sk.Contexts...)
	out = append(out, sk.Assets...)
	return out
}

// SkillMemberRel places a Skill companion file next to the projected SKILL.md
// so relative references in the Skill body keep working.
func SkillMemberRel(skillMD, member string) (string, error) {
	member = strings.TrimPrefix(member, "./")
	clean := path.Clean(member)
	if member == "" || clean != member || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("unsafe skill member path %q", member)
	}
	return path.Join(path.Dir(skillMD), clean), nil
}

// checkPathHints requires the instructions the Host loads to name each file the
// model must open. A file on disk that nobody mentions is not delivered.
func checkPathHints(hostID, hintsRel string, files deliveredFiles, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	f, ok := files.anywhere(hintsRel)
	if !ok {
		return fmt.Errorf("%w: missing instructions file %s", ErrDeliveryIncomplete, hintsRel)
	}
	var texts []string
	switch hostID {
	case HostKiro:
		doc, err := parseConfig(hintsRel, f.Content)
		if err != nil {
			return err
		}
		texts = stringList(doc["resources"])
	case HostCodex:
		doc, err := parseConfig(hintsRel, f.Content)
		if err != nil {
			return err
		}
		text, _ := doc["developer_instructions"].(string)
		texts = strings.Split(text, "\n")
	default:
		texts = strings.Split(string(f.Content), "\n")
	}
	for _, p := range paths {
		want, found := WorkspaceToken+"/"+p, false
		for _, line := range texts {
			if strings.Contains(line, want) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%w: %s does not tell the session where %s is", ErrDeliveryIncomplete, hintsRel, p)
		}
	}
	return nil
}

type sourceMatcher func(what, source string, f ProjectionFile, ok bool) error

func checkHookDelivery(run *space.ResolvedAgentRun, report compatibility.Report, hostID string, layout DeliveryLayout, files deliveredFiles, same sourceMatcher) error {
	want := IncludedHookBindings(hostID, run, report)
	got := map[string][]deliveredCommand{}
	if layout.HooksRel != "" {
		if f, ok := files.anywhere(layout.HooksRel); ok {
			doc, err := parseConfig(layout.HooksRel, f.Content)
			if err != nil {
				return err
			}
			got = deliveredHooks(hostID, doc)
		}
	}
	next := map[string]int{}
	for _, b := range want {
		for _, f := range b.Files {
			rel := canonicalRel(f)
			pf, ok := files.workspace(rel)
			if err := same("hook "+b.Ref, rel, pf, ok); err != nil {
				return err
			}
		}
		i := next[b.Event]
		next[b.Event]++
		if i >= len(got[b.Event]) {
			return fmt.Errorf("%w: hook %s was not written into Host config", ErrDeliveryIncomplete, b.Ref)
		}
		h := got[b.Event][i]
		if h.command != b.Command {
			return fmt.Errorf("%w: hook %s has a different command in Host config", ErrDeliveryIncomplete, b.Ref)
		}
		if hostID == HostKiro && !StringSetEqual(h.env, uniqueStrings(b.EnvVars)) {
			return fmt.Errorf("%w: hook %s has different environment names in Host config", ErrDeliveryIncomplete, b.Ref)
		}
	}
	for event, list := range got {
		if len(list) != next[event] {
			return fmt.Errorf("%w: Host config carries an undeclared %s hook", ErrDeliveryIncomplete, event)
		}
	}
	return nil
}

func checkMCPDelivery(run *space.ResolvedAgentRun, report compatibility.Report, plans Plans, layout DeliveryLayout, files deliveredFiles, same sourceMatcher) error {
	ids := IncludedMCPServerIDs(run, report)
	hostID := plans.Projection.HostID
	got := map[string]deliveredCommand{}
	if f, ok := files.anywhere(layout.MCPRel); ok {
		doc, err := parseConfig(layout.MCPRel, f.Content)
		if err != nil {
			return err
		}
		got = deliveredServers(hostID, doc)
	}
	if len(got) != len(ids) {
		return fmt.Errorf("%w: Host config carries %d MCP servers, want %d", ErrDeliveryIncomplete, len(got), len(ids))
	}
	if hostID == HostClaudeCode && len(ids) > 0 {
		// Claude keeps the tool allow-list in settings.json, not next to the server.
		f, ok := files.anywhere(layout.HooksRel)
		if !ok {
			return fmt.Errorf("%w: missing %s", ErrDeliveryIncomplete, layout.HooksRel)
		}
		doc, err := parseConfig(layout.HooksRel, f.Content)
		if err != nil {
			return err
		}
		perms, _ := doc["permissions"].(map[string]any)
		for id, srv := range got {
			srv.tools = toolsWithPrefix(stringList(perms["allow"]), "mcp__"+id+"__")
			got[id] = srv
		}
		if !LaunchArgPresent(plans.Launch.Args, "--strict-mcp-config") || !LaunchArgPresent(plans.Launch.Args, "--mcp-config") {
			return fmt.Errorf("%w: Claude launch does not load the session MCP config", ErrDeliveryIncomplete)
		}
	}
	for _, id := range ids {
		srv, ok := run.MCPServers[id]
		if !ok {
			return fmt.Errorf("%w: MCP server %s is included but missing from the resolved run", ErrDeliveryIncomplete, id)
		}
		have, ok := got[id]
		if !ok {
			return fmt.Errorf("%w: MCP server %s is included but missing from Host config", ErrDeliveryIncomplete, id)
		}
		for _, f := range srv.Files {
			rel := canonicalRel(f)
			pf, ok := files.workspace(rel)
			if err := same("MCP server "+id, rel, pf, ok); err != nil {
				return err
			}
		}
		cmd, args := BindWorkspaceArgv(srv.Command, srv.Args, PackedFilesFromMCP(srv.Files))
		if have.command != cmd || !equalStrings(have.args, args) {
			return fmt.Errorf("%w: MCP server %s has a different command in Host config", ErrDeliveryIncomplete, id)
		}
		var tools, env []string
		for _, t := range srv.Tools {
			name := t.Name
			if hostID == HostClaudeCode {
				name = strings.TrimPrefix(ClaudeToolName(id, name), "mcp__"+id+"__")
			}
			tools = append(tools, name)
		}
		for _, e := range srv.Environment {
			env = append(env, e.ValueFrom.Environment)
		}
		if !StringSetEqual(have.tools, tools) {
			return fmt.Errorf("%w: MCP server %s has a different tool list in Host config", ErrDeliveryIncomplete, id)
		}
		if hostID != HostAntigravityCLI && !StringSetEqual(have.env, uniqueStrings(env)) {
			return fmt.Errorf("%w: MCP server %s has different environment names in Host config", ErrDeliveryIncomplete, id)
		}
	}
	return nil
}

func checkSecretDelivery(run *space.ResolvedAgentRun, report compatibility.Report, plans Plans) error {
	lp := plans.Launch
	// SecretRefs already leaves out omitted hooks and MCP servers.
	want := map[string]bool{}
	for _, ref := range SecretRefs(run, report) {
		want[ref.Consumer+"\x00"+ref.Name] = true
	}
	for _, ref := range lp.Secrets {
		if !want[ref.Consumer+"\x00"+ref.Name] {
			return fmt.Errorf("%w: secret %s is requested for %s, which this run does not include", ErrDeliveryIncomplete, ref.Name, ref.Consumer)
		}
	}
	for _, ref := range lp.Secrets {
		if ref.Required && LaunchProtectedEnv(ref.Name) {
			return fmt.Errorf("%w: required environment variable %s for %s is reserved for starting the Host", ErrDeliveryIncomplete, ref.Name, ref.Consumer)
		}
		// Only Claude has a private place for a value, in its MCP config. Every
		// other consumer sees what is on the Host process environment.
		inConfig := plans.Projection.HostID == HostClaudeCode && strings.HasPrefix(ref.Consumer, "/mcp_servers/")
		if !inConfig && !HostProcessConsumer(ref.Consumer) && !ref.DeliverProcessEnv {
			return fmt.Errorf("%w: secret %s never reaches %s", ErrDeliveryIncomplete, ref.Name, ref.Consumer)
		}
		delete(want, ref.Consumer+"\x00"+ref.Name)
	}
	for key := range want {
		consumer, name, _ := strings.Cut(key, "\x00")
		return fmt.Errorf("%w: secret binding %s for %s was not delivered", ErrDeliveryIncomplete, name, consumer)
	}
	return nil
}

// SafeRefuseReason keeps a Host/load-check error readable without leaking
// secret values, placeholders with values, or credential-looking tokens.
func SafeRefuseReason(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	msg = strings.ReplaceAll(msg, SecretPlaceholderPrefix, "[secret]")
	fields := strings.Fields(msg)
	for i, f := range fields {
		if looksSensitiveToken(f) {
			fields[i] = "[redacted]"
		}
	}
	return strings.Join(fields, " ")
}

func canonicalRel(rel string) string {
	rel = strings.TrimPrefix(rel, "./")
	return path.Clean(rel)
}

func looksSensitiveToken(s string) bool {
	if len(s) < 20 {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "sk-") || strings.HasPrefix(lower, "ghp_") || strings.Contains(lower, "bearer") {
		return true
	}
	return false
}
