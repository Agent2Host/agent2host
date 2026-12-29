package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"golang.org/x/sys/unix"
)

type resolvedSecrets struct {
	env     []string
	omitted []string
	values  map[string]string
}

func resolveSecrets(refs []adapter.SecretRef, getenv func(string) string) (resolvedSecrets, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	out := resolvedSecrets{values: map[string]string{}}
	omitted, inEnv := map[string]bool{}, map[string]bool{}
	for _, ref := range refs {
		if ref.Name == "" {
			continue
		}
		v := getenv(ref.Name)
		if adapter.LaunchProtectedEnv(ref.Name) {
			if ref.Required {
				return resolvedSecrets{}, fmt.Errorf("%w: required environment %s conflicts with a protected launch key", ErrMissingSecret, ref.Name)
			}
			v = ""
		}
		if v == "" {
			if ref.Required {
				return resolvedSecrets{}, fmt.Errorf("%w: %s", ErrMissingSecret, ref.Name)
			}
			if !omitted[ref.Name] {
				omitted[ref.Name] = true
				out.omitted = append(out.omitted, ref.Name)
			}
			continue
		}
		out.values[ref.Name] = v
		// Several consumers may share a name. The Host process gets it once,
		// and only if one of them asks for process delivery.
		if !inEnv[ref.Name] && (adapter.HostProcessConsumer(ref.Consumer) || ref.DeliverProcessEnv) {
			inEnv[ref.Name] = true
			out.env = append(out.env, ref.Name+"="+v)
		}
	}
	return out, nil
}

// overlaySecrets fills secret slots by walking JSON string fields that hold
// placeholders. It does not whole-file string-replace. Omitted optional names
// remove the env entry that still holds their placeholder.
func overlaySecrets(p Prepared, plan adapter.NativeProjectionPlan, values map[string]string, omitted []string) error {
	omit := map[string]bool{}
	for _, n := range omitted {
		omit[n] = true
	}
	for _, f := range plan.Files {
		if !adapter.SecretOverlayAllowed(f.Class) {
			continue
		}
		if !bytes.Contains(f.Content, []byte(adapter.SecretPlaceholderPrefix)) {
			continue
		}
		root, err := rootFor(p, f.Class)
		if err != nil {
			return err
		}
		dest, err := joinUnder(root, f.RelPath)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(dest)
		if err != nil {
			return err
		}
		var out []byte
		if bytes.Contains(body, []byte("{")) && (bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) || bytes.HasPrefix(bytes.TrimSpace(body), []byte("["))) {
			out, err = overlayJSONSecretSlots(body, values, omit)
			if err != nil {
				return fmt.Errorf("overlay %s: %w", f.RelPath, err)
			}
		} else if strings.HasSuffix(strings.ToLower(f.RelPath), ".toml") {
			out = overlayTOMLSecretSlots(body, values, omit)
		} else {
			out = overlayPlainSecretSlots(body, values, omit)
		}
		if err := os.WriteFile(dest, out, secretFileMode(f)); err != nil {
			return err
		}
	}
	return nil
}

// secretFileMode keeps a System-local command runnable across overlay/wipe
// rewrites while staying owner-only for secret-bearing files.
func secretFileMode(f adapter.ProjectionFile) os.FileMode {
	if f.Executable {
		return 0o700
	}
	return 0o600
}

