package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// CodexSessionFeatures turns off plugins and apps for this session. They bring
// tool servers that cannot be turned off one by one.
var CodexSessionFeatures = []string{"apps", "plugins"}

// CodexWindowTools is a tool server that a Codex window (0.180.0) adds to its own
// session, already approved. With it, even an Agent without write access could
// create a Git worktree unasked. Other tools of it start new tasks, and read,
// rename or archive the user's other tasks. Codex does not add the server when
// the config has one of that name, but then it offers some of the tools without
// a server. So the config also has to leave out the name as a namespace.
const CodexWindowTools = "codex_tui"

type codexServer struct {
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Transport struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]any    `json:"env"`
		EnvVars []json.RawMessage `json:"env_vars"`
		Cwd     string            `json:"cwd"`
	} `json:"transport"`
}

// codexForeignMCP lists the tool servers that a session in this folder could
// load. Codex names those of the user, of managed config, and of a project that
// is trusted. It skips the config of another project, but loads it as soon as
// the user trusts that folder in the session's own window. It never names the
// server that the window adds.
func codexForeignMCP(in PreflightInput) ([]ForeignServer, error) {
	var args []string
	for _, feature := range CodexSessionFeatures {
		args = append(args, "-c", "features."+feature+"=false")
	}
	servers, err := codexListServers(in.Executable, args, codexListEnv(in.UserHome), nearestExistingDir(in.WorkRoot))
	if err != nil {
		return nil, err
	}
	remote := map[string]bool{CodexWindowTools: false}
	for _, dir := range codexProjectDirs(in.WorkRoot, realDir(in.UserHome)) {
		path := filepath.Join(dir, ".codex", "config.toml")
		doc, err := ParseTOMLMap(hostFileHead(path))
		if err != nil {
			return nil, fmt.Errorf("%w: %s is not valid, so its tool servers cannot be turned off; correct the file, or use another project folder", ErrSessionConflict, path)
		}
		project, _ := TOMLTable(doc, "mcp_servers")
		for name, raw := range project {
			entry, _ := raw.(map[string]any)
			_, remote[name] = entry["url"]
		}
	}
	for _, s := range servers {
		remote[s.Name] = s.Transport.Type != "stdio"
	}
	var foreign []ForeignServer
	for name := range remote {
		foreign = append(foreign, ForeignServer{Name: name, Remote: remote[name]})
	}
	sort.Slice(foreign, func(i, j int) bool { return foreign[i].Name < foreign[j].Name })
	return foreign, nil
}

// VerifyCodexSessionServers runs `codex mcp list` with the exact launch
// arguments, environment and folder, and requires the enabled servers to be
// the declared ones and nothing else.
func VerifyCodexSessionServers(exe string, launchArgs, env []string, dir string) error {
	want, err := codexDeclaredServers(launchArgs)
	if err != nil {
		return err
	}
	servers, err := codexListServers(exe, launchArgs, env, dir)
	if err != nil {
		return err
	}
	for _, s := range servers {
		declared, ok := want[s.Name]
		if !s.Enabled {
			if ok {
				return fmt.Errorf("%w: Codex would leave the Agent's tool server %s turned off", ErrSessionConflict, s.Name)
			}
			continue
		}
		if !ok {
			return fmt.Errorf("%w: Codex would still load the tool server %q, which this Agent does not declare", ErrSessionConflict, s.Name)
		}
		t := s.Transport
		if t.Type != "stdio" || t.Command != declared.command || !equalStrings(t.Args, declared.args) || len(t.Env) != 0 || t.Cwd != "" || !sameEnvNames(t.EnvVars, declared.env) {
			return fmt.Errorf("%w: Codex would start the tool server %s with different settings than the Agent declares", ErrSessionConflict, s.Name)
		}
		delete(want, s.Name)
	}
	for name := range want {
		return fmt.Errorf("%w: Codex would not load the Agent's tool server %s", ErrSessionConflict, name)
	}
	return nil
}

