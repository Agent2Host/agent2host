package adapter

import (
	"strings"
	"testing"
)

func TestCodexConfigCLIOverridesFilesystemInlineTable(t *testing.T) {
	raw := []byte(`
default_permissions = "a2h"
approval_policy = "on-request"

[permissions.a2h]
description = "Agent2Host per-run Codex permission profile"
extends = ":read-only"

[permissions.a2h.filesystem]
":minimal" = "read"
":workspace_roots" = "write"
":tmpdir" = "read"

[permissions.a2h.filesystem."/tmp/quoted path"]
write = false

[permissions.a2h.network]
enabled = false
`)
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(overrides, "\n")
	if strings.Contains(joined, `.filesystem."`) {
		t.Fatalf("quoted dotted filesystem keys must not appear in -c args:\n%s", joined)
	}
	var fsPair string
	for i := 0; i < len(overrides); i++ {
		if overrides[i] == "-c" && i+1 < len(overrides) && strings.HasPrefix(overrides[i+1], "permissions.a2h.filesystem=") {
			fsPair = overrides[i+1]
		}
	}
	if fsPair == "" {
		t.Fatalf("missing filesystem inline table: %v", overrides)
	}
	if !strings.Contains(fsPair, `":minimal"="read"`) || !strings.Contains(fsPair, `":workspace_roots"="write"`) || !strings.Contains(fsPair, `":tmpdir"="read"`) {
		t.Fatalf("filesystem permissions lost: %s", fsPair)
	}
	if !strings.Contains(fsPair, `"/tmp/quoted path"={write=false}`) {
		t.Fatalf("nested filesystem table missing: %s", fsPair)
	}
	parsed, err := ParseTOMLMap([]byte("filesystem = " + strings.TrimPrefix(fsPair, "permissions.a2h.filesystem=")))
	if err != nil {
		t.Fatal(err)
	}
	fs, ok := TOMLTable(parsed, "filesystem")
	if !ok {
		t.Fatal("inline table did not parse")
	}
	if got, _ := TOMLString(fs, ":minimal"); got != "read" {
		t.Fatalf(":minimal %q", got)
	}
	nested, ok := TOMLTable(fs, "/tmp/quoted path")
	if !ok {
		t.Fatal("nested path table missing after parse")
	}
	if write, ok := TOMLBool(nested, "write"); !ok || write {
		t.Fatalf("nested write %v %v", write, ok)
	}
}

func TestCodexConfigCLIOverridesDeterministicAndEscapes(t *testing.T) {
	raw := []byte(`
note = "say \"hi\""

[permissions.a2h.filesystem]
":workspace_roots" = "read"
":minimal" = "read"
`)
	first, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	second, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(first, "\n") != strings.Join(second, "\n") {
		t.Fatalf("overrides must be deterministic:\n%v\n%v", first, second)
	}
	joined := strings.Join(first, " ")
	if !strings.Contains(joined, `note="say \"hi\""`) {
		t.Fatalf("escaped string missing: %v", first)
	}
	if !strings.Contains(joined, `permissions.a2h.filesystem={":minimal"="read",":workspace_roots"="read"}`) {
		t.Fatalf("sorted inline table missing: %v", first)
	}
}

func TestCodexLaunchHasOverridesDetectsMismatch(t *testing.T) {
	raw := []byte("[permissions.a2h.filesystem]\n\":minimal\" = \"read\"\n")
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	good := append([]string{"--ask-for-approval", "on-request"}, overrides...)
	if !CodexLaunchHasOverrides(good, overrides) {
		t.Fatal("matching launch args must pass")
	}
	verified, err := CodexVerifiedLaunchOverrides(good, overrides)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(verified, "\n") != strings.Join(overrides, "\n") {
		t.Fatalf("verified overrides %v want %v", verified, overrides)
	}
	bad := []string{"-c", `permissions.a2h.filesystem.":minimal"="read"`}
	if CodexLaunchHasOverrides(bad, overrides) {
		t.Fatal("quoted dotted filesystem keys must not count as the inline table")
	}
}

func TestCodexLaunchHasOverridesRejectsBypasses(t *testing.T) {
	raw := []byte("default_permissions = \"a2h\"\napproval_policy = \"on-request\"\n\n[permissions.a2h.filesystem]\n\":minimal\" = \"read\"\n\":workspace_roots\" = \"write\"\n\n[permissions.a2h.network]\nenabled = false\n")
	overrides, err := CodexConfigCLIOverrides(raw)
	if err != nil {
		t.Fatal(err)
	}
	base := append([]string{"--ask-for-approval", "on-request", "--add-dir", "$A2H_WORKDIR"}, overrides...)
	cases := []struct {
		name string
		args []string
	}{
		{name: "extra network enable", args: append(append([]string{}, base...), "-c", "permissions.a2h.network.enabled=true")},
		{name: "wrong minimal subkey", args: replaceOverridePair(base, "permissions.a2h.filesystem=", "-c", `permissions.a2h.filesystem.":minimal"="write"`)},
		{name: "standalone -c", args: append(append([]string{}, base...), "-c")},
		{name: "config alias", args: append(append([]string{}, base...), "--config", "permissions.a2h.network.enabled=true")},
		{name: "config equals alias", args: append(append([]string{}, base...), "--config=permissions.a2h.network.enabled=true")},
		{name: "compact -cKEY=VALUE", args: append(append([]string{}, base...), "-cpermissions.a2h.network.enabled=true")},
		{name: "compact -c=KEY=VALUE", args: append(append([]string{}, base...), "-c=permissions.a2h.network.enabled=true")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if CodexLaunchHasOverrides(tc.args, overrides) {
				t.Fatalf("bypass must fail: %v", tc.args)
			}
			if _, err := CodexVerifiedLaunchOverrides(tc.args, overrides); err == nil {
				t.Fatal("verified overrides must reject bypass")
			}
		})
	}
}

func replaceOverridePair(args []string, prefix string, replacement ...string) []string {
	out := make([]string, 0, len(args)+len(replacement))
	skip := false
	replaced := false
	for i := 0; i < len(args); i++ {
		if skip {
			skip = false
			continue
		}
		if !replaced && args[i] == "-c" && i+1 < len(args) && strings.HasPrefix(args[i+1], prefix) {
			out = append(out, replacement...)
			skip = true
			replaced = true
			continue
		}
		out = append(out, args[i])
	}
	return out
}
