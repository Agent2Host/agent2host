package runtime

import (
	"fmt"
	"os"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
)

// baseEnvAllow is the closed set of parent-process keys copied into every Host
// launch environment. Full os.Environ() inheritance would leak undeclared
// credentials into the Host, model tools, and subprocesses.
//
// Agent2Host Agent secrets are layered separately via LaunchPlan secret refs.
// Host product auth keys are added only for the Host being launched.
var baseEnvAllow = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "SHELL": true,
	"TERM": true, "TERMINFO": true, "COLORTERM": true,
	"NO_COLOR": true, "FORCE_COLOR": true,
	"LC_COLLATE": true, "LC_MONETARY": true, "LC_NUMERIC": true, "LC_TIME": true, "LC_IDENTIFICATION": true,
	"LC_ADDRESS": true, "LC_MEASUREMENT": true, "LC_NAME": true, "LC_PAPER": true, "LC_TELEPHONE": true,
	"LANG": true, "LC_ALL": true, "LC_CTYPE": true, "LC_MESSAGES": true,
	"TMPDIR": true, "TMP": true, "TEMP": true,
	"TZ": true, "XDG_RUNTIME_DIR": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "all_proxy": true, "no_proxy": true,
}

// Only partition the login variables previously supported by the launcher.
// Do not silently opt users into a new API-key login or billing method.
var hostAuthEnvAllow = map[string]map[string]bool{
	adapter.HostClaudeCode: {"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true, "CLAUDE_CODE_OAUTH_TOKEN": true},
	adapter.HostCodex:      {"OPENAI_API_KEY": true, "OPENAI_BASE_URL": true, "CODEX_API_KEY": true, "CODEX_ACCESS_TOKEN": true},
}

func baseLaunchEnv(hostID string, getenv func(string) string) []string {
	if getenv == nil {
		return filterParentEnv(hostID, os.Environ())
	}
	out := make([]string, 0, len(baseEnvAllow)+len(hostAuthEnvAllow[hostID]))
	for _, allowed := range []map[string]bool{baseEnvAllow, hostAuthEnvAllow[hostID]} {
		for k := range allowed {
			if v := getenv(k); v != "" {
				out = append(out, k+"="+v)
			}
		}
	}
	return out
}

// overlayEnv replaces keys from extra so a per-run HOME wins over the parent HOME.
func overlayEnv(base, extra []string) []string {
	out := append([]string{}, base...)
	index := map[string]int{}
	for i, kv := range out {
		if k, _, ok := strings.Cut(kv, "="); ok {
			index[k] = i
		}
	}
	for _, kv := range extra {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if i, exists := index[k]; exists {
			out[i] = kv
			continue
		}
		index[k] = len(out)
		out = append(out, kv)
	}
	return out
}

// overlaySecretEnv adds Agent secrets to the launch environment. A key that
// launch already set to another value is a conflict, not a silent choice.
func overlaySecretEnv(base, secrets []string) ([]string, error) {
	out := append([]string{}, base...)
	current := map[string]string{}
	for _, kv := range out {
		if k, v, ok := strings.Cut(kv, "="); ok {
			current[k] = v
		}
	}
	for _, kv := range secrets {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			continue
		}
		if have, exists := current[k]; exists {
			if have != v {
				return nil, fmt.Errorf("environment %s is already set by the Host launch", k)
			}
			continue
		}
		current[k] = v
		out = append(out, kv)
	}
	return out, nil
}

func filterParentEnv(hostID string, parent []string) []string {
	out := make([]string, 0, len(baseEnvAllow)+len(hostAuthEnvAllow[hostID]))
	for _, kv := range parent {
		if k, _, ok := strings.Cut(kv, "="); ok && (baseEnvAllow[k] || hostAuthEnvAllow[hostID][k]) {
			out = append(out, kv)
		}
	}
	return out
}