func overlayJSONSecretSlots(body []byte, values map[string]string, omit map[string]bool) ([]byte, error) {
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if err := walkSecretSlots(doc, values, omit); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// overlayTOMLSecretSlots replaces whole quoted placeholders with QuoteTOMLString(value).
// Plain byte-replace of the placeholder alone would let " or newlines break/inject config.toml.
func overlayTOMLSecretSlots(body []byte, values map[string]string, omit map[string]bool) []byte {
	out := body
	replace := func(name, val string, drop bool) {
		quotedPh := []byte(adapter.QuoteTOMLString(adapter.SecretPlaceholder(name)))
		if bytes.Contains(out, quotedPh) {
			if drop {
				out = bytes.ReplaceAll(out, quotedPh, []byte(`""`))
				return
			}
			out = bytes.ReplaceAll(out, quotedPh, []byte(adapter.QuoteTOMLString(val)))
			return
		}
		// Legacy: placeholder already inside quotes without re-quoting the slot.
		ph := []byte(adapter.SecretPlaceholder(name))
		if !bytes.Contains(out, ph) {
			return
		}
		if drop {
			out = bytes.ReplaceAll(out, ph, nil)
			return
		}
		inner := adapter.QuoteTOMLString(val)
		// QuoteTOMLString includes surrounding quotes; strip them for in-quote replace.
		if len(inner) >= 2 && inner[0] == '"' {
			inner = inner[1 : len(inner)-1]
		}
		out = bytes.ReplaceAll(out, ph, []byte(inner))
	}
	for name, val := range values {
		replace(name, val, omit[name])
	}
	for name := range omit {
		if _, ok := values[name]; ok {
			continue
		}
		replace(name, "", true)
	}
	return out
}

func overlayPlainSecretSlots(body []byte, values map[string]string, omit map[string]bool) []byte {
	out := body
	for name, val := range values {
		ph := []byte(adapter.SecretPlaceholder(name))
		if !bytes.Contains(out, ph) {
			continue
		}
		if omit[name] {
			out = bytes.ReplaceAll(out, ph, nil)
			continue
		}
		out = bytes.ReplaceAll(out, ph, []byte(val))
	}
	// Drop omitted placeholders that were never in values.
	for name := range omit {
		ph := []byte(adapter.SecretPlaceholder(name))
		out = bytes.ReplaceAll(out, ph, nil)
	}
	return out
}

func walkSecretSlots(v any, values map[string]string, omit map[string]bool) error {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			s, ok := val.(string)
			if !ok {
				if err := walkSecretSlots(val, values, omit); err != nil {
					return err
				}
				continue
			}
			if !strings.HasPrefix(s, adapter.SecretPlaceholderPrefix) {
				continue
			}
			name := strings.TrimPrefix(s, adapter.SecretPlaceholderPrefix)
			if omit[name] {
				delete(x, k)
				continue
			}
			real, ok := values[name]
			if !ok {
				delete(x, k)
				continue
			}
			x[k] = real
		}
	case []any:
		for _, el := range x {
			if err := walkSecretSlots(el, values, omit); err != nil {
				return err
			}
		}
	}
	return nil
}

// wipeSecrets restores Plan bytes for secret-bearing files, then removes any
// remaining secret values from those planned destinations only.
func wipeSecrets(p Prepared, plan adapter.NativeProjectionPlan, values map[string]string) error {
	for _, f := range plan.Files {
		root, err := rootFor(p, f.Class)
		if err != nil {
			return err
		}
		dest, err := joinUnder(root, f.RelPath)
		if err != nil {
			return err
		}
		real, err := plannedDirIsReal(p, root, filepath.Dir(dest))
		if err != nil {
			return err
		}
		if !real {
			continue
		}
		if bytes.Contains(f.Content, []byte(adapter.SecretPlaceholderPrefix)) {
			if err := replaceFile(dest, f.Content, secretFileMode(f)); err != nil {
				return err
			}
			continue
		}
		if err := scrubSecretValuesInFile(dest, values, secretFileMode(f)); err != nil {
			return err
		}
	}
	return nil
}

// plannedDirIsReal reports whether dir still exists below root without a link
// on the way. A session can replace a folder with a link to a user folder, and
// cleanup must not write there. The run directory itself is deleted later.
func plannedDirIsReal(p Prepared, root, dir string) (bool, error) {
	if rel, err := filepath.Rel(p.Root, dir); err == nil && filepath.IsLocal(rel) {
		root = p.Root
	}
	d, err := openDirUnder(root, dir, 0)
	switch {
	case err == nil:
		return true, d.Close()
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR), errors.Is(err, unix.ELOOP):
		return false, nil
	default:
		return false, err
	}
}

// minSecretScrubLen skips short values so wipe does not delete common
// substrings such as "dev" or "test" from unrelated planned files.
const minSecretScrubLen = 8

