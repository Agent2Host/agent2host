package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/source/decode"
	srcpath "github.com/agent2host/agent2host/internal/source/path"
	"github.com/agent2host/agent2host/internal/source/rule"
)

func TestResolveWorkRootInvocationCwd(t *testing.T) {
	cwd := t.TempDir()
	got, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootInvocation}, "", cwd, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := realPath(t, cwd); got.Path != want {
		t.Fatalf("path %q want %q", got.Path, want)
	}
	if got.Mode != decode.WorkRootInvocation || !got.Exists {
		t.Fatalf("%+v", got)
	}
}

func TestResolveWorkRootInvocationProject(t *testing.T) {
	dir := t.TempDir()
	got, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootInvocation}, dir, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if want := realPath(t, dir); got.Path != want {
		t.Fatalf("path %q want %q", got.Path, want)
	}
}

func realPath(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// The Host reports its folder without links. A path with one in the middle, on
// macOS for example /tmp, did not match the rules and the trust list.
func TestResolveWorkRootInvocationHasNoLinks(t *testing.T) {
	base := realPath(t, t.TempDir())
	project := filepath.Join(base, "real", "project")
	file := filepath.Join(project, "file")
	mustWriteFile(t, file, []byte("x"))
	for name, target := range map[string]string{
		"parent": filepath.Join(base, "real"),
		"leaf":   project,
		"broken": filepath.Join(base, "missing"),
		"file":   file,
	} {
		if err := os.Symlink(target, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		given string
		want  error
	}{
		{"parent/project", nil},
		{"leaf", nil},
		{"real/project", nil},
		{"broken", ErrWorkRootMissing},
		{"real/other", ErrWorkRootMissing},
		{"file", ErrWorkRootNotDir},
		{"real/project/file", ErrWorkRootNotDir},
	} {
		for _, flag := range []bool{true, false} {
			given, cwd := filepath.Join(base, tc.given), t.TempDir()
			if !flag {
				given, cwd = "", given
			}
			got, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootInvocation}, given, cwd, t.TempDir())
			if !errors.Is(err, tc.want) {
				t.Errorf("%s: %v, want %v", tc.given, err, tc.want)
			}
			if tc.want == nil && got.Path != project {
				t.Errorf("%s: path %q, want %q", tc.given, got.Path, project)
			}
		}
	}
}

// These folders hold logins and the files of sessions. A System that names one
// of them would copy it into the registry.
func TestSourceMayNotNameAgent2HostFolders(t *testing.T) {
	home := t.TempDir()
	check := func(folder string) error {
		root := filepath.Join(home, folder)
		mustWriteFile(t, filepath.Join(root, "note.md"), []byte("x"))
		fsys, err := srcpath.NewFS(root, home)
		if err != nil {
			t.Fatal(err)
		}
		_, err = fsys.CheckDeclared("note.md", srcpath.RoleOther)
		return err
	}
	for _, folder := range []string{adapter.AuthProfilesDirName, adapter.HostAuthDirName, runsDirName, quarantineDirName, recordsDirName} {
		if err := check(folder); rule.ID(err) != "SRC-PATH-HARD-DENY" {
			t.Errorf("%s: %v", folder, err)
		}
		if err := check(filepath.Join(folder, "deeper", "folder")); rule.ID(err) != "SRC-PATH-HARD-DENY" {
			t.Errorf("below %s: %v", folder, err)
		}
		if err := check(folder + "-of-the-user"); err != nil {
			t.Errorf("a folder with a similar name: %v", err)
		}
	}
	if err := check("systems/records"); err != nil {
		t.Errorf("the same name in another folder: %v", err)
	}
}

func TestResolveWorkRootFixedRejectsProject(t *testing.T) {
	home := t.TempDir()
	_, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/Events"}, home, home, home)
	if !errors.Is(err, ErrWorkRootProject) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveWorkRootFixedCreatesUnderHome(t *testing.T) {
	home := t.TempDir()
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		realHome = home
	}
	got, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/Crossroads/Events"}, "", t.TempDir(), home)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(realHome, "Desktop", "Crossroads", "Events")
	if got.Path != want {
		t.Fatalf("path %q want %q", got.Path, want)
	}
	if got.Exists {
		t.Fatal("must not exist yet")
	}
	ensured, err := EnsureWorkRoot(got)
	if err != nil {
		t.Fatal(err)
	}
	if !ensured.Created || !ensured.Exists {
		t.Fatalf("%+v", ensured)
	}
	st, err := os.Stat(want)
	if err != nil || !st.IsDir() {
		t.Fatalf("created: %v %v", st, err)
	}
}