// sameEnvNames compares names, not only how many there are. An entry that is
// not a plain name passes a value in some other way and never matches.
func sameEnvNames(got []json.RawMessage, want []string) bool {
	var names []string
	for _, raw := range got {
		var name string
		if json.Unmarshal(raw, &name) != nil {
			return false
		}
		names = append(names, name)
	}
	return StringSetEqual(names, want)
}

// VerifyPlannedSession asks Codex what the planned launch would load. The
// session folder does not exist yet, so its paths are stand-ins; they do not
// decide which servers are on.
func VerifyPlannedSession(probe ProbeResult, plans Plans, pctx ProjectionContext) error {
	if probe.HostID != HostCodex || pctx.SessionWorkRoot == "" || !CodexSessionArgs(plans.Launch.Args) {
		return nil
	}
	args := plans.Launch.checkPathTokens(plans.Launch.Args, filepath.Join(os.TempDir(), "a2h-planned-session"))
	return VerifyCodexSessionServers(probe.Executable, args, codexListEnv(pctx.UserHome), nearestExistingDir(pctx.SessionWorkRoot))
}

func codexListEnv(userHome string) []string {
	env := hostListEnv(userHome)
	if userHome != "" {
		env = append(env, "CODEX_HOME="+filepath.Join(userHome, ".codex"))
	}
	return env
}

func hostListEnv(userHome string) []string {
	env := checkProcessEnv()
	if userHome != "" {
		env = append(env, "HOME="+userHome)
	}
	return env
}

// CodexSessionArgs reports whether args are a generated session launch, which
// always turns the user's plugins and apps off.
func CodexSessionArgs(args []string) bool {
	return StringSetContains(args, "features."+CodexSessionFeatures[0]+"=false")
}

func codexListServers(exe string, args, env []string, dir string) ([]codexServer, error) {
	res := runBounded(boundedCommand{Exe: exe, Args: append(append([]string{}, args...), "mcp", "list", "--json"), Env: env, Dir: dir})
	if res.Err != nil {
		return nil, fmt.Errorf("%w: Codex could not list its tool servers: %s", ErrSessionConflict, res.reason())
	}
	var servers []codexServer
	if err := json.Unmarshal([]byte(res.Stdout), &servers); err != nil {
		return nil, fmt.Errorf("%w: Codex did not return a readable list of tool servers", ErrSessionConflict)
	}
	return servers, nil
}

// codexDeclaredServers rebuilds the declared servers from the -c arguments.
func codexDeclaredServers(args []string) (map[string]deliveredCommand, error) {
	doc, err := codexOverridesDoc(args)
	if err != nil {
		return nil, err
	}
	out := deliveredServers(HostCodex, doc)
	return out, nil
}

func codexOverridesDoc(args []string) (map[string]any, error) {
	pairs, err := codexOverridePairs(args)
	if err != nil {
		return nil, err
	}
	return ParseTOMLMap([]byte(strings.Join(pairs, "\n") + "\n"))
}

const (
	codexOffCommand = "turned-off-by-agent2host"
	codexOffURL     = "https://turned-off-by-agent2host.invalid"
)

// CodexOffConfig turns one foreign server off. The entry has to be complete by
// itself: a Codex window (0.180.0) also reads the launch arguments without the
// project's config, and does not start when a server is neither a command nor
// a URL. The kind has to match, because Codex merges this entry with the
// project's own.
func CodexOffConfig(s ForeignServer) string {
	kind := "command = " + QuoteTOMLString(codexOffCommand)
	if s.Remote {
		kind = "url = " + QuoteTOMLString(codexOffURL)
	}
	return "\n[mcp_servers." + QuoteTOMLString(s.Name) + "]\nenabled = false\n" + kind + "\n"
}

// CodexServerOff reports whether a config entry only turns a foreign server off.
func CodexServerOff(entry map[string]any) bool {
	enabled, ok := entry["enabled"].(bool)
	return ok && !enabled && len(entry) == 2 && (entry["command"] == codexOffCommand || entry["url"] == codexOffURL)
}

func nearestExistingDir(dir string) string {
	for _, d := range ancestors(dir) {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			return d
		}
	}
	return ""
}
