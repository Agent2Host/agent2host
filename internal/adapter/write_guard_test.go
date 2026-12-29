package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckGuardedWrite(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, out := filepath.Join(base, "proj"), filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "sub"), filepath.Join(out, "deep"), root + "-twin"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"link": out, "rel": "../outside", "file": filepath.Join(out, "new.txt"),
		"inner": "sub", "deep": filepath.Join(out, "deep"), "loop": "loop",
	} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		ok   bool
	}{
		{"a.txt", true},
		{"./sub/new/deep.txt", true},
		{"sub/../b.txt", true},
		{"..notes.txt", true},
		{"inner/c.txt", true},
		{root + "/d.txt", true},
		{alias + "/e.txt", true},
		// Plainly outside: Kiro asks the user.
		{out + "/x.txt", true},
		{root + "-twin/x.txt", true},
		{"../outside/x.txt", false},
		{root + "/../outside/x.txt", false},
		{"link/x.txt", false},
		{"rel/x.txt", false},
		{"file", false},
		{"deep/../x.txt", false},
		{"loop/x.txt", false},
		{"", false},
	} {
		raw, _ := json.Marshal(map[string]any{"cwd": root, "tool_name": "fs_write", "tool_input": map[string]any{"path": tc.path}})
		for _, r := range []string{root, alias} {
			if err := CheckGuardedWrite(r, raw); (err == nil) != tc.ok {
				t.Errorf("root %s path %q: %v", filepath.Base(r), tc.path, err)
			}
		}
	}
	for _, raw := range []string{"", "{}", "[]", `{"tool_input":{"path":"a"}}`} {
		if CheckGuardedWrite(root, []byte(raw)) == nil {
			t.Errorf("payload %q must be refused", raw)
		}
	}
}

func TestKiroWriteGuardCommand(t *testing.T) {
	cmd, ok := KiroWriteGuard()
	if !ok || !strings.Contains(cmd, WriteGuardCommand) || !strings.Contains(cmd, "exit 2") {
		t.Fatalf("%v %q", ok, cmd)
	}
}
