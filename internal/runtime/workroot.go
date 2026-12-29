package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

var (
	ErrWorkRootChanged  = errors.New("runtime: fixed work root changed after approval")
	ErrWorkRootEscape   = errors.New("runtime: work root escapes the home directory")
	ErrWorkRootProject  = errors.New("runtime: --project is only valid when work_root.mode is invocation")
	ErrWorkRootMissing  = errors.New("runtime: --project directory does not exist")
	ErrWorkRootNotDir   = errors.New("runtime: work root is not a directory")
	ErrWorkRootSymlink  = errors.New("runtime: work root resolves through a symlink outside the home directory")
	ErrWorkRootBadRel   = errors.New("runtime: path_from_home is not a home-relative archive path")
	ErrWorkRootNeedHome = errors.New("runtime: cannot resolve a fixed work root without a user home directory")
	ErrWorkRootNeedCwd  = errors.New("runtime: cannot resolve an invocation work root without a current directory")
)

// WorkRootResolution is the Host process directory for this check/run.
type WorkRootResolution struct {
	Mode    string
	Path    string
	Exists  bool
	Created bool
	home    string
	rel     string
}

// ResolveWorkRoot turns a System declaration into an absolute directory.
// projectFlag is the --project value; it is rejected for fixed mode.
func ResolveWorkRoot(decl decode.WorkRoot, projectFlag, cwd, userHome string) (WorkRootResolution, error) {
	if decl.Mode == "" {
		decl.Mode = decode.WorkRootInvocation
	}
	switch decl.Mode {
	case decode.WorkRootFixed:
		if projectFlag != "" {
			return WorkRootResolution{}, ErrWorkRootProject
		}
		return resolveFixed(decl.PathFromHome, userHome)
	case decode.WorkRootInvocation:
		return resolveInvocation(projectFlag, cwd)
	default:
		return WorkRootResolution{}, fmt.Errorf("runtime: unknown work_root.mode %q", decl.Mode)
	}
}

// ResolveRunWorkRoot reads the declaration from a resolved Agent.
func ResolveRunWorkRoot(run *space.ResolvedAgentRun, projectFlag, cwd, userHome string) (WorkRootResolution, error) {
	decl := decode.WorkRoot{Mode: decode.WorkRootInvocation}
	if run != nil {
		decl = run.WorkRoot
	}
	return ResolveWorkRoot(decl, projectFlag, cwd, userHome)
}

// EnsureWorkRoot uses the same physical path that check/run originally
// displayed. A new link must not redirect an already approved reservation.
func EnsureWorkRoot(res WorkRootResolution) (WorkRootResolution, error) {
	if res.Mode != decode.WorkRootFixed {
		st, err := os.Lstat(res.Path)
		if os.IsNotExist(err) {
			return res, ErrWorkRootMissing
		}
		if err != nil {
			return res, err
		}
		if !st.IsDir() {
			return res, ErrWorkRootNotDir
		}
		res.Exists = true
		return res, nil
	}
	fresh, err := recheckFixed(res)
	if err != nil || fresh.Exists {
		return fresh, err
	}
	// Walk the canonical path without following any newly introduced links.
	dir, err := openDirUnder(res.home, res.Path, 0o755)
	if err != nil {
		return res, err
	}
	defer dir.Close()
	fresh, err = recheckFixed(res)
	if err != nil {
		return res, err
	}
	if !fresh.Exists {
		return res, ErrWorkRootChanged
	}
	fresh.Created = true
	return fresh, nil
}

func recheckFixed(res WorkRootResolution) (WorkRootResolution, error) {
	fresh, err := resolveFixed(res.rel, res.home)
	if err != nil {
		return res, err
	}
	if fresh.home != res.home || fresh.Path != res.Path || (res.Exists && !fresh.Exists) {
		return res, ErrWorkRootChanged
	}
	return fresh, nil
}

