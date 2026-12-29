package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
)

func makeLegacyRunDirs(t *testing.T, home, id string) string {
	t.Helper()
	root := filepath.Join(runsDir(home), id)
	for _, name := range []string{"projection", "workspace", "private"} {
		if err := os.MkdirAll(filepath.Join(root, name), runtimeDirMode); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func sampleRunRecord(id, system string) Record {
	r := sampleReport()
	return Record{
		RunID: id, SystemID: system, AgentID: r.Subject.AgentID, Revision: r.Subject.Revision,
		HostID: r.Host.ID, HostVersion: r.Host.Version, Decision: r.Decision,
		Fingerprint: r.Probe.Fingerprint, AdapterVersion: r.Adapter.Version,
		Agent2HostVersion: r.Agent2HostVersion, Class: ClassHostProcess, RecordedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

func TestRecoverAndCleanRequireBothRunIDAndOwnership(t *testing.T) {
	home := t.TempDir()
	old := time.Now().Add(-2 * startGrace)
	dir := runsDir(home)
	outside := t.TempDir()
	mustWriteFile(t, filepath.Join(outside, "begun"), []byte("1\n"))
	mustWriteFile(t, filepath.Join(outside, "note"), []byte("mine"))
	keep := []string{"personal", "123456789abcdef", "123456789abcdefg"}
	for _, id := range keep {
		root := makeLegacyRunDirs(t, home, id)
		mustWriteFile(t, filepath.Join(root, "begun"), []byte("1\n"))
	}
	// Even a genuine record does not establish directory ownership.
	const collision = "0000000000000001"
	mustWriteJSON(t, recordPath(home, collision), sampleRunRecord(collision, "s"))
	const wrongMark = "0000000000000002"
	mustWriteFile(t, filepath.Join(dir, wrongMark, "begun"), []byte("no"))
	const linkedMark = "0000000000000003"
	const linkedDirs = "0000000000000004"
	keep = append(keep, collision, wrongMark, linkedMark, linkedDirs)
	for _, id := range keep {
		mustWriteFile(t, filepath.Join(dir, id, "note"), []byte("mine"))
	}
	if err := os.Symlink(filepath.Join(outside, "begun"), filepath.Join(dir, linkedMark, "begun")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"private", "workspace", "projection"} {
		if err := os.Symlink(outside, filepath.Join(dir, linkedDirs, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range keep {
		if err := os.Chtimes(filepath.Join(dir, id), old, old); err != nil {
			t.Fatal(err)
		}
	}
	linkID := "0000000000000005"
	if err := os.Symlink(outside, filepath.Join(dir, linkID)); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, linkID)
	for _, dry := range []bool{true, false} {
		if res, err := Clean(home, CleanOpts{DryRun: dry}); err != nil || len(res.Paths)+len(res.Quarantined) != 0 {
			t.Fatalf("clean dry=%v: %+v %v", dry, res, err)
		}
	}
	if err := InvalidateSystem(home, "s"); err != nil {
		t.Fatal(err)
	}
	// A previous release left marked directories but might have no record.
	legacy := []string{"0123456789abcdef", "123456789abcdef0"}
	for i, mark := range []string{"recovered", "finalized"} {
		mustWriteFile(t, filepath.Join(dir, legacy[i], mark), []byte("1\n"))
	}
	rep, err := RecoverLeftovers(home)
	if err != nil || !slices.Equal(rep.Recovered, legacy) || len(rep.Quarantined) != 0 {
		t.Fatalf("recovery: %+v %v", rep, err)
	}
	for _, id := range keep {
		if body, err := os.ReadFile(filepath.Join(dir, id, "note")); err != nil || string(body) != "mine" {
			t.Errorf("%q: changed unrelated files: %q %v", id, body, err)
		}
	}
}

func TestCleanAndInvalidateIgnoreUnrelatedRecords(t *testing.T) {
	home := t.TempDir()
	const old = "2000-01-01T00:00:00Z"
	valid := sampleRunRecord("0000000000000001", "s")
	valid.RecordedAt = old
	mustWriteJSON(t, recordPath(home, valid.RunID), valid)
	var keep []string
	preserve := func(id string) string {
		keep = append(keep, id)
		return recordPath(home, id)
	}
	mustWriteJSON(t, preserve("notes"), valid)
	mustWriteFile(t, preserve("0000000000000002"), []byte(`{"name":"my settings"}`))
	mustWriteJSON(t, preserve("0000000000000003"), valid) // filename and id disagree
	partial := Record{RunID: "0000000000000004", SystemID: "s", RecordedAt: old}
	mustWriteJSON(t, preserve(partial.RunID), partial)
	invalid := sampleRunRecord("0000000000000005", "s")
	invalid.RecordedAt = "yesterday"
	mustWriteJSON(t, preserve(invalid.RunID), invalid)
	mustWriteFile(t, filepath.Join(preserve("0000000000000006"), "note"), []byte("mine"))
	linked := sampleRunRecord("0000000000000007", "s")
	linked.RecordedAt = old
	target := filepath.Join(t.TempDir(), "record.json")
	mustWriteJSON(t, target, linked)
	if err := os.Symlink(target, preserve(linked.RunID)); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		res, err := Clean(home, CleanOpts{DryRun: dry})
		if err != nil || !slices.Equal(res.Paths, []string{recordPath(home, valid.RunID)}) {
			t.Fatalf("dry=%v: %+v %v", dry, res, err)
		}
	}
	if err := InvalidateSystem(home, "s"); err != nil {
		t.Fatal(err)
	}
	for _, id := range keep {
		if _, err := os.Stat(recordPath(home, id)); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestCleanQuarantineRequiresKnownRun(t *testing.T) {
	home := t.TempDir()
	dir := quarantineDir(home)
	known := filepath.Join(dir, "abcdef0000000000-20261223T142100")
	mustWriteFile(t, filepath.Join(known, "begun"), []byte("1\n"))
	unknown := []string{"personal", "abcdef0000000001", "abcdef0000000002-invalid"}
	for _, id := range unknown {
		mustWriteFile(t, filepath.Join(dir, id, "note"), []byte("mine"))
	}
	mustWriteFile(t, filepath.Join(dir, unknown[2], "begun"), []byte("1\n"))
	for _, dry := range []bool{true, false} {
		res, err := Clean(home, CleanOpts{Quarantine: true, DryRun: dry})
		if err != nil || !slices.Equal(res.Paths, []string{known}) {
			t.Fatalf("dry=%v: %+v %v", dry, res, err)
		}
	}
	for _, id := range unknown {
		if _, err := os.Stat(filepath.Join(dir, id, "note")); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestCleanRejectsLinkedDataDirectories(t *testing.T) {
	for _, dir := range []string{runsDirName, recordsDirName, quarantineDirName, adapter.AuthProfilesDirName} {
		t.Run(dir, func(t *testing.T) {
			home := t.TempDir()
			target := t.TempDir()
			if err := os.Symlink(target, filepath.Join(home, dir)); err != nil {
				t.Fatal(err)
			}
			opts := CleanOpts{Runtime: true, Quarantine: true, HostState: true, Host: adapter.HostCodex}
			if _, err := Clean(home, opts); !errors.Is(err, ErrPathEscape) {
				t.Fatalf("clean through %s: %v", dir, err)
			}
		})
	}
}

func TestRecoverCannotRestoreOutsideRun(t *testing.T) {
	home := t.TempDir()
	p := crashedRun(t, home)
	outside := filepath.Join(home, adapter.HostAuthDirName, "note")
	mustWriteFile(t, outside, []byte("mine"))
	mustWriteFile(t, filepath.Join(secretBaselineDir(p.Root), string(adapter.DestHostAuth), "note"), []byte("replacement"))
	rep, err := RecoverLeftovers(home)
	if err != nil || !slices.Equal(rep.Quarantined, []string{p.RunID}) {
		t.Fatalf("recovery: %+v %v", rep, err)
	}
	if body, err := os.ReadFile(outside); err != nil || string(body) != "mine" {
		t.Fatalf("outside file changed: %q %v", body, err)
	}
}

func TestWriteRecordDoesNotOverwriteExistingFiles(t *testing.T) {
	p := plannedRun(t.TempDir(), "0000000000000001", t.TempDir())
	path := recordPath(p.Home, p.RunID)
	mustWriteFile(t, path, []byte("mine"))
	if err := writeRecord(p, sampleReport(), Outcome{Class: ClassHostProcess}, nil); !os.IsExist(err) {
		t.Fatalf("collision: %v", err)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "mine" {
		t.Fatalf("existing file changed: %q %v", body, err)
	}
}

func TestCleanupRejectsReplacedRunDirectory(t *testing.T) {
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(p.Root); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	mustWriteFile(t, filepath.Join(outside, "begun"), []byte("1\n"))
	mustWriteFile(t, liveLockPath(outside), []byte("mine"))
	mustWriteFile(t, filepath.Join(secretBaselineDir(outside), "note"), []byte("mine"))
	if err := os.Symlink(outside, p.Root); err != nil {
		t.Fatal(err)
	}
	x := execution{p: p, overlaid: true}
	if _, err := x.cleanup(); !errors.Is(err, ErrWorkspaceCleanup) {
		t.Fatalf("cleanup of replaced directory: %v", err)
	}
	if err := FinalizeAbandoned(p); !errors.Is(err, ErrWorkspaceCleanup) {
		t.Fatalf("finalizing replaced directory: %v", err)
	}
	for _, path := range []string{liveLockPath(p.Root), filepath.Join(secretBaselineDir(p.Root), "note")} {
		if body, err := os.ReadFile(path); err != nil || string(body) != "mine" {
			t.Errorf("%s changed: %q %v", path, body, err)
		}
	}
}

func TestRecoverPartialDeleteKeepsQuarantineRecognizable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can delete files inside a read-only directory")
	}
	p, err := Prepare(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	simulateCrashedLock(t, p)
	q := filepath.Join(quarantineDir(p.Home), p.RunID)
	locked := filepath.Join(q, "workspace")
	mustWriteFile(t, filepath.Join(p.Workspace, "note"), []byte("blocked"))
	if err := os.Chmod(p.Workspace, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(p.Workspace, 0o700)
		_ = os.Chmod(locked, 0o700)
	})
	rep, err := RecoverLeftovers(p.Home)
	if err != nil || !slices.Equal(rep.Quarantined, []string{p.RunID}) {
		t.Fatalf("partial deletion: %+v %v", rep, err)
	}
	if err := os.Chmod(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := Clean(p.Home, CleanOpts{Quarantine: true})
	if err != nil || !slices.Equal(res.Paths, []string{q}) {
		t.Fatalf("cleanup after retry: %+v %v", res, err)
	}
	if _, err := os.Stat(q); !os.IsNotExist(err) {
		t.Fatalf("quarantine survived: %v", err)
	}
}

func TestExpiredRecordReplacedBeforeDeletion(t *testing.T) {
	home := t.TempDir()
	rec := sampleRunRecord("123456789abcdef0", "s")
	rec.RecordedAt = "2000-01-01T00:00:00Z"
	path := recordPath(home, rec.RunID)
	mustWriteJSON(t, path, rec)
	expired, err := expiredRecords(home)
	if err != nil || len(expired) != 1 {
		t.Fatalf("expired: %+v %v", expired, err)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, path, []byte("mine"))
	if err := expired[0].remove(); err == nil {
		t.Fatal("replacement must stop deletion")
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "mine" {
		t.Fatalf("replacement changed: %q %v", body, err)
	}
}

func TestRecoverInterruptedStartRequiresLockPair(t *testing.T) {
	home := t.TempDir()
	pair := "0000000000000001"
	single := "0000000000000002"
	old := time.Now().Add(-2 * startGrace)
	for _, id := range []string{pair, single} {
		root := filepath.Join(runsDir(home), id)
		mustWriteFile(t, liveLockPath(root), []byte("999999\n"))
		if id == pair {
			mustWriteFile(t, liveLockPath(root)+startedSuffix, []byte("12345\n"))
		}
		if err := os.Chtimes(root, old, old); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := RecoverLeftovers(home)
	if err != nil || !slices.Equal(rep.Recovered, []string{pair}) {
		t.Fatalf("recovery: %+v %v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(runsDir(home), single, liveLockName)); err != nil {
		t.Fatal(err)
	}
}
