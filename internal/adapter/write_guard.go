package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WriteGuardCommand is the hidden a2h command behind KiroWriteGuard.
const WriteGuardCommand = "kiro-write-guard"

// KiroWriteGuard is the hook command that checks each Kiro file write. Kiro
// allows a path by its text alone, so "../x" or a link inside the project would
// also be written without asking. Every failure exits 2, because Kiro runs the
// tool after any other exit status. ok is false when a2h cannot name its own
// program; writes must then keep asking.
func KiroWriteGuard() (command string, ok bool) {
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return "", false
	}
	return ShellJoin([]string{"/bin/sh", "-c", `"$@" || exit 2`, "a2h-write-guard", exe, WriteGuardCommand, WorkingDirToken}), true
}

// CheckGuardedWrite reads one Kiro preToolUse payload. It returns an error when
// the path looks like it is inside root but the file would land elsewhere. A
// path that is plainly outside passes, because Kiro asks the user about it.
func CheckGuardedWrite(root string, payload []byte) error {
	var call struct {
		CWD   string `json:"cwd"`
		Input struct {
			Path string `json:"path"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(payload, &call); err != nil {
		return fmt.Errorf("unreadable tool call: %w", err)
	}
	path := call.Input.Path
	if path == "" || !filepath.IsAbs(root) {
		return fmt.Errorf("the write names no path")
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsAbs(call.CWD) {
			return fmt.Errorf("the write has no working directory")
		}
		path = call.CWD + "/" + path
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	clean := filepath.Clean(path)
	if !pathWithin(root, clean) && !pathWithin(realRoot, clean) && !hasParentStep(path) {
		return nil
	}
	target, err := resolveWriteTarget(clean)
	if err != nil {
		return err
	}
	// "link/../x" names one file as text and another one when the link is
	// followed first, so both must be inside.
	walked, err := resolveWriteTarget(path)
	if err != nil {
		return err
	}
	if pathWithin(realRoot, target) && pathWithin(realRoot, walked) {
		return nil
	}
	return fmt.Errorf("%s leads outside the project folder. Use the full path %s so that the user can be asked", call.Input.Path, target)
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

func hasParentStep(path string) bool {
	return StringSetContains(strings.Split(path, "/"), "..")
}

// resolveWriteTarget follows links the way the system does, one step at a time.
// Steps that do not exist yet are kept, because a write may create them.
func resolveWriteTarget(path string) (string, error) {
	pending := strings.Split(path, "/")
	at := "/"
	for links := 0; len(pending) > 0; {
		step := pending[0]
		pending = pending[1:]
		switch step {
		case "", ".":
			continue
		case "..":
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, step)
		info, err := os.Lstat(next)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			at = next
			continue
		}
		if links++; links > 40 {
			return "", fmt.Errorf("too many links in %s", path)
		}
		link, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if filepath.IsAbs(link) {
			at = "/"
		}
		pending = append(strings.Split(link, "/"), pending...)
	}
	return at, nil
}
