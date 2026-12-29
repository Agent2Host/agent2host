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
	return kiroGuard(WriteGuardCommand, WorkingDirToken)
}

// CodeGuardCommand is the hidden a2h command behind KiroCodeGuard.
const CodeGuardCommand = "kiro-code-guard"

// KiroCodeGuard is the hook command for Kiro's code tool when the Agent has no
// write access. The tool can also change files, and Kiro only asks about that.
func KiroCodeGuard() string {
	if command, ok := kiroGuard(CodeGuardCommand); ok {
		return command
	}
	return BlockingHook("this Agent has no write access.")
}

// BlockingHook is a hook command that stops every call of a tool.
func BlockingHook(reason string) string {
	return ShellJoin([]string{"echo", "Agent2Host blocked this tool: " + reason}) + " >&2; exit 2"
}

func kiroGuard(args ...string) (command string, ok bool) {
	exe, err := os.Executable()
	if err != nil || !filepath.IsAbs(exe) {
		return "", false
	}
	return ShellJoin(append([]string{"/bin/sh", "-c", `"$@" || exit 2`, "a2h-guard", exe}, args...)), true
}

// kiroCodeReads are the operations of Kiro's code tool that change no file.
var kiroCodeReads = []string{
	"search_symbols", "lookup_symbols", "find_references", "goto_definition",
	"get_document_symbols", "get_diagnostics", "get_hover", "get_completions",
	"get_code_actions", "initialize_workspace", "pattern_search",
	"generate_codebase_overview", "search_codebase_map",
}

// CheckGuardedCode reads one Kiro preToolUse payload of the code tool and
// returns an error unless the operation only reads.
func CheckGuardedCode(payload []byte) error {
	var call struct {
		Input struct {
			Operation string `json:"operation"`
		} `json:"tool_input"`
	}
	if err := json.Unmarshal(payload, &call); err != nil {
		return fmt.Errorf("unreadable tool call: %w", err)
	}
	if !StringSetContains(kiroCodeReads, call.Input.Operation) {
		return fmt.Errorf("this Agent has no write access, and the operation %q can change files", call.Input.Operation)
	}
	return nil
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
