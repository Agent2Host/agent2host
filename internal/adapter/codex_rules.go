package adapter

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"
)

// CodexRules records possible command grants. Only the origins and a digest
// may leave preflight. A command prefix can contain private arguments.
type CodexRules struct {
	User        bool   `json:"user,omitempty"`
	Project     bool   `json:"project,omitempty"`
	System      bool   `json:"system,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Codex reads rules beside each active configuration layer. Project trust
// may be granted inside Codex, so include project layers before trust too.
// Unlike hooks, rules do not inherit the main checkout in a linked worktree.
func codexRules(in PreflightInput, system string) (CodexRules, error) {
	var result CodexRules
	var files []string
	remaining := maxHostFile
	scan := func(dir string, origin *bool) error {
		paths, err := codexRulePaths(filepath.Join(dir, "rules"))
		if err != nil || len(files)+len(paths) > maxCodexRuleEntries {
			return fmt.Errorf("%w: cannot check Codex rules in %s. Check directory access and size", ErrSessionConflict, dir)
		}
		for _, path := range paths {
			raw, err := readCodexRule(path, remaining)
			if err != nil {
				return fmt.Errorf("%w: cannot check Codex rules in %s. Check file access and size", ErrSessionConflict, dir)
			}
			remaining -= len(raw)
			if codexRuleMayAllow(raw) {
				*origin = true
			}
			// Restrictive rules can override grants. Bind those too, even
			// if they are in another layer, so removing one stops startup.
			files = append(files, Fingerprint(path, string(raw)))
		}
		return nil
	}
	if err := scan(system, &result.System); err != nil {
		return CodexRules{}, err
	}
	home := realDir(in.UserHome)
	var userDir string
	if home != "" {
		userDir = realDir(filepath.Join(home, ".codex"))
		if err := scan(userDir, &result.User); err != nil {
			return CodexRules{}, err
		}
	}
	for _, root := range codexProjectDirs(in.WorkRoot, home) {
		dir := filepath.Join(root, ".codex")
		if realDir(dir) != userDir {
			if err := scan(dir, &result.Project); err != nil {
				return CodexRules{}, err
			}
		}
	}
	if result.User || result.Project || result.System {
		result.Fingerprint = Fingerprint(files...)
	}
	return result, nil
}

const maxCodexRuleEntries = 4096

// Match Codex 0.180.0's non-recursive collection of regular *.rules files.
// Do not open individual symlinks, devices or pipes. Bound both the number
// of directory entries and the total file bytes across all layers.
func codexRulePaths(dir string) ([]string, error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(maxCodexRuleEntries + 1)
	if err != nil && err != io.EOF || len(entries) > maxCodexRuleEntries {
		return nil, ErrSessionConflict
	}
	var paths []string
	for _, entry := range entries {
		name := entry.Name()
		if name != ".rules" && filepath.Ext(name) == ".rules" && entry.Type().IsRegular() {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func readCodexRule(path string, remaining int) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > int64(remaining) {
		return nil, ErrSessionConflict
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(remaining)+1))
	if err != nil || len(raw) > remaining {
		return nil, ErrSessionConflict
	}
	return raw, nil
}

// Never evaluate Starlark. Recognize only empty files, comments, and simple
// literal prefix_rule calls that explicitly ask or forbid. A missing decision
// defaults to allow. Treat expressions and unfamiliar syntax as possible grants.
const (
	ruleSpace      = `(?:\s|#[^\r\n]*(?:\r?\n|\z))*`
	ruleString     = `(?:"[^"\\\r\n]*"|'[^'\\\r\n]*')`
	ruleValue      = `(?:` + ruleSpace + `(?:` + ruleString + `|[\[\],]))+` + ruleSpace
	ruleArg        = `(?:pattern|justification|match|not_match)` + ruleSpace + `=` + ruleValue
	ruleComma      = `,` + ruleSpace
	restrictedCall = `prefix_rule` + ruleSpace + `\(` + ruleSpace +
		`(?:` + ruleArg + ruleComma + `)*decision` + ruleSpace + `=` + ruleSpace +
		`(?:"(?:prompt|forbidden)"|'(?:prompt|forbidden)')` + ruleSpace +
		`(?:` + ruleComma + ruleArg + `)*(?:` + ruleComma + `)?\)` + ruleSpace
)

var (
	onlyRuleComments    = regexp.MustCompile(`\A` + ruleSpace + `\z`)
	onlyRestrictedRules = regexp.MustCompile(`\A` + ruleSpace + `(?:` + restrictedCall + `)*\z`)
)

func codexRuleMayAllow(raw []byte) bool {
	// A long string must never be mistaken for adjacent simple literals.
	if bytes.Contains(raw, []byte(`"""`)) || bytes.Contains(raw, []byte("'''")) {
		return !onlyRuleComments.Match(raw)
	}
	return !onlyRestrictedRules.Match(raw)
}
