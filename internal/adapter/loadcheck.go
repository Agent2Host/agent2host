package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ErrLoadCheck is a projected Host config the current binary cannot load.
var ErrLoadCheck = fmt.Errorf("adapter: projected Host config failed load-check")

// LoadCheck verifies the projection against the dialect this Host still speaks.
// Test probes skip native Host commands. check must not write under A2H_HOME.
func LoadCheck(probe ProbeResult, plans Plans) error {
	if !probe.Found {
		return nil
	}
	if err := localLoadCheck(probe, plans); err != nil {
		return err
	}
	if isTestHostVersion(probe.HostVersion) || probe.Capabilities.Assumed {
		return nil
	}
	return nativeLoadCheck(probe, plans)
}

func localLoadCheck(probe ProbeResult, plans Plans) error {
	switch probe.HostID {
	case HostClaudeCode:
		return checkClaudeProjection(probe, plans)
	case HostCodex:
		return checkCodexProjection(probe, plans)
	case HostKiro:
		return checkKiroProjection(probe, plans)
	default:
		return nil
	}
}

func checkClaudeProjection(probe ProbeResult, plans Plans) error {
	raw, ok := ProjectionContent(plans.Projection, "host-config/settings.json")
	if !ok {
		return fmt.Errorf("%w: missing Claude settings.json", ErrLoadCheck)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%w: Claude settings.json: %v", ErrLoadCheck, err)
	}
	if _, ok := doc["permissions"]; !ok {
		return fmt.Errorf("%w: Claude settings.json missing permissions", ErrLoadCheck)
	}
	if probe.Capabilities.Dialect != "" && probe.Capabilities.Dialect != DialectClaudeSettings {
		return fmt.Errorf("%w: Claude selected unknown format %s", ErrLoadCheck, probe.Capabilities.Dialect)
	}
	if !LaunchArgPresent(plans.Launch.Args, "--settings") || !LaunchArgPresent(plans.Launch.Args, "--agent") {
		return fmt.Errorf("%w: Claude launch is missing --settings or --agent", ErrLoadCheck)
	}
	return nil
}

func checkCodexProjection(probe ProbeResult, plans Plans) error {
	raw, ok := ProjectionContent(plans.Projection, "codex-home/config.toml")
	if !ok {
		return fmt.Errorf("%w: missing Codex config.toml", ErrLoadCheck)
	}
	if _, err := ParseTOMLMap(raw); err != nil {
		return fmt.Errorf("%w: Codex config.toml: %v", ErrLoadCheck, err)
	}
	switch probe.Capabilities.Dialect {
	case DialectCodexSandboxMode:
		if !LaunchArgPresent(plans.Launch.Args, "--sandbox") {
			return fmt.Errorf("%w: Codex launch is missing --sandbox", ErrLoadCheck)
		}
	default:
		if !LaunchArgPresent(plans.Launch.Args, "--ask-for-approval") {
			return fmt.Errorf("%w: Codex launch is missing --ask-for-approval", ErrLoadCheck)
		}
	}
	return nil
}

func checkKiroProjection(probe ProbeResult, plans Plans) error {
	var card []byte
	for _, f := range plans.Projection.Files {
		if strings.HasPrefix(f.RelPath, "agents/") && strings.HasSuffix(f.RelPath, ".json") {
			card = f.Content
			break
		}
	}
	if len(card) == 0 {
		return fmt.Errorf("%w: missing Kiro agent JSON", ErrLoadCheck)
	}
	var doc map[string]any
	if err := json.Unmarshal(card, &doc); err != nil {
		return fmt.Errorf("%w: Kiro agent JSON: %v", ErrLoadCheck, err)
	}
	if _, ok := doc["name"]; !ok {
		return fmt.Errorf("%w: Kiro agent JSON missing name", ErrLoadCheck)
	}
	if probe.Capabilities.Dialect == DialectKiroAgentJSONV3 {
		if _, ok := doc["permissions"]; !ok {
			return fmt.Errorf("%w: Kiro V3 agent JSON missing permissions", ErrLoadCheck)
		}
	}
	if probe.Capabilities.Dialect == DialectKiroAgentJSONV2 {
		if _, ok := doc["toolsSettings"]; !ok {
			return fmt.Errorf("%w: Kiro V2 agent JSON missing toolsSettings", ErrLoadCheck)
		}
	}
	if !LaunchArgPresent(plans.Launch.Args, "--agent") {
		return fmt.Errorf("%w: Kiro launch is missing --agent", ErrLoadCheck)
	}
	return nil
}

func nativeLoadCheck(probe ProbeResult, plans Plans) error {
	if probe.Executable == "" {
		return nil
	}
	if _, err := os.Stat(probe.Executable); err != nil {
		return nil
	}
	if probe.HostID != HostCodex {
		return nil
	}
	raw, ok := ProjectionContent(plans.Projection, "codex-home/config.toml")
	if !ok {
		return fmt.Errorf("%w: missing Codex config.toml", ErrLoadCheck)
	}
	dir, err := os.MkdirTemp("", "a2h-codex-load-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), raw, 0o600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, probe.Executable, "features", "list")
	cmd.Env = append(os.Environ(), "CODEX_HOME="+dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &bytes.Buffer{}
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%w: Codex rejected projected config: %s", ErrLoadCheck, msg)
	}
	return nil
}
