package kiro

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

// kiroDeniedCommandMatches applies the documented CLI 2.x full-string rule:
// the pattern is a regex anchored with \A and \z.
func kiroDeniedCommandMatches(pattern, command string) bool {
	re, err := compileKiroDeniedCommand(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(command)
}

func compileKiroDeniedCommand(pattern string) (*regexp.Regexp, error) {
	return regexp.Compile(`\A(?:` + pattern + `)\z`)
}

func TestKiroDeniedNetworkCommandPatternsMatchGeneratedRules(t *testing.T) {
	patterns := kiroDeniedNetworkCommandPatterns()
	if len(patterns) == 0 {
		t.Fatal("expected denied command patterns")
	}
	for _, pattern := range patterns {
		if strings.Contains(pattern, "(?") {
			t.Fatalf("Kiro rejects look-around: %s", pattern)
		}
		if _, err := compileKiroDeniedCommand(pattern); err != nil {
			t.Fatalf("pattern %s: %v", pattern, err)
		}
	}

	matchAny := func(command string) bool {
		for _, pattern := range patterns {
			if kiroDeniedCommandMatches(pattern, command) {
				return true
			}
		}
		return false
	}

	mustMatch := []string{
		"curl",
		"curl https://example.invalid",
		"  curl\thttps://example.invalid  ",
		"/usr/bin/curl -I https://example.invalid",
		"/bin/wget https://example.invalid/file",
		"wget",
		"nc example.invalid 80",
		"/usr/local/bin/ncat --ssl example.invalid 443",
		"ncat",
		"/opt/homebrew/bin/curl https://example.invalid",
	}
	for _, command := range mustMatch {
		if !matchAny(command) {
			t.Fatalf("generated rules must deny %q", command)
		}
	}

	mustAllow := []string{
		"curling",
		"curlfoo",
		"wget2",
		"ncatfoo",
		"ncfoo",
		"echo curl https://example.invalid",
		"git curl",
		"^curl\\b",
	}
	for _, command := range mustAllow {
		if matchAny(command) {
			t.Fatalf("generated rules must not deny prefix or unrelated command %q", command)
		}
	}

	if kiroDeniedCommandMatches(`^curl\b`, "curl https://example.invalid") {
		t.Fatal("legacy ^curl\\b must not be treated as matching curl with arguments")
	}
	if !kiroDeniedCommandMatches(`curl`, "curl") {
		t.Fatal("full-string match must accept the bare command")
	}
	if kiroDeniedCommandMatches(`curl`, "curl https://example.invalid") {
		t.Fatal("full-string match must not treat a bare name as matching arguments")
	}
}

func TestKiroToolsSettingsNetworkDenyKeepsShellAsk(t *testing.T) {
	deny := "deny"
	run := &space.ResolvedAgentRun{
		Permissions: &decode.Permissions{Network: &decode.NetworkPermissions{Default: &deny}},
	}
	settings := kiroToolsSettings(run)
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if !strings.Contains(body, `"denyByDefault":false`) {
		t.Fatalf("shell ask floor must stay: %s", body)
	}
	bash, _ := settings["shell"].(map[string]any)
	got, _ := bash["deniedCommands"].([]string)
	if len(got) == 0 {
		t.Fatal("network deny must project deniedCommands")
	}
	allow := "allow"
	run.Permissions.Network.Default = &allow
	allowed := kiroToolsSettings(run)
	allowedBash, _ := allowed["shell"].(map[string]any)
	if _, ok := allowedBash["deniedCommands"]; ok {
		t.Fatal("network allow must not project deniedCommands")
	}
}
