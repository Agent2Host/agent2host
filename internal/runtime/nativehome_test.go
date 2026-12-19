package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureNativeHomeCreatesMissingDirectory(t *testing.T) {
	home := filepath.Join(t.TempDir(), ".codex")
	if err := ensureNativeHome(Prepared{NativeHome: home}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.IsDir() {
		t.Fatal("native host home must be a directory")
	}
}

func TestEnsureNativeHomeRejectsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".codex")
	if err := os.WriteFile(path, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ensureNativeHome(Prepared{NativeHome: path}); err == nil {
		t.Fatal("file native host home must be rejected")
	}
}
