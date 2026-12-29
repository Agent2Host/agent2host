package path

import (
	"os"
	"path/filepath"
	"testing"
)

// A second role must be checked too, in either order, without a second read.
func TestSnapshotChecksEveryRole(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "shared.json")
	load := func(body string, roles ...Role) (*Snapshot, error) {
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		fs, err := NewFS(dir, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s := NewSnapshot(fs)
		for _, role := range roles {
			if _, err := s.Load("shared.json", role); err != nil {
				return s, err
			}
		}
		return s, nil
	}
	const bad = `{"type":"no-such-type"}`
	if _, err := load(bad, RoleAgentSpec, RoleOutputSchema); err == nil {
		t.Error("the second role was not checked")
	}
	if _, err := load(bad, RoleOutputSchema, RoleAgentSpec); err == nil {
		t.Error("the first role was not checked")
	}
	s, err := load("{}", RoleAgentSpec, RoleOutputSchema)
	if err != nil {
		t.Fatalf("valid reuse must pass: %v", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if raw, err := s.Load("shared.json", RoleOutputSchema); err != nil || string(raw) != "{}" {
		t.Fatalf("the file must be read once: %q %v", raw, err)
	}
}
