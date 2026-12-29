package runtime

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/codex"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/source/decode"
	"github.com/agent2host/agent2host/internal/space"
)

func TestExpandedSnapshotDelivery(t *testing.T) {
	const tokens = "$A2H_HOME $A2H_WORKDIR $A2H_WORKSPACE $A2H_PRIVATE $A2H_RUN_ID $A2H_USER_HOME $A2H_AUTH_PROFILE"
	const sop = "\r\n# SOP \"\\\r\n" + tokens + "\n\n"
	const body = "\r\nSkill\n---\n" + tokens + "\n\n"
	const doc = "---\nallowed-tools: [Shell]\n---\n" + body
	const context = "  reference " + tokens + "\t\r\n"
	const script = "#!/bin/sh\n# " + tokens + "\n"
	const binary = "\x00\xff" + tokens + "\x00"
	const ref = "contexts/guide.md"
	const asset = "assets/fixture.bin"
	const cmd = "scripts/local.sh"
	reg := committed.New(func(name string) (string, error) { return "/missing/" + name, nil },
		func(string) (string, error) { return "1.0.0-test", nil })
	for _, host := range reg.HostIDs() {
		t.Run(host, func(t *testing.T) {
			none, allow := "none", "allow"
			run := &space.ResolvedAgentRun{
				SystemID: "example", AgentID: "demo", SOP: "sops/a.sop.md",
				ArtifactRevision: "sha256:" + strings.Repeat("1", 64),
				Skills: []space.ResolvedSkill{{ID: "check", Description: "test", Required: true,
					Document: "skills/a.skill.md", Assets: []string{asset}, Scripts: []string{cmd}}},
				Contexts: []space.ResolvedContext{{Path: ref, Isolation: &none}},
				Content: map[string][]byte{"sops/a.sop.md": []byte(sop), "skills/a.skill.md": []byte(doc),
					ref: []byte(context), asset: []byte(binary), cmd: []byte(script)},
				Permissions: &decode.Permissions{Network: &decode.NetworkPermissions{Default: &allow},
					Filesystem: &decode.FilesystemPermissions{Read: &[]string{}, Write: &[]string{}}},
			}
			ev, err := adapter.EvaluatePipeline(reg, host, run, adapter.ProjectionContext{}, "test", adapter.RunPolicy{})
			if err != nil {
				t.Fatal(err)
			}
			// Exercise every renderer, including the inline no-read path, independently
			// of whether a particular Host can enforce this permission combination.
			ev.Report.Decision = "allowed"
			plans, err := ev.Project(run, adapter.ProjectionContext{})
			if err != nil {
				t.Fatal(err)
			}
			plan, lp := plans.Projection, plans.Launch
			p, err := Prepare(filepath.Join(t.TempDir(), "data \"a\" $A2H_HOME"), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer FinalizeAbandoned(p)
			p.HostID, p.UserHome = host, t.TempDir()
			if err := prepareNativeSession(p); err != nil {
				t.Fatal(err)
			}
			if err := materialize(p, plan); err != nil {
				t.Fatal(err)
			}
			if err := renderSessionFiles(p, plan, nil); err != nil {
				t.Fatal(err)
			}
			args := expandPlanArgs(p, lp, lp.Args)
			if err := verifyExpandedDelivery(p, plan, args, nil); err != nil {
				t.Fatal(err)
			}
			var seen = map[string]bool{}
			for _, f := range plan.Files {
				dest, raw, err := readDelivery(p, f)
				if err != nil {
					t.Fatal(err)
				}
				text := string(raw)
				if f.RelPath == codex.ConfigRel && host == adapter.HostCodex {
					cfg, err := adapter.ParseTOMLMap(raw)
					if err != nil {
						t.Fatal(err)
					}
					text, _ = cfg["developer_instructions"].(string)
				}
				if f.RelPath == plan.Layout.SOPRel {
					if !strings.Contains(text, sop) || !strings.Contains(text, filepath.Join(p.Workspace, ref)) {
						t.Errorf("SOP or generated hints changed in %s", f.RelPath)
					}
					if host != adapter.HostCodex && (!strings.Contains(text, context) || !strings.Contains(text, body)) {
						t.Errorf("inline copies changed in %s", f.RelPath)
					}
					seen["sop"] = true
				}
				switch f.FromContent {
				case "skills/a.skill.md":
					if !strings.Contains(text, body) || strings.Contains(text, "allowed-tools") || !strings.Contains(text, filepath.Join(filepath.Dir(dest), asset)) || !strings.Contains(text, filepath.Join(filepath.Dir(dest), cmd)) {
						t.Errorf("incorrect Skill or attachment references in %s: %q", f.RelPath, text)
					}
					seen["skill"] = true
				case ref, asset, cmd:
					if !bytes.Equal(raw, run.Content[f.FromContent]) {
						t.Errorf("changed %s", f.RelPath)
					}
					seen[f.FromContent] = true
				}
				if len(f.Verbatim) == 0 {
					continue
				}
				changed := bytes.Replace(raw, []byte("$A2H_PRIVATE"), []byte(p.Private), 1)
				if bytes.Equal(raw, changed) {
					t.Fatalf("lost literal in %s", f.RelPath)
				}
				if err := os.WriteFile(dest, changed, 0600); err != nil {
					t.Fatal(err)
				}
				if err := verifyExpandedDelivery(p, plan, args, nil); !errors.Is(err, adapter.ErrDeliveryIncomplete) {
					t.Fatalf("accepted altered %s: %v", f.RelPath, err)
				}
				if err := os.WriteFile(dest, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if len(seen) != 5 || string(run.Content["skills/a.skill.md"]) != doc || string(run.Content[run.SOP]) != sop {
				t.Fatalf("incomplete delivery or changed snapshot: %v", seen)
			}
			if host == adapter.HostCodex {
				for i, a := range args {
					if strings.HasPrefix(a, "developer_instructions=") {
						args[i] = strings.Replace(a, "$A2H_HOME", "changed", 1)
					}
				}
				if err := verifyExpandedDelivery(p, plan, args, nil); !errors.Is(err, adapter.ErrDeliveryIncomplete) {
					t.Fatalf("accepted altered CLI override: %v", err)
				}
			}
		})
	}
}

func TestExecuteRejectsChangedSnapshotBeforeLaunch(t *testing.T) {
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := sampleReport()
	const key = "contexts/reference.md"
	f := adapter.File(key, &space.ResolvedAgentRun{Content: map[string][]byte{key: []byte("reference\n")}}, key, nil)
	plans := adapter.Plans{
		Projection: adapter.NativeProjectionPlan{HostID: r.Host.ID, Files: []adapter.ProjectionFile{f}},
		Launch:     adapter.LaunchPlan{Executable: "/usr/bin/true", Secrets: []adapter.SecretRef{{Name: "TEST_BINDING"}}},
	}
	started := false
	out, err := Execute(p, mustAuth(r, plans), r, ExecOpts{
		OnHostStarting: func() { started = true },
		Getenv: func(name string) string {
			if name == "TEST_BINDING" {
				// Simulate a changed copy during credential binding, before rendering.
				if err := os.WriteFile(filepath.Join(p.Workspace, key), []byte("reference"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			return ""
		},
	})
	if started || !errors.Is(err, adapter.ErrDeliveryIncomplete) || out.Class != ClassPreLaunch || out.Stage != "delivery" {
		t.Fatalf("started=%t outcome=%+v error=%v", started, out, err)
	}
	assertWorkspaceGone(t, p)
}

func TestRunFilesNeverWriteThroughHardLinks(t *testing.T) {
	home := t.TempDir()
	p := crashedRun(t, home)
	outside := filepath.Join(t.TempDir(), "user.txt")
	writeTestFile(t, outside, "unchanged")
	if err := os.Link(outside, filepath.Join(p.Workspace, "existing.txt")); err != nil {
		t.Fatal(err)
	}
	if err := materialize(p, adapter.NativeProjectionPlan{Files: []adapter.ProjectionFile{{RelPath: "existing.txt", Content: []byte("copy")}}}); err == nil {
		t.Fatal("materialization replaced an existing file")
	}
	if err := os.Remove(crashedSecretFile(p)); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, crashedSecretFile(p)); err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverLeftovers(home); err != nil {
		t.Fatal(err)
	}
	assertWorkspaceGone(t, p)
	if body, err := os.ReadFile(outside); err != nil || string(body) != "unchanged" {
		t.Fatalf("outside file changed: %q %v", body, err)
	}
}
