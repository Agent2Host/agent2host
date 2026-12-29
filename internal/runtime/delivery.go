package runtime

import (
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/codex"
	"github.com/agent2host/agent2host/internal/adapter/grok"
)

func grokPolicy(p Prepared, f adapter.ProjectionFile) bool {
	return p.HostID == adapter.HostGrok && f.Class == adapter.DestProjection &&
		f.RelPath == grok.RequirementsRel && len(f.Verbatim) == 0
}

// expandedFile renders only the gaps between snapshot intervals. Never try
// to rediscover the boundaries by searching for text in a user's document.
func expandedFile(p Prepared, f adapter.ProjectionFile, omitted []string) ([]byte, error) {
	if grokPolicy(p, f) {
		f.Content = grok.DropOmittedMCPEnvVars(f.Content, omitted)
	}
	toml := strings.HasSuffix(strings.ToLower(f.RelPath), ".toml")
	var out bytes.Buffer
	generated := func(body []byte) {
		if bytes.Contains(body, []byte("$A2H_")) {
			body = expandFilePaths(p, body, toml)
		}
		out.Write(body)
	}
	pos := 0
	for _, span := range f.Verbatim {
		if span.Start < pos || span.End < span.Start || span.End > len(f.Content) {
			return nil, fmt.Errorf("%w: invalid snapshot range in %s", adapter.ErrDeliveryIncomplete, f.RelPath)
		}
		generated(f.Content[pos:span.Start])
		out.Write(f.Content[span.Start:span.End])
		pos = span.End
	}
	generated(f.Content[pos:])
	return out.Bytes(), nil
}

func readDelivery(p Prepared, f adapter.ProjectionFile) (string, []byte, error) {
	root, err := rootFor(p, f.Class)
	if err != nil {
		return "", nil, err
	}
	dest, err := joinUnder(root, f.RelPath)
	if err != nil {
		return "", nil, err
	}
	fi, err := os.Lstat(dest)
	if err != nil || !fi.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%w: missing or unexpected file at %s", adapter.ErrDeliveryIncomplete, f.RelPath)
	}
	body, err := os.ReadFile(dest)
	return dest, body, err
}

func renderSessionFiles(p Prepared, plan adapter.NativeProjectionPlan, omitted []string) error {
	for _, f := range plan.Files {
		grokEnv := len(omitted) != 0 && grokPolicy(p, f)
		if !grokEnv && !bytes.Contains(f.Content, []byte("$A2H_")) {
			continue
		}
		body, err := expandedFile(p, f, omitted)
		if err != nil {
			return err
		}
		if bytes.Equal(body, f.Content) {
			continue
		}
		dest, before, err := readDelivery(p, f)
		if err != nil {
			return err
		}
		if !bytes.Equal(before, f.Content) {
			return fmt.Errorf("%w: %s changed before session rendering", adapter.ErrDeliveryIncomplete, f.RelPath)
		}
		if err := replaceFile(dest, body, secretFileMode(f)); err != nil {
			return err
		}
	}
	return nil
}

// CheckProjectedDelivery matched the approved plan to the registered snapshot.
// Re-read the actual copies after expansion and Host setup. This also checks
// files with no tokens, embedded copies and all whitespace around user text.
func verifyExpandedDelivery(p Prepared, plan adapter.NativeProjectionPlan, args, omitted []string) error {
	for _, f := range plan.Files {
		// Grok also reads controls from the projection. Check their rendered
		// bytes even though they contain no verbatim source intervals.
		native := plan.HostID == adapter.HostGrok && strings.HasPrefix(f.RelPath, adapter.GrokHomeRel+"/")
		if !native && len(f.Verbatim) == 0 {
			continue
		}
		want, err := expandedFile(p, f, omitted)
		if err != nil {
			return err
		}
		_, got, err := readDelivery(p, f)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("%w: %s no longer matches the approved snapshot", adapter.ErrDeliveryIncomplete, f.RelPath)
		}
		if plan.HostID == adapter.HostCodex && f.Class == adapter.DestHostPrivate && f.RelPath == codex.AgentsRel {
			if err := verifyCodexInstructions(got, args); err != nil {
				return err
			}
		}
	}
	return nil
}

func verifyCodexInstructions(body []byte, args []string) error {
	found := false
	for i, arg := range args {
		if i == 0 || args[i-1] != "-c" || !strings.HasPrefix(arg, "developer_instructions=") {
			continue
		}
		if found || arg != "developer_instructions="+adapter.QuoteTOMLString(string(body)) {
			return fmt.Errorf("%w: Codex instructions differ from the approved copy", adapter.ErrDeliveryIncomplete)
		}
		found = true
	}
	if !found {
		return fmt.Errorf("%w: missing Codex instructions", adapter.ErrDeliveryIncomplete)
	}
	return nil
}
