package adapter

import (
	"fmt"
	"sort"
	"strings"
)

// CodexConfigCLIOverrides turns a generated session config into Codex -c flags
// so the user's ~/.codex stays in place. Parse failure is returned; callers
// must not start Codex without the session overrides.
//
// Codex 0.149.1 treats quotes inside a dotted -c key as key-name content, so
// permissions.<profile>.filesystem.":minimal" does not set the :minimal path.
// Tables whose keys are not TOML bare keys, including every filesystem table,
// are passed as one inline-table -c value instead.
func CodexConfigCLIOverrides(raw []byte) ([]string, error) {
	doc, err := ParseTOMLMap(raw)
	if err != nil {
		return nil, fmt.Errorf("codex: cannot build -c overrides: %w", err)
	}
	var pairs []string
	flattenTOMLOverrides("", doc, &pairs)
	sort.Strings(pairs)
	out := make([]string, 0, len(pairs)*2)
	for _, pair := range pairs {
		out = append(out, "-c", pair)
	}
	return out, nil
}

// SplitOverride separates literal instructions from the generated portion
// of a -c value. Preflight and the real launch must agree on this boundary.
func (lp LaunchPlan) SplitOverride(arg string) (literal, generated string) {
	const key = `developer_instructions="`
	if !strings.HasPrefix(arg, key) {
		return "", arg
	}
	if lp.CodexHintBytes <= 0 || lp.CodexHintBytes > len(arg)-len(key)-1 {
		return arg, ""
	}
	n := len(arg) - 1 - lp.CodexHintBytes
	return arg[:n], arg[n:]
}

// TOMLOverrideLiteral encodes a parsed TOML value for a Codex -c argument.
func TOMLOverrideLiteral(v any) string {
	return tomlOverrideLiteral(v)
}

func flattenTOMLOverrides(prefix string, value any, out *[]string) {
	switch v := value.(type) {
	case map[string]any:
		if prefix != "" && tomlTableNeedsInlineOverride(prefix, v) {
			*out = append(*out, prefix+"="+tomlInlineTable(v))
			return
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			next := tomlOverrideKey(prefix, k)
			flattenTOMLOverrides(next, v[k], out)
		}
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			parts = append(parts, tomlOverrideLiteral(item))
		}
		*out = append(*out, prefix+"=["+strings.Join(parts, ",")+"]")
	default:
		if prefix == "" {
			return
		}
		*out = append(*out, prefix+"="+tomlOverrideLiteral(v))
	}
}

func tomlTableNeedsInlineOverride(prefix string, table map[string]any) bool {
	if prefix == "filesystem" || strings.HasSuffix(prefix, ".filesystem") {
		return true
	}
	for key := range table {
		if tomlKeyNeedsQuotes(key) {
			return true
		}
	}
	return false
}

func tomlInlineTable(table map[string]any) string {
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, tomlInlineKey(k)+"="+tomlInlineValue(table[k]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func tomlInlineValue(v any) string {
	switch t := v.(type) {
	case map[string]any:
		return tomlInlineTable(t)
	default:
		return tomlOverrideLiteral(v)
	}
}

func tomlInlineKey(key string) string {
	if tomlKeyNeedsQuotes(key) {
		return QuoteTOMLString(key)
	}
	return key
}

func tomlKeyNeedsQuotes(key string) bool {
	// Runtime fills in the run id, which is letters and digits. Codex does not
	// understand quotes in a dotted -c key.
	key = strings.ReplaceAll(key, RunIDToken, "0")
	if key == "" {
		return true
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return true
	}
	return false
}

func tomlOverrideKey(prefix, key string) string {
	part := key
	if tomlKeyNeedsQuotes(key) {
		part = QuoteTOMLString(key)
	}
	if prefix == "" {
		return part
	}
	return prefix + "." + part
}

func tomlOverrideLiteral(v any) string {
	switch t := v.(type) {
	case string:
		return QuoteTOMLString(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case int:
		return fmt.Sprintf("%d", t)
	case int64:
		return fmt.Sprintf("%d", t)
	case float64:
		return fmt.Sprintf("%v", t)
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			parts = append(parts, tomlOverrideLiteral(item))
		}
		return "[" + strings.Join(parts, ",") + "]"
	case map[string]any:
		return tomlInlineTable(t)
	default:
		return QuoteTOMLString(fmt.Sprint(t))
	}
}

// CodexLaunchHasOverrides reports whether launch args carry exactly the
// generated ordered -c pairs, with no extras, duplicates, missing values,
// or --config aliases.
func CodexLaunchHasOverrides(args, overrides []string) bool {
	_, err := CodexVerifiedLaunchOverrides(args, overrides)
	return err == nil
}

// CodexVerifiedLaunchOverrides returns the launch -c arguments after a strict
// ordered match against the generated overrides.
func CodexVerifiedLaunchOverrides(args, overrides []string) ([]string, error) {
	got, err := codexOverridePairs(args)
	if err != nil {
		return nil, err
	}
	want, err := codexOverridePairs(overrides)
	if err != nil {
		return nil, err
	}
	if len(got) != len(want) {
		return nil, fmt.Errorf("codex: launch -c pairs do not match projected config")
	}
	for i := range want {
		if got[i] != want[i] {
			return nil, fmt.Errorf("codex: launch -c pairs do not match projected config")
		}
	}
	out := make([]string, 0, len(got)*2)
	for _, pair := range got {
		out = append(out, "-c", pair)
	}
	return out, nil
}

func codexOverridePairs(args []string) ([]string, error) {
	var pairs []string
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--config" || strings.HasPrefix(a, "--config=") {
			return nil, fmt.Errorf("codex: unsupported config alias %s", a)
		}
		if isCodexCompactOverride(a) {
			return nil, fmt.Errorf("codex: unsupported compact -c form %s", a)
		}
		if a != "-c" {
			continue
		}
		if i+1 >= len(args) {
			return nil, fmt.Errorf("codex: missing -c argument")
		}
		pair := args[i+1]
		i++
		if pair == "" || pair == "-c" || strings.HasPrefix(pair, "-") {
			return nil, fmt.Errorf("codex: missing -c argument")
		}
		if seen[pair] {
			return nil, fmt.Errorf("codex: duplicate -c override")
		}
		seen[pair] = true
		pairs = append(pairs, pair)
	}
	return pairs, nil
}

// isCodexCompactOverride reports Codex forms that features list still parses:
// -cKEY=VALUE and -c=KEY=VALUE. Generated launches use spaced "-c KEY=VALUE".
func isCodexCompactOverride(a string) bool {
	if a == "-c" || strings.HasPrefix(a, "--") {
		return false
	}
	return strings.HasPrefix(a, "-c")
}