func TestResolveWorkRootFixedAllowsMacDirectoryNames(t *testing.T) {
	home := t.TempDir()
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		realHome = home
	}
	got, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/Tech@Crossroads/Events"}, "", t.TempDir(), home)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(realHome, "Desktop", "Tech@Crossroads", "Events")
	if got.Path != want {
		t.Fatalf("path %q want %q", got.Path, want)
	}
}

func TestResolveWorkRootFixedRejectsColon(t *testing.T) {
	home := t.TempDir()
	_, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/foo:bar"}, "", t.TempDir(), home)
	if !errors.Is(err, ErrWorkRootBadRel) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveWorkRootFixedRejectsDotDot(t *testing.T) {
	home := t.TempDir()
	_, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/../secret"}, "", t.TempDir(), home)
	if !errors.Is(err, ErrWorkRootBadRel) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveWorkRootFixedRejectsEscapingSymlink(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(home, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	_, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "escape"}, "", t.TempDir(), home)
	if !errors.Is(err, ErrWorkRootSymlink) && !errors.Is(err, ErrWorkRootEscape) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveWorkRootFixedRejectsEscapingParentSymlink(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.Mkdir(filepath.Join(outside, "Events"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(home, "Desktop")); err != nil {
		t.Fatal(err)
	}
	_, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/Events"}, "", t.TempDir(), home)
	if !errors.Is(err, ErrWorkRootSymlink) && !errors.Is(err, ErrWorkRootEscape) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveWorkRootFixedRejectsEscapingParentForMissingPath(t *testing.T) {
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(home, "Desktop")); err != nil {
		t.Fatal(err)
	}
	_, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/Events"}, "", t.TempDir(), home)
	if !errors.Is(err, ErrWorkRootSymlink) && !errors.Is(err, ErrWorkRootEscape) {
		t.Fatalf("got %v", err)
	}
}

func TestEnsureWorkRootRechecksSwappedParentSymlink(t *testing.T) {
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, "Desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveWorkRoot(decode.WorkRoot{Mode: decode.WorkRootFixed, PathFromHome: "Desktop/Events"}, "", t.TempDir(), home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(home, "Desktop")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(home, "Desktop")); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureWorkRoot(got); !errors.Is(err, ErrWorkRootSymlink) && !errors.Is(err, ErrWorkRootEscape) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "Events")); err == nil {
		t.Fatal("must not create a work root outside the home directory")
	}
}

func TestEnsureInvocationMissing(t *testing.T) {
	_, err := EnsureWorkRoot(WorkRootResolution{Mode: decode.WorkRootInvocation, Path: filepath.Join(t.TempDir(), "nope")})
	if !errors.Is(err, ErrWorkRootMissing) {
		t.Fatalf("got %v", err)
	}
}

func TestNilDeclIsInvocation(t *testing.T) {
	cwd := t.TempDir()
	got, err := ResolveWorkRoot(decode.WorkRoot{}, "", cwd, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != decode.WorkRootInvocation {
		t.Fatalf("%+v", got)
	}
}

func TestFixedRootCannotChangeAfterAuthorization(t *testing.T) {
	for _, existing := range []bool{false, true} {
		home, external := t.TempDir(), t.TempDir()
		inside := filepath.Join(home, "inside")
		if err := os.Mkdir(inside, 0o755); err != nil {
			t.Fatal(err)
		}
		if existing {
			for _, dir := range []string{inside, external} {
				if err := os.Mkdir(filepath.Join(dir, "notes"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		}
		alias := filepath.Join(home, "alias")
		if err := os.Symlink(inside, alias); err != nil {
			t.Fatal(err)
		}
		root, err := resolveFixed("alias/notes", home)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(external, alias); err != nil {
			t.Fatal(err)
		}
		if _, err := EnsureWorkRoot(root); !errors.Is(err, ErrWorkRootSymlink) {
			t.Fatalf("swapped parent accepted: %v", err)
		}
		if !existing {
			if _, err := os.Stat(filepath.Join(external, "notes")); !os.IsNotExist(err) {
				t.Fatal("created outside home")
			}
		}
	}
}
