package runtime

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
)

// During a session the secret is in a file. Other accounts on the computer are
// often in the same group, so nothing in the run folder may be open to them.
func TestSessionFilesAreOnlyForTheirUser(t *testing.T) {
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	slot := []byte(`{"T":"` + adapter.SecretPlaceholder("T") + `","dir":"` + adapter.WorkspaceToken + `"}`)
	r := sampleReport()
	auth := mustAuth(r, adapter.Plans{
		Projection: adapter.NativeProjectionPlan{Files: []adapter.ProjectionFile{
			{RelPath: "host-config/mcp.json", Class: adapter.DestHostPrivate, Content: slot},
			{RelPath: "bin/server", Class: adapter.DestHostPrivate, Content: slot, Executable: true},
			{RelPath: "sops/a.sop.md", Class: adapter.DestProjection, Content: []byte("# SOP\n")},
			{RelPath: "hooks/a.sh", Class: adapter.DestProjection, Content: []byte("#!/bin/sh\n"), Executable: true},
		}},
		Launch: adapter.LaunchPlan{Executable: "/usr/bin/true", Secrets: []adapter.SecretRef{{Name: "T", Consumer: "/mcp_servers/db", Required: true}}},
	})
	seen := map[string]fs.FileMode{}
	_, err = Execute(p, auth, r, ExecOpts{
		Getenv: func(k string) string { return map[string]string{"T": crashedSecret, "PATH": "/usr/bin:/bin"}[k] },
		OnHostStarting: func() {
			err := filepath.WalkDir(p.Root, func(path string, e fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := e.Info()
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(p.Root, path)
				seen[rel] = info.Mode().Perm()
				return nil
			})
			if err != nil {
				t.Error(err)
			}
			if body, err := os.ReadFile(filepath.Join(p.Private, "host-config", "mcp.json")); err != nil || !strings.Contains(string(body), crashedSecret) {
				t.Errorf("the file must hold the secret now: %q %v", body, err)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]fs.FileMode{
		".":                            0o700,
		"private":                      0o700,
		"private/host-config":          0o700,
		"private/host-config/mcp.json": 0o600,
		"private/bin/server":           0o700,
		"secret-baseline":              0o700,
		"workspace":                    0o700,
		"workspace/hooks/a.sh":         0o700,
	} {
		if got, ok := seen[rel]; !ok || got != want {
			t.Errorf("%s: rights %#o, want %#o", rel, got, want)
		}
	}
	for rel, got := range seen {
		if got&0o077 != 0 {
			t.Errorf("%s: other accounts have rights: %#o", rel, got)
		}
	}
}

// Between the first write and the secret, the place of the file may hold a
// link or a file with wider rights. Neither may receive the secret.
func TestSecretGoesOnlyIntoANewFile(t *testing.T) {
	slot := []byte(`{"T":"` + adapter.SecretPlaceholder("T") + `"}`)
	for _, tc := range []struct {
		name string
		put  func(dest, outside string) error
	}{
		{"link", func(dest, outside string) error { return os.Symlink(outside, dest) }},
		{"second name", func(dest, outside string) error { return os.Link(outside, dest) }},
		{"wider rights", func(dest, _ string) error { return os.WriteFile(dest, slot, 0o644) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Prepare(t.TempDir(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			plan := adapter.NativeProjectionPlan{Files: []adapter.ProjectionFile{{RelPath: "mcp.json", Class: adapter.DestHostPrivate, Content: slot}}}
			dest, outside := filepath.Join(p.Private, "mcp.json"), filepath.Join(t.TempDir(), "outside.json")
			if err := os.WriteFile(outside, slot, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := tc.put(dest, outside); err != nil {
				t.Fatal(err)
			}
			if err := overlaySecrets(p, plan, map[string]string{"T": crashedSecret}, nil); err != nil {
				t.Fatal(err)
			}
			if body, err := os.ReadFile(outside); err != nil || strings.Contains(string(body), crashedSecret) {
				t.Errorf("the secret left the run folder: %q %v", body, err)
			}
			info, err := os.Lstat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode() != 0o600 {
				t.Errorf("mode %v, want a file with 0600", info.Mode())
			}
			if body, err := os.ReadFile(dest); err != nil || !strings.Contains(string(body), crashedSecret) {
				t.Errorf("the session file must hold the secret: %q %v", body, err)
			}
		})
	}
}
