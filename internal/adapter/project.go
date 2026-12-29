package adapter

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/agent2host/agent2host/internal/compatibility"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/source/skilldoc"
	"github.com/agent2host/agent2host/internal/space"
)

func RefuseIfNeeded(report compatibility.Report) error {
	if report.Decision == "refused" {
		return ErrProjectRefused
	}
	return nil
}

func IncludedSkills(report compatibility.Report) map[string]bool {
	out := map[string]bool{}
	for _, it := range report.Capabilities.Skills.Items {
		if it.Disposition == "include" {
			out[it.ID] = true
		}
	}
	return out
}

func IncludedContexts(report compatibility.Report) map[string]bool {
	out := map[string]bool{}
	for _, it := range report.Capabilities.Context.Items {
		if it.Disposition == "include" {
			out[it.Path] = true
		}
	}
	return out
}

func SOPIncluded(report compatibility.Report) bool {
	return report.Capabilities.SOP.Disposition == "include"
}

func CopyContent(run *space.ResolvedAgentRun, key string) []byte {
	if run.Content == nil {
		return nil
	}
	return append([]byte(nil), run.Content[key]...)
}

func SecretRefs(run *space.ResolvedAgentRun, report compatibility.Report) []SecretRef {
	var out []SecretRef
	for _, b := range run.Environment {
		out = append(out, SecretRef{Name: b.ValueFrom.Environment, Consumer: "/environment", Required: reqBool(b.Required, true)})
	}
	for _, sid := range IncludedMCPServerIDs(run, report) {
		for _, b := range run.MCPServers[sid].Environment {
			out = append(out, SecretRef{Name: b.ValueFrom.Environment, Consumer: "/mcp_servers/" + sid, Required: reqBool(b.Required, true)})
		}
	}
	if run.Hooks != nil {
		keep := IncludedHooks(report)
		evalHooks := len(report.Capabilities.Hooks.Items) > 0
		add := func(prefix string, entries *[]decode.HookEntry) {
			if entries == nil {
				return
			}
			for i, h := range *entries {
				ref := fmt.Sprintf("%s/%d", prefix, i)
				if evalHooks && !keep[ref] {
					continue
				}
				if h.Environment == nil {
					continue
				}
				for _, b := range *h.Environment {
					out = append(out, SecretRef{Name: b.ValueFrom.Environment, Consumer: ref, Required: reqBool(b.Required, true)})
				}
			}
		}
		add("/hooks/session_start", run.Hooks.SessionStart)
		add("/hooks/before_tool_call", run.Hooks.BeforeToolCall)
		add("/hooks/after_tool_call", run.Hooks.AfterToolCall)
		add("/hooks/agent_stop", run.Hooks.AgentStop)
	}
	return out
}

func Launch(probe ProbeResult, selectHow string) LaunchPlan {
	return LaunchPlan{
		Executable:      probe.Executable,
		Args:            nil,
		WorkingDirClass: DestWorkingDir,
		Env:             map[string]string{},
		Secrets:         nil,
		AgentSelect:     selectHow,
	}
}

func File(rel string, run *space.ResolvedAgentRun, irKey string, fallback []byte) ProjectionFile {
	body := CopyContent(run, irKey)
	from := irKey
	if _, ok := run.Content[irKey]; !ok {
		body = fallback
		from = ""
	}
	f := ProjectionFile{RelPath: rel, Class: DestProjection, Content: body, FromContent: from}
	f.Preserve(0, len(body))
	return f
}

func skillDoc(run *space.ResolvedAgentRun, id string) []byte {
	for _, sk := range run.Skills {
		if sk.ID == id {
			return withYAMLFrontmatter(sk.ID, sk.Description, run.Content[sk.Document])
		}
	}
	return withYAMLFrontmatter(id, "", []byte("# "+id+"\n"))
}