func scrubSecretValuesInFile(path string, values map[string]string, mode os.FileMode) error {
	if len(values) == 0 {
		return nil
	}
	// The session may have replaced a planned file. Never follow a link out of
	// the run directory.
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() {
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	changed := false
	for _, val := range values {
		if len(val) < minSecretScrubLen || !bytes.Contains(body, []byte(val)) {
			continue
		}
		body = bytes.ReplaceAll(body, []byte(val), nil)
		changed = true
	}
	if !changed {
		return nil
	}
	return replaceFile(path, body, mode)
}

// replaceFile writes a new file over path. Unlike WriteFile it does not write
// through a symlink left at path.
func replaceFile(path string, body []byte, mode os.FileMode) error {
	if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return os.WriteFile(path, body, mode)
}

// persistSecretBaselines stores placeholder Plan bytes so a later Prepare can
// restore after crash/kill before wipeSecrets runs. Restore skips runs that
// still hold a live.lock (concurrent Execute).
func persistSecretBaselines(p Prepared, plan adapter.NativeProjectionPlan) error {
	for _, f := range plan.Files {
		if !bytes.Contains(f.Content, []byte(adapter.SecretPlaceholderPrefix)) {
			continue
		}
		dest := filepath.Join(secretBaselineDir(p.Root), string(f.Class), f.RelPath)
		if err := os.MkdirAll(filepath.Dir(dest), runtimeDirMode); err != nil {
			return err
		}
		if err := os.WriteFile(dest, f.Content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func mergeLaunchEnv(launch, bind map[string]string) map[string]string {
	if len(launch) == 0 && len(bind) == 0 {
		return nil
	}
	out := make(map[string]string, len(launch)+len(bind))
	for k, v := range launch {
		out[k] = v
	}
	for k, v := range bind {
		out[k] = v
	}
	return out
}

func expandLaunchEnv(p Prepared, env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	out := make([]string, 0, len(env))
	for k, v := range env {
		if k == "" {
			continue
		}
		out = append(out, k+"="+expandTokens(p, v))
	}
	return out
}

func expandLaunchArgs(p Prepared, args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	for i, a := range args {
		// Codex reads the value after -c as TOML. Every other argument is a
		// plain string that no shell or parser touches.
		if i > 0 && args[i-1] == "-c" {
			out[i] = expandPaths(p, a, adapter.TOMLStringInterior)
			continue
		}
		out[i] = expandTokens(p, a)
	}
	return out
}

// expandPaths replaces path tokens in one pass, so a path that happens to
// contain token text is not expanded again. encode fits the value to the
// surrounding syntax; nil inserts it unchanged.
func expandPaths(p Prepared, s string, encode func(string) string) string {
	values := map[string]string{
		adapter.WorkspaceToken:   p.Workspace,
		adapter.PrivateToken:     p.Private,
		adapter.HomeToken:        p.Home,
		adapter.AuthProfileToken: p.AuthProfile,
		adapter.WorkingDirToken:  p.WorkingDir,
		adapter.UserHomeToken:    p.UserHome,
		adapter.RunIDToken:       p.RunID,
	}
	return adapter.ReplacePathTokens(s, func(token string, form adapter.TokenForm) (string, bool) {
		value := values[token]
		if token == adapter.UserHomeToken && value == "" {
			// Keep the token visible instead of pointing at the root directory.
			return "", false
		}
		switch form {
		case adapter.TokenShell:
			value = strings.ReplaceAll(value, "'", `'\''`)
		case adapter.TokenGlob:
			value = adapter.EscapeGlob(value)
		}
		if encode != nil {
			value = encode(value)
		}
		return value, true
	})
}

func expandTokens(p Prepared, s string) string {
	return expandPaths(p, s, nil)
}

// expandWorkspaceInFiles rewrites path tokens in Plan files after materialize
// so MCP/Hook local paths resolve under RunWorkspace while Host cwd stays
// ApprovedWorkingDirectory. Plans keep the token; disk gets absolute paths.
func expandWorkspaceInFiles(p Prepared, plan adapter.NativeProjectionPlan) error {
	for _, f := range plan.Files {
		if !bytes.Contains(f.Content, []byte("$A2H_")) {
			continue
		}
		root, err := rootFor(p, f.Class)
		if err != nil {
			return err
		}
		dest, err := joinUnder(root, f.RelPath)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(dest)
		if err != nil {
			return err
		}
		body = expandFilePaths(p, body, strings.HasSuffix(strings.ToLower(f.RelPath), ".toml"))
		if err := os.WriteFile(dest, body, secretFileMode(f)); err != nil {
			return err
		}
	}
	return nil
}

func expandFilePaths(p Prepared, body []byte, toml bool) []byte {
	var encode func(string) string
	if toml {
		encode = adapter.TOMLStringInterior
	} else if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(body) {
		// In valid JSON a token can only sit inside a string.
		encode = jsonStringInterior
	} else if head := adapter.FrontMatterLen(body); head > 0 {
		return []byte(expandFrontMatter(p, string(body[:head])) + expandPaths(p, string(body[head:]), nil))
	}
	return []byte(expandPaths(p, string(body), encode))
}

// expandFrontMatter treats a value written as JSON like any other JSON, so a
// path with a quote or backslash cannot break the role card.
func expandFrontMatter(p Prepared, head string) string {
	lines := strings.SplitAfter(head, "\n")
	for i, line := range lines {
		var encode func(string) string
		if _, value, ok := strings.Cut(line, ": "); ok && strings.HasPrefix(value, "[") && json.Valid([]byte(value)) {
			encode = jsonStringInterior
		}
		lines[i] = expandPaths(p, line, encode)
	}
	return strings.Join(lines, "")
}

func jsonStringInterior(s string) string {
	raw, err := json.Marshal(s)
	if err != nil || len(raw) < 2 {
		return s
	}
	return string(raw[1 : len(raw)-1])
}
