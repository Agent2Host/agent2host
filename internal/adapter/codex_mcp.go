package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CodexSessionFeatures turns off plugins and apps for this session. They bring
// tool servers that cannot be turned off one by one.
var CodexSessionFeatures = []string{"apps", "plugins"}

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

// codexForeignMCP asks Codex which tool servers a session in this folder would
// load. That covers user, project and managed config.
func codexForeignMCP(in PreflightInput) ([]string, error) {
	var args []string
	for _, feature := range CodexSessionFeatures {
		args = append(args, "-c", "features."+feature+"=false")
	}
	servers, err := codexListServers(in.Executable, args, codexListEnv(in.UserHome), nearestExistingDir(in.WorkRoot))
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, s := range servers {
		names[s.Name] = true
	}
	return sortedKeys(names), nil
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
	args := checkPathTokens(plans.Launch.Args, filepath.Join(os.TempDir(), "a2h-planned-session"))
	return VerifyCodexSessionServers(probe.Executable, args, codexListEnv(pctx.UserHome), nearestExistingDir(pctx.SessionWorkRoot))
}

func codexListEnv(userHome string) []string {
	env := checkProcessEnv()
	if userHome != "" {
		env = append(env, "HOME="+userHome, "CODEX_HOME="+filepath.Join(userHome, ".codex"))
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

// codexDisabledServer is a config entry that only turns a foreign server off.
func codexDisabledServer(entry map[string]any) bool {
	enabled, ok := entry["enabled"].(bool)
	return ok && !enabled && len(entry) == 1
}

func nearestExistingDir(dir string) string {
	for _, d := range ancestors(dir) {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			return d
		}
	}
	return ""
}
