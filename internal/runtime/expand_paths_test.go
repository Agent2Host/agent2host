package runtime

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

// Paths that break naive quoting, including one that contains token text.
var awkwardNames = []string{
	"plain", "it's", `dq"name`, "with space", `back\slash`, "目录 é", "$A2H_PRIVATE", "$(touch pwned)`id`",
	`all 'q' "d" \s 目录 $A2H_HOME`,
}

func awkwardRun(t *testing.T, name string) Prepared {
	t.Helper()
	base := filepath.Join(t.TempDir(), name)
	p := Prepared{
		Workspace: filepath.Join(base, "workspace"), Private: filepath.Join(base, "private"),
		Home: filepath.Join(base, "home"), AuthProfile: filepath.Join(base, "auth"),
		WorkingDir: filepath.Join(base, "work"), UserHome: filepath.Join(base, "user"),
	}
	if err := os.MkdirAll(filepath.Join(p.Workspace, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Hook commands are run by a real shell and must receive the exact argv.
func TestHookCommandReachesScriptUnchanged(t *testing.T) {
	const W = adapter.WorkspaceToken
	argv := []string{
		W + "/hooks/example.sh", "--config=" + W + "/config.json", "file://" + W + "/context.md",
		"it's " + W + " twice " + adapter.PrivateToken, `plain "quoted" \ text`, "$HOME `id`", "", "$A2H_WORKSPACE_NOTES",
	}
	for _, name := range awkwardNames {
		p := awkwardRun(t, name)
		script := "#!/bin/sh\nprintf '%s\\0' \"$0\" \"$@\"\n"
		if err := os.WriteFile(filepath.Join(p.Workspace, "hooks", "example.sh"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		want := []string{
			p.Workspace + "/hooks/example.sh", "--config=" + p.Workspace + "/config.json", "file://" + p.Workspace + "/context.md",
			"it's " + p.Workspace + " twice " + p.Private, argv[4], argv[5], "", argv[7],
		}
		doc, err := json.Marshal(map[string]string{"command": adapter.ShellJoin(argv)})
		if err != nil {
			t.Fatal(err)
		}
		tomlDoc := []byte("command = " + adapter.QuoteTOMLString(adapter.ShellJoin(argv)) + "\n")
		var fromJSON map[string]any
		if err := json.Unmarshal(expandFilePaths(p, doc, false), &fromJSON); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		fromTOML, err := adapter.ParseTOMLMap(expandFilePaths(p, tomlDoc, true))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for format, parsed := range map[string]map[string]any{"json": fromJSON, "toml": fromTOML} {
			out, err := exec.Command("/bin/sh", "-c", parsed["command"].(string)).Output()
			if err != nil {
				t.Fatalf("%s %s: %v", name, format, err)
			}
			got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s argv\n got %q\nwant %q", name, format, got, want)
			}
		}
	}
}

// Text that no shell reads must get the path as it is, quotes or not.
func TestPathsOutsideShellAreNotEscaped(t *testing.T) {
	for _, name := range awkwardNames {
		p := awkwardRun(t, name)
		md := string(expandFilePaths(p, []byte("Read '"+adapter.WorkspaceToken+"/a.md'.\n"), false))
		if md != "Read '"+p.Workspace+"/a.md'.\n" {
			t.Errorf("markdown: %q", md)
		}
		raw := expandFilePaths(p, []byte(`{"args":["'`+adapter.WorkspaceToken+`/a'"]}`), false)
		var doc map[string][]string
		if err := json.Unmarshal(raw, &doc); err != nil || doc["args"][0] != "'"+p.Workspace+"/a'" {
			t.Errorf("json arg: %v %q", err, doc)
		}
		args := expandLaunchArgs(p, []string{"--settings=" + adapter.PrivateToken + `/"x"`, "-c", `k="` + adapter.WorkspaceToken + `"`})
		if args[0] != "--settings="+p.Private+`/"x"` {
			t.Errorf("launch arg: %q", args[0])
		}
		parsed, err := adapter.ParseTOMLMap([]byte(args[2]))
		if err != nil || parsed["k"] != p.Workspace {
			t.Errorf("-c value: %v %q", err, args[2])
		}
	}
}

// The role card holds JSON lists in its head and plain text around them. Only
// the lists need escaping.
func TestPathsInRoleCardStayReadable(t *testing.T) {
	const W = adapter.WorkspaceToken
	card := "---\nname: demo-" + adapter.RunIDToken + "\ndescription: Works in " + W + "\n" +
		`mcpServers: [{"name":"db","command":"python3","args":["` + W + `/mcp/db.py"]}]` + "\n" +
		`skills: ["` + W + `/.agents/skills/notes"]` + "\ntools:\n  - read_file\n---\n\n" +
		"Read " + W + "/a.md.\nlist: [\"" + W + "\"]\n"
	for _, name := range awkwardNames {
		p := awkwardRun(t, name)
		p.RunID = "run-1"
		lines := strings.Split(string(expandFilePaths(p, []byte(card), false)), "\n")
		value := func(key string) string {
			for _, line := range lines {
				if rest, ok := strings.CutPrefix(line, key+": "); ok {
					return rest
				}
			}
			t.Fatalf("%s: no %s line in %q", name, key, lines)
			return ""
		}
		var servers []struct{ Args []string }
		if err := json.Unmarshal([]byte(value("mcpServers")), &servers); err != nil || servers[0].Args[0] != p.Workspace+"/mcp/db.py" {
			t.Errorf("%s mcpServers: %v %+v", name, err, servers)
		}
		var skills []string
		if err := json.Unmarshal([]byte(value("skills")), &skills); err != nil || skills[0] != p.Workspace+"/.agents/skills/notes" {
			t.Errorf("%s skills: %v %q", name, err, skills)
		}
		if got := value("name"); got != "demo-run-1" {
			t.Errorf("%s name: %q", name, got)
		}
		if got := value("description"); got != "Works in "+p.Workspace {
			t.Errorf("%s description: %q", name, got)
		}
		// Below the head it is text for the model, even if it looks like JSON.
		if got := value("list"); got != `["`+p.Workspace+`"]` {
			t.Errorf("%s text: %q", name, got)
		}
		if !adapter.StringSetContains(lines, "Read "+p.Workspace+"/a.md.") {
			t.Errorf("%s: %q", name, lines)
		}
	}
}

func TestSecretEnvConflicts(t *testing.T) {
	if _, err := overlaySecretEnv([]string{"KEY=launch"}, []string{"KEY=agent"}); err == nil || strings.Contains(err.Error(), "agent") {
		t.Fatalf("a conflict must fail without printing the value: %v", err)
	}
	if out, err := overlaySecretEnv([]string{"KEY=same"}, []string{"KEY=same", "NEW=1"}); err != nil || len(out) != 2 {
		t.Fatalf("%v %v", out, err)
	}
	env := func(k string) string {
		switch k {
		case "ABSENT":
			return ""
		case "SHARED":
			return "abc"
		}
		return "x"
	}
	// These load other code or settings into the programs of the session.
	for _, name := range []string{"BASH_ENV", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "GIT_SSH_COMMAND", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"} {
		if _, err := resolveSecrets([]adapter.SecretRef{{Name: name, Consumer: "/environment", Required: true}}, env); err == nil {
			t.Errorf("a required %s must be refused", name)
		}
		if sec, err := resolveSecrets([]adapter.SecretRef{{Name: name, Consumer: "/environment"}}, env); err != nil || len(sec.env) != 0 || len(sec.omitted) != 1 {
			t.Errorf("an optional %s must be left out: %+v %v", name, sec, err)
		}
	}
	// A company network can need these for its MCP servers.
	for _, name := range []string{"SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS"} {
		if sec, err := resolveSecrets([]adapter.SecretRef{{Name: name, Consumer: "/environment", Required: true}}, env); err != nil || len(sec.env) != 1 {
			t.Errorf("%s must reach the session: %+v %v", name, sec, err)
		}
	}
	sec, err := resolveSecrets([]adapter.SecretRef{
		{Name: "SHARED", Consumer: "/mcp_servers/a"},
		{Name: "SHARED", Consumer: "/mcp_servers/b", DeliverProcessEnv: true},
		{Name: "SHARED", Consumer: "/environment"},
		{Name: "ABSENT", Consumer: "/mcp_servers/a"},
		{Name: "ABSENT", Consumer: "/mcp_servers/b"},
	}, env)
	if err != nil || len(sec.env) != 1 || len(sec.omitted) != 1 {
		t.Fatalf("%+v %v", sec, err)
	}
}

// In a file pattern the characters of the real path must keep no meaning.
func TestPathInFilePatternIsEscaped(t *testing.T) {
	rule := []byte(`{"deny":["Edit(/` + adapter.GlobToken(adapter.WorkspaceToken) + `/**)"]}`)
	for name, want := range map[string]string{
		"plain": "plain", "a (b) c": "a (b) c", "目录 é": "目录 é", "it's": "it's",
		"[x]*?!#": `\[x\]\*\?\!\#`, `back\slash`: `back\\slash`,
	} {
		p := awkwardRun(t, name)
		var got struct{ Deny []string }
		if err := json.Unmarshal(expandFilePaths(p, rule, false), &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		base := adapter.EscapeGlob(filepath.Dir(filepath.Dir(p.Workspace)))
		if want := "Edit(/" + base + "/" + want + "/workspace/**)"; len(got.Deny) != 1 || got.Deny[0] != want {
			t.Errorf("got %q, want %q", got.Deny, want)
		}
	}
	if again := adapter.ShellQuote(adapter.GlobToken(adapter.WorkspaceToken)); again != "'"+adapter.GlobToken(adapter.WorkspaceToken)+"'" {
		t.Errorf("a pattern token changed its form: %s", again)
	}
}
