package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilterCheckEnvDropsSecretsAndAuth(t *testing.T) {
	got := filterCheckEnv([]string{
		"PATH=/usr/bin",
		"HOME=/home/u",
		"OPENAI_API_KEY=secret",
		"ANTHROPIC_API_KEY=secret",
		"KIRO_API_KEY=secret",
		"A2H_TEST_TOKEN=secret",
		"AWS_SECRET_ACCESS_KEY=secret", "LC_API_KEY=secret",
		"LC_TIME=C",
	})
	joined := strings.Join(got, "\n")
	for _, want := range []string{"PATH=/usr/bin", "HOME=/home/u", "LC_TIME=C"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	for _, bad := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "KIRO_API_KEY", "A2H_TEST_TOKEN", "AWS_SECRET_ACCESS_KEY", "LC_API_KEY"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("check env must not inherit %s: %v", bad, got)
		}
	}
}

func TestDefaultVersionUsesMinimalEnv(t *testing.T) {
	dir := t.TempDir()
	dump := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "host")
	body := "#!/bin/sh\nenv > \"" + dump + "\"\necho 1.2.3\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2H_TEST_TOKEN", "should-not-appear")
	t.Setenv("OPENAI_API_KEY", "host-secret")
	ver, err := defaultVersion(script)
	if err != nil {
		t.Fatal(err)
	}
	if ver != "1.2.3" {
		t.Fatalf("version %q", ver)
	}
	got, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	if strings.Contains(text, "A2H_TEST_TOKEN") || strings.Contains(text, "OPENAI_API_KEY") || strings.Contains(text, "should-not-appear") || strings.Contains(text, "host-secret") {
		t.Fatalf("version subprocess inherited secrets:\n%s", text)
	}
	if !strings.Contains(text, "PATH=") {
		t.Fatalf("minimal env missing PATH:\n%s", text)
	}
}

func TestDefaultHelpUsesMinimalEnv(t *testing.T) {
	dir := t.TempDir()
	dump := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "host")
	body := "#!/bin/sh\nenv > \"" + dump + "\"\necho --help\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("A2H_TEST_TOKEN", "should-not-appear")
	t.Setenv("ANTHROPIC_API_KEY", "host-secret")
	if _, err := defaultHelp(script); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	if strings.Contains(text, "A2H_TEST_TOKEN") || strings.Contains(text, "ANTHROPIC_API_KEY") {
		t.Fatalf("help subprocess inherited secrets:\n%s", text)
	}
}