func resolveFixed(rel, userHome string) (WorkRootResolution, error) {
	if userHome == "" {
		return WorkRootResolution{}, ErrWorkRootNeedHome
	}
	if err := checkPathFromHome(rel); err != nil {
		return WorkRootResolution{}, err
	}
	home, err := filepath.Abs(userHome)
	if err != nil {
		return WorkRootResolution{}, err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return WorkRootResolution{}, err
	}
	res := WorkRootResolution{Mode: decode.WorkRootFixed, home: home, rel: rel, Path: home}
	// Check every declared component. A missing suffix is safe to plan only
	// after its existing parent has been resolved inside the real home.
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		next := filepath.Join(res.Path, part)
		st, err := os.Lstat(next)
		if os.IsNotExist(err) {
			res.Path = filepath.Join(res.Path, filepath.Join(parts[i:]...))
			return res, nil
		}
		if err != nil {
			return WorkRootResolution{}, err
		}
		if st.Mode()&os.ModeSymlink != 0 {
			next, err = filepath.EvalSymlinks(next)
			if err != nil {
				return WorkRootResolution{}, err
			}
			if err := confinedToHome(next, home); err != nil {
				return WorkRootResolution{}, ErrWorkRootSymlink
			}
			st, err = os.Stat(next)
			if err != nil {
				return WorkRootResolution{}, err
			}
		}
		if !st.IsDir() {
			return WorkRootResolution{}, ErrWorkRootNotDir
		}
		res.Path = next
	}
	real, err := filepath.EvalSymlinks(res.Path)
	if err != nil {
		return WorkRootResolution{}, err
	}
	if err := confinedToHome(real, home); err != nil {
		return WorkRootResolution{}, err
	}
	res.Path = real
	res.Exists = true
	return res, nil
}

func resolveInvocation(projectFlag, cwd string) (WorkRootResolution, error) {
	raw := projectFlag
	if raw == "" {
		if cwd == "" {
			return WorkRootResolution{}, ErrWorkRootNeedCwd
		}
		raw = cwd
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return WorkRootResolution{}, err
	}
	abs = filepath.Clean(abs)
	st, err := os.Lstat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return WorkRootResolution{}, fmt.Errorf("%w: %s", ErrWorkRootMissing, abs)
		}
		return WorkRootResolution{}, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return WorkRootResolution{}, err
		}
		abs = target
		st, err = os.Stat(abs)
		if err != nil {
			return WorkRootResolution{}, err
		}
	}
	if !st.IsDir() {
		return WorkRootResolution{}, ErrWorkRootNotDir
	}
	return WorkRootResolution{Mode: decode.WorkRootInvocation, Path: abs, Exists: true}, nil
}

func checkPathFromHome(rel string) error {
	// Align with macOS directory names: '/' separates, ':' is reserved.
	// Backslash is a legal character in a macOS name, not a separator here.
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") ||
		strings.HasPrefix(rel, "~") || strings.ContainsRune(rel, 0) || strings.Contains(rel, ":") {
		return ErrWorkRootBadRel
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return ErrWorkRootBadRel
		}
	}
	return nil
}

func confinedToHome(abs, home string) error {
	rel, err := filepath.Rel(home, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return ErrWorkRootEscape
	}
	return nil
}

// Open each component relative to the directory already opened. This keeps
// concurrent changes to a parent symlink from redirecting mkdir or open.
func openDirUnder(base, dir string, mode os.FileMode) (*os.File, error) {
	rel, err := filepath.Rel(base, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, ErrPathEscape
	}
	current, err := os.Open(base)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return current, nil
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		path := filepath.Join(current.Name(), part)
		fd := int(current.Fd())
		const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
		next, err := unix.Openat(fd, part, flags, 0)
		if err == unix.ENOENT && mode != 0 {
			err = unix.Mkdirat(fd, part, uint32(mode.Perm()))
			if err == nil || err == unix.EEXIST {
				next, err = unix.Openat(fd, part, flags, 0)
			}
		}
		current.Close()
		if err != nil {
			return nil, &os.PathError{Op: "open directory", Path: path, Err: err}
		}
		current = os.NewFile(uintptr(next), path)
	}
	return current, nil
}