// appendAttachmentList names the attached files by absolute path. A Skill body
// may not mention them, and a session whose cwd is the project can look for a
// relative path in the wrong folder.
func appendAttachmentList(body []byte, skillDir string, members []string) []byte {
	if len(members) == 0 {
		return body
	}
	var b strings.Builder
	b.Write(body)
	b.WriteString("\n\nFiles attached to this Skill:\n\n")
	for _, member := range members {
		b.WriteString("- ")
		b.WriteString(path.Join(skillDir, member))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// KiroSessionHomeRel is the per-run KIRO_HOME under the run-private directory.
const KiroSessionHomeRel = "kiro-home"

// classToken is the path token for the root of a destination class.
func classToken(class DestinationClass) string {
	switch class {
	case DestHostPrivate:
		return PrivateToken
	case DestNativeHome:
		return PrivateToken + "/" + KiroSessionHomeRel
	default:
		return WorkspaceToken
	}
}

func DisplayName(run *space.ResolvedAgentRun) string {
	if run != nil && run.Name != "" {
		return run.Name
	}
	if run != nil && run.AgentID != "" {
		return run.AgentID
	}
	return "agent"
}

// CardDescription supplies the description required by native role cards
// without changing the resolved Agent or its source.
func CardDescription(run *space.ResolvedAgentRun) string {
	if run != nil && strings.TrimSpace(run.Description) != "" {
		return run.Description
	}
	return "Agent " + DisplayName(run)
}

// AgentCardHeader starts the frontmatter. Hosts may append their own fields.
func AgentCardHeader(name string, run *space.ResolvedAgentRun) string {
	return "---\nname: " + YAMLScalar(name) + "\ndescription: " + yamlScalar(CardDescription(run), true)
}

func AgentCard(run *space.ResolvedAgentRun, includeSOP bool) []byte {
	if run == nil {
		return nil
	}
	var b strings.Builder
	b.WriteString(AgentCardHeader(run.AgentID, run))
	b.WriteString("\n---\n\n")
	if includeSOP {
		if body := CopyContent(run, run.SOP); len(body) > 0 {
			b.Write(body)
			if body[len(body)-1] != '\n' {
				b.WriteByte('\n')
			}
			return []byte(b.String())
		}
	}
	b.WriteString("# ")
	b.WriteString(DisplayName(run))
	b.WriteByte('\n')
	if run.Description != "" {
		b.WriteString("\n")
		b.WriteString(run.Description)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func BannerSOPFiles(files []ProjectionFile, sopRel string, run *space.ResolvedAgentRun) []ProjectionFile {
	for i, f := range files {
		if f.RelPath != sopRel {
			continue
		}
		files[i].Content = withBanner(run, f.Content)
		files[i].Verbatim = []ByteRange{{End: len(files[i].Content)}}
		break
	}
	return files
}

func withBanner(run *space.ResolvedAgentRun, sop []byte) []byte {
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(DisplayName(run))
	b.WriteByte('\n')
	if run != nil && run.Description != "" {
		b.WriteString("\n")
		b.WriteString(run.Description)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.Write(sop)
	return []byte(b.String())
}

// SkillBody returns a view of the snapshot with only valid leading YAML
// frontmatter removed. Callers must not mutate the result.
func SkillBody(document []byte) []byte {
	_, body := skilldoc.Split(document)
	return body
}

func skillHeader(id, description string) []byte {
	return []byte("---\nname: " + YAMLScalar(id) + "\ndescription: " + yamlScalar(description, true) + "\n---\n\n")
}

func withYAMLFrontmatter(id, description string, document []byte) []byte {
	return append(skillHeader(id, description), SkillBody(document)...)
}

// FrontMatterLen returns how many bytes the leading "---" block takes up, or 0
// when there is none.
func FrontMatterLen(body []byte) int {
	const mark = "---\n"
	if !strings.HasPrefix(string(body), mark) {
		return 0
	}
	if i := strings.Index(string(body), "\n"+mark); i >= 0 {
		return i + 1 + len(mark)
	}
	return 0
}

// YAMLScalar writes one text value for a role or Skill file. A Host that cannot
// read such a file ignores it, so anything but plain words is quoted: YAML reads
// "- x" as a list and 123 as a number.
func YAMLScalar(s string) string {
	return yamlScalar(s, false)
}

func yamlScalar(s string, preserveCR bool) string {
	odd := func(r rune) bool { return !unicode.IsPrint(r) }
	switch first, _ := utf8.DecodeRuneInString(s); {
	case !unicode.IsLetter(first), strings.HasSuffix(s, " "), strings.ContainsFunc(s, odd), strings.ContainsAny(s, ":#{}[]&*!|>'\"%@`,"):
	case StringSetContains([]string{"true", "false", "null", "yes", "no", "on", "off", "y", "n"}, strings.ToLower(s)):
	default:
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '\\', r == '"':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			if preserveCR {
				b.WriteString(`\r`)
			}
		case odd(r) && r <= 0xffff:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func ProjectSOPAndSkills(run *space.ResolvedAgentRun, report compatibility.Report, sopRel, skillRel func(id string) string, skillClass DestinationClass) []ProjectionFile {
	var files []ProjectionFile
	if SOPIncluded(report) && run.SOP != "" {
		f := File(sopRel(""), run, run.SOP, []byte("# SOP\n"))
		files = append(files, f)
	}
	if skillClass == "" {
		skillClass = DestProjection
	}
	keep := IncludedSkills(report)
	for _, sk := range run.Skills {
		if !keep[sk.ID] {
			continue
		}
		skillMD := skillRel(sk.ID)
		doc := skillDoc(run, sk.ID)
		files = append(files, ProjectionFile{
			RelPath:     skillMD,
			Class:       skillClass,
			Content:     appendAttachmentList(doc, classToken(skillClass)+"/"+path.Dir(skillMD), skillCollateral(sk)),
			Verbatim:    []ByteRange{{End: len(doc)}},
			FromContent: sk.Document,
		})
		for _, member := range skillCollateral(sk) {
			rel, err := SkillMemberRel(skillMD, member)
			if err != nil {
				continue
			}
			f := File(rel, run, member, nil)
			f.Class = skillClass
			files = append(files, f)
		}
	}
	ctxKeep := IncludedContexts(report)
	ctxPaths := make([]string, 0, len(ctxKeep))
	for ctx := range ctxKeep {
		ctxPaths = append(ctxPaths, ctx)
	}
	sort.Strings(ctxPaths)
	for _, ctx := range ctxPaths {
		files = append(files, File(ctx, run, ctx, nil))
	}
	files = append(files, projectOutputSchema(run, report)...)
	return files
}

func projectOutputSchema(run *space.ResolvedAgentRun, report compatibility.Report) []ProjectionFile {
	schema := includedOutputSchema(run, report)
	if schema == "" {
		return nil
	}
	return []ProjectionFile{File(schema, run, schema, nil)}
}

// SessionFileHints names delivered Context and output-schema files so a Host
// whose cwd is the project can still find workspace copies. on_demand remains
// the declared loading mode; Agent2Host delivers the files and does not claim
// the Host delays loading. Output schema text is a format requirement, not
// Host-enforced validation.
//
// textFollows is for a Host that gets the text of these files from
// AppendOwnFiles when the Agent has no read access. A small model that is told
// to read a file there says that it cannot, although it has the text.
func SessionFileHints(run *space.ResolvedAgentRun, report compatibility.Report, textFollows bool) string {
	if run == nil {
		return ""
	}
	textFollows = textFollows && !FSReadAllowed(run)
	var b strings.Builder
	keep := IncludedContexts(report)
	evalCtx := len(report.Capabilities.Context.Items) > 0
	var ctxPaths []string
	for _, ctx := range run.Contexts {
		if ctx.Path == "" {
			continue
		}
		if evalCtx && !keep[ctx.Path] {
			continue
		}
		ctxPaths = append(ctxPaths, ctx.Path)
	}
	sort.Strings(ctxPaths)
	if len(ctxPaths) > 0 {
		if textFollows {
			b.WriteString("\n\nReference files for this agent. Their text is part of the agent's instructions, so there is no need to open them:\n")
		} else {
			b.WriteString("\n\nReference files for this agent are stored outside the project folder. Read them when the task needs them:\n")
		}
		for _, p := range ctxPaths {
			b.WriteString("- ")
			b.WriteString(WorkspaceToken)
			b.WriteByte('/')
			b.WriteString(p)
			b.WriteByte('\n')
		}
	}
	if schema := includedOutputSchema(run, report); schema != "" {
		b.WriteString("\nOutput format: follow the JSON Schema at ")
		b.WriteString(WorkspaceToken)
		b.WriteByte('/')
		b.WriteString(schema)
		if textFollows {
			b.WriteString(". Its text is part of the agent's instructions")
		}
		b.WriteString(".\n")
	}
	return b.String()
}

// ownFilesText is the text of the Agent's own reference files and Skills, for an
// Agent without read access. That limit is about the user's files, but a Host
// turns its reading tools off as a whole.
func ownFilesText(run *space.ResolvedAgentRun, report compatibility.Report) string {
	if run == nil || FSReadAllowed(run) {
		return ""
	}
	var b strings.Builder
	seen := map[string]bool{}
	add := func(name string, text []byte) {
		if len(text) > 0 && !seen[name] && utf8.Valid(text) {
			seen[name] = true
			b.WriteString("\n\n## " + name + "\n\n")
			b.Write(text)
		}
	}
	keep := IncludedContexts(report)
	for _, ctx := range run.Contexts {
		if keep[ctx.Path] {
			add(ctx.Path, run.Content[ctx.Path])
		}
	}
	if schema := includedOutputSchema(run, report); schema != "" {
		add(schema, run.Content[schema])
	}
	skills := IncludedSkills(report)
	for _, sk := range run.Skills {
		if skills[sk.ID] {
			add("Skill "+sk.ID, skillDoc(run, sk.ID))
			for _, ctx := range sk.Contexts {
				add(ctx, run.Content[ctx])
			}
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n\nThis agent has no read access. The text of its own files and Skills follows. Answer from this text." + b.String() + "\n"
}

// AppendSessionFileHints adds workspace path hints to the named SOP files.
func AppendSessionFileHints(files []ProjectionFile, rels []string, run *space.ResolvedAgentRun, report compatibility.Report, textFollows bool) []ProjectionFile {
	return appendText(files, rels, SessionFileHints(run, report, textFollows), false)
}

// AppendOwnFiles adds the text of the Agent's own files to the named SOP files
// when the Agent has no read access. Codex does not need it: it reads those
// files with the shell, and its instructions go on the command line.
func AppendOwnFiles(files []ProjectionFile, rels []string, run *space.ResolvedAgentRun, report compatibility.Report) []ProjectionFile {
	return appendText(files, rels, ownFilesText(run, report), true)
}

func appendText(files []ProjectionFile, rels []string, hints string, literal bool) []ProjectionFile {
	if hints == "" {
		return files
	}
	want := map[string]bool{}
	for _, rel := range rels {
		want[rel] = true
	}
	for i, f := range files {
		if !want[f.RelPath] {
			continue
		}
		files[i].Content = append(f.Content, hints...)
		if literal {
			files[i].Preserve(len(f.Content), len(files[i].Content))
		}
	}
	return files
}

// AppendProjectFolderNote tells a session that sees both the project and the
// run folder which one to work in. The run folder is deleted at the end, so a
// result written there is lost.
func AppendProjectFolderNote(files []ProjectionFile, rel string) []ProjectionFile {
	for i, f := range files {
		if f.RelPath == rel {
			files[i].Content = append(f.Content, "\n\nThe project folder is "+WorkingDirToken+". Create and change files there. "+
				WorkspaceToken+" only holds reference files for this session and is deleted when the session ends.\n"...)
		}
	}
	return files
}

func PrefixedSOP(rel string) func(string) string {
	return func(string) string { return rel }
}

func SkillDir(dir string) func(string) string {
	return func(id string) string {
		return fmt.Sprintf("%s/%s/SKILL.md", dir, id)
	}
}
