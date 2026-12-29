package runtime

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agent2host/agent2host/internal/adapter"
	"github.com/agent2host/agent2host/internal/adapter/committed"
	"github.com/agent2host/agent2host/internal/compatibility"
	"golang.org/x/sys/unix"
)

const (
	runsDirName       = "runs"
	recordsDirName    = "records"
	quarantineDirName = "quarantine"
	begunMarkName     = "begun"
	quarantineTime    = "20060102T150405"

	recordRetainDays  = 30
	recordRetainCount = 1000
)

// RecoverReport is what leftover recovery did before a new run starts.
type RecoverReport struct {
	Recovered   []string
	Quarantined []string
}

// CleanOpts selects which home classes clean may touch.
type CleanOpts struct {
	Runtime    bool
	Quarantine bool
	HostState  bool
	Host       string
	DryRun     bool
}

// CleanResult lists paths that were deleted, or would be deleted, and the runs
// that could not be cleaned and went to quarantine instead.
type CleanResult struct {
	Paths       []string
	Quarantined []string
}

func recordsDir(home string) string { return filepath.Join(home, recordsDirName) }
func runsDir(home string) string    { return filepath.Join(home, runsDirName) }
func quarantineDir(home string) string {
	return filepath.Join(home, quarantineDirName)
}
func recordPath(home, runID string) string {
	return filepath.Join(recordsDir(home), runID+".json")
}

func writeRecord(p Prepared, r compatibility.Report, out Outcome, runErr error) error {
	rec := Record{
		RunID:             p.RunID,
		SystemID:          r.Subject.SystemID,
		AgentID:           r.Subject.AgentID,
		Revision:          r.Subject.Revision,
		HostID:            r.Host.ID,
		HostVersion:       r.Host.Version,
		Decision:          r.Decision,
		Fingerprint:       r.Probe.Fingerprint,
		AdapterVersion:    r.Adapter.Version,
		Agent2HostVersion: r.Agent2HostVersion,
		Class:             out.Class,
		ExitCode:          out.ExitCode,
		Stage:             out.Stage,
		OmittedSecrets:    out.Omitted,
		RecordedAt:        time.Now().UTC().Format(time.RFC3339),
	}
	if runErr != nil {
		rec.Error = runErr.Error()
	}
	body, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if !validRunID(p.RunID) {
		return fmt.Errorf("invalid run id %q", p.RunID)
	}
	if err := rejectExistingSymlink(recordsDir(p.Home)); err != nil {
		return err
	}
	if err := os.MkdirAll(recordsDir(p.Home), runtimeDirMode); err != nil {
		return err
	}
	f, err := os.OpenFile(recordPath(p.Home, p.RunID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, runtimeFileMode)
	if err != nil {
		return err
	}
	_, err = f.Write(body)
	return errors.Join(err, f.Close())
}

// Recheck the location before touching a run. A Host may have replaced the
// original directory while it was running.
func checkRunDirectory(p Prepared) error {
	if !validRunID(p.RunID) || p.Root != filepath.Join(runsDir(p.Home), p.RunID) {
		return fmt.Errorf("%w: invalid run directory %q", ErrPathEscape, p.Root)
	}
	if err := rejectExistingSymlink(runsDir(p.Home)); err != nil {
		return err
	}
	if !ownedRunDir(p.Root, false) {
		if _, err := os.Lstat(p.Root); err != nil {
			return err
		}
		return fmt.Errorf("%w: unrecognized run directory %q", ErrPathEscape, p.Root)
	}
	return nil
}

func deleteRunWorkspace(p Prepared) error {
	if err := checkRunDirectory(p); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return removeRunTree(p.Root)
}

func removeRunTree(root string) error {
	// Preserve the markers for a later retry if the parent is read-only.
	if err := unix.Access(filepath.Dir(root), unix.W_OK); err != nil {
		return err
	}
	// Keep identifying marks and the live lock until all potentially
	// sensitive contents have gone. A partial failure can then be isolated.
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		switch e.Name() {
		case begunMarkName, "recovered", "finalized", liveLockName, liveLockName + startedSuffix:
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			return err
		}
	}
	return os.RemoveAll(root)
}

func quarantineRun(p Prepared) error {
	if err := checkRunDirectory(p); err != nil {
		return err
	}
	if err := rejectExistingSymlink(quarantineDir(p.Home)); err != nil {
		return err
	}
	dest := filepath.Join(quarantineDir(p.Home), p.RunID)
	if err := os.MkdirAll(filepath.Dir(dest), runtimeDirMode); err != nil {
		return err
	}
	if _, err := os.Lstat(dest); err == nil {
		dest += "-" + time.Now().UTC().Format(quarantineTime)
		if _, err := os.Lstat(dest); err == nil {
			return os.ErrExist
		} else if !os.IsNotExist(err) {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Rename(p.Root, dest)
}

// startGrace is how long a run directory without a begun mark counts as a run
// that is still starting.
const startGrace = time.Minute

// RecoverLeftovers deletes crash leftovers, after it restores files that may
// still hold a secret. It moves a run it cannot recover to
// quarantine. A missing secret baseline may be deleted; any other inspect
// error is isolated, not treated as "no baseline".
func RecoverLeftovers(home string) (RecoverReport, error) {
	var rep RecoverReport
	roots, err := leftoverRunPaths(home)
	if err != nil {
		return rep, err
	}
	for _, root := range roots {
		id := filepath.Base(root)
		p := Prepared{
			RunID:     id,
			Home:      home,
			Root:      root,
			Workspace: filepath.Join(root, "workspace"),
			Private:   filepath.Join(root, "private"),
		}
		if err := recoverLeftover(p); err == nil {
			rep.Recovered = append(rep.Recovered, id)
			continue
		}
		// Its process or another recovery may be removing the last marks.
		// Never move a path that has lost its evidence of ownership.
		if !isLeftoverRun(root) {
			continue
		}
		if qerr := quarantineAfterRun(p); qerr != nil {
			if !isLeftoverRun(root) {
				continue
			}
			return rep, fmt.Errorf("%w: %v", ErrQuarantine, qerr)
		}
		rep.Quarantined = append(rep.Quarantined, id)
	}
	return rep, nil
}

func validRunID(id string) bool {
	if len(id) != 16 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

// A record is only written after a run ends. Crash recovery therefore uses
// the on-disk run itself, including the marks left by older releases.
func ownedRunDir(root string, quarantined bool) bool {
	id := filepath.Base(root)
	if quarantined {
		if base, suffix, ok := strings.Cut(id, "-"); ok {
			if _, err := time.Parse(quarantineTime, suffix); err != nil || len(suffix) != len(quarantineTime) {
				return false
			}
			id = base
		}
	}
	if !validRunID(id) || !realDir(root) {
		return false
	}
	if hasRunMark(root) {
		return true
	}
	// A start can be interrupted before writing begun. Older versions made
	// these three directories first, newer versions write the lock pair first.
	return (realDir(filepath.Join(root, "projection")) &&
		realDir(filepath.Join(root, "workspace")) &&
		realDir(filepath.Join(root, "private"))) ||
		(readNumber(liveLockPath(root)) > 0 && readNumber(liveLockPath(root)+startedSuffix) > 0)
}

func realDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

func hasRunMark(root string) bool {
	return runHasMark(root, begunMarkName) || runHasMark(root, "recovered") || runHasMark(root, "finalized")
}

func leftoverRunPaths(home string) ([]string, error) {
	return listDirPathsFiltered(runsDir(home), isLeftoverRun)
}

func isLeftoverRun(root string) bool {
	// Check the start state before the lock: BeginRun writes the lock
	// first, so a begun run without a live lock is a real leftover.
	return ownedRunDir(root, false) && !runIsStarting(root) && !runIsLive(root)
}

func recoverLeftover(p Prepared) error {
	if err := checkRunDirectory(p); err != nil {
		return err
	}
	base := secretBaselineDir(p.Root)
	if fi, err := os.Lstat(base); err != nil {
		if os.IsNotExist(err) {
			return deleteRunWorkspace(p)
		}
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("%w: invalid baseline directory %s", ErrPathEscape, base)
	}
	if err := restoreRunBaselines(p, base); err != nil {
		return err
	}
	// The restored files hold no secret any more. If the delete fails, the
	// caller can safely set the directory aside.
	return deleteRunWorkspace(p)
}

func runIsStarting(root string) bool {
	if hasRunMark(root) {
		return false
	}
	fi, err := os.Stat(root)
	return err == nil && time.Since(fi.ModTime()) < startGrace
}

func secretBaselineDir(root string) string {
	return filepath.Join(root, "secret-baseline")
}

func restoreRunBaselines(p Prepared, base string) error {
	return filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: invalid baseline file %s", ErrPathEscape, path)
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		parts := strings.SplitN(rel, string(filepath.Separator), 2)
		if len(parts) != 2 {
			return nil
		}
		class := adapter.DestinationClass(parts[0])
		fileRel := parts[1]
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		destRoot, err := rootFor(p, class)
		if err != nil {
			if class == adapter.DestAuthProfile {
				return nil
			}
			return err
		}
		if !strictChild(p.Root, destRoot) {
			return fmt.Errorf("%w: baseline target outside run %s", ErrPathEscape, destRoot)
		}
		dest, err := joinUnder(destRoot, fileRel)
		if err != nil {
			return err
		}
		real, err := plannedDirIsReal(p, destRoot, filepath.Dir(dest))
		if err != nil {
			return err
		}
		if !real {
			if _, err := os.Stat(filepath.Dir(dest)); os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("%w: %s", ErrPathEscape, filepath.Dir(dest))
		}
		return replaceFile(dest, body, 0o600)
	})
}

// Clean applies the selected scopes. Default / --runtime never deletes
// quarantine, Host state, registered systems, or live-locked runs. It treats a
// leftover run as the next start would: the secrets go first.
func Clean(home string, opts CleanOpts) (CleanResult, error) {
	if !opts.Runtime && !opts.Quarantine && !opts.HostState {
		opts.Runtime = true
	}
	var records []storedRecord
	var quarantined []string
	var hostDir string
	var err error
	res := CleanResult{Paths: []string{}}
	if opts.Runtime {
		records, err = expiredRecords(home)
		if err != nil {
			return CleanResult{}, err
		}
		for _, rec := range records {
			res.Paths = append(res.Paths, rec.path)
		}
	}
	if opts.Quarantine {
		quarantined, err = listDirPathsFiltered(quarantineDir(home), func(root string) bool {
			return ownedRunDir(root, true) && !runIsLive(root)
		})
		if err != nil {
			return CleanResult{}, err
		}
		res.Paths = append(res.Paths, quarantined...)
	}
	if opts.HostState {
		dir, err := hostStateDir(home, opts.Host)
		if err != nil {
			return CleanResult{}, err
		}
		if fi, err := os.Lstat(dir); err == nil && fi.IsDir() {
			hostDir = dir
			res.Paths = append(res.Paths, dir)
		} else if err != nil && !os.IsNotExist(err) {
			return CleanResult{}, err
		}
	}
	switch {
	case opts.Runtime && opts.DryRun:
		runs, err := leftoverRunPaths(home)
		if err != nil {
			return CleanResult{}, err
		}
		res.Paths = append(res.Paths, runs...)
	case opts.Runtime:
		rep, err := RecoverLeftovers(home)
		if err != nil {
			return CleanResult{}, err
		}
		for _, id := range rep.Recovered {
			res.Paths = append(res.Paths, filepath.Join(runsDir(home), id))
		}
		res.Quarantined = rep.Quarantined
	}
	sort.Strings(res.Paths)
	if opts.DryRun {
		return res, nil
	}
	for _, rec := range records {
		if err := rec.remove(); err != nil {
			return res, err
		}
	}
	for _, root := range quarantined {
		if !realDir(quarantineDir(home)) || !ownedRunDir(root, true) || runIsLive(root) {
			return res, fmt.Errorf("quarantined run changed during cleanup: %s", root)
		}
		if err := removeRunTree(root); err != nil {
			return res, err
		}
	}
	if hostDir != "" {
		if _, err := hostStateDir(home, opts.Host); err != nil {
			return res, err
		}
		if !realDir(hostDir) {
			return res, fmt.Errorf("host state directory changed during cleanup: %s", hostDir)
		}
		return res, os.RemoveAll(hostDir)
	}
	return res, nil
}

// InvalidateSystem deletes Runtime leftovers for one system. It does not
// touch Host state or other systems. Records identify the system but never
// suffice as proof of run-directory ownership.
func InvalidateSystem(home, systemID string) error {
	if err := rejectExistingSymlink(runsDir(home)); err != nil {
		return err
	}
	recs, err := listRecords(home)
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if rec.rec.SystemID != systemID {
			continue
		}
		root := filepath.Join(runsDir(home), rec.rec.RunID)
		if ownedRunDir(root, false) {
			if runIsStarting(root) || runIsLive(root) {
				continue
			}
			if err := deleteRunWorkspace(Prepared{Root: root, RunID: rec.rec.RunID, Home: home}); err != nil {
				return err
			}
		}
		if err := rec.remove(); err != nil {
			return err
		}
	}
	return nil
}

func markBegun(root string) error {
	return os.WriteFile(filepath.Join(root, begunMarkName), []byte("1\n"), runtimeFileMode)
}

func runHasMark(root, name string) bool {
	path := filepath.Join(root, name)
	if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() || fi.Size() != 2 {
		return false
	}
	body, err := os.ReadFile(path)
	return err == nil && string(body) == "1\n"
}

func hostStateDir(home, host string) (string, error) {
	if host == "" {
		return "", ErrHostStateNeedsHost
	}
	a, err := committed.Default().Select(host)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrUnknownHost, host)
	}
	root := filepath.Join(home, adapter.AuthProfilesDirName)
	if err := rejectExistingSymlink(root); err != nil {
		return "", err
	}
	if err := rejectExistingSymlink(filepath.Join(root, host)); err != nil {
		return "", err
	}
	// Only the adapter-declared profile belongs to us. Its siblings may be
	// unrelated files, even when the host name is valid.
	dest := authProfileDir(home, a.HostState().DescribeAuth().Profile)
	if err := pathInside(root, dest); err != nil {
		return "", err
	}
	return dest, nil
}

func pathInside(root, dest string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	absDest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if !strictChild(absRoot, absDest) {
		return fmt.Errorf("%w: host state path escapes %s", ErrPathEscape, absRoot)
	}
	if resolvedDest, err := filepath.EvalSymlinks(absDest); err == nil {
		resolvedRoot := absRoot
		if r, err := filepath.EvalSymlinks(absRoot); err == nil {
			resolvedRoot = r
		}
		if !strictChild(resolvedRoot, resolvedDest) {
			return fmt.Errorf("%w: host state path escapes %s", ErrPathEscape, resolvedRoot)
		}
	}
	return nil
}

func strictChild(root, dest string) bool {
	rel, err := filepath.Rel(root, dest)
	if err != nil || rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func listDirPathsFiltered(dir string, keep func(string) bool) ([]string, error) {
	if err := rejectExistingSymlink(dir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if !keep(p) {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

type storedRecord struct {
	path string
	info os.FileInfo
	rec  Record
	at   time.Time
}

// Recovery can take time. A different file at the same name never inherits
// the original record's eligibility for deletion.
func (r storedRecord) remove() error {
	if err := rejectExistingSymlink(filepath.Dir(r.path)); err != nil {
		return err
	}
	fi, err := os.Lstat(r.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(fi, r.info) || fi.Size() != r.info.Size() || !fi.ModTime().Equal(r.info.ModTime()) {
		return fmt.Errorf("record changed during cleanup: %s", r.path)
	}
	if err := os.Remove(r.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func listRecords(home string) ([]storedRecord, error) {
	if err := rejectExistingSymlink(recordsDir(home)); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(recordsDir(home))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []storedRecord
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !validRunID(id) {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		p := filepath.Join(recordsDir(home), e.Name())
		body, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var rec Record
		decoder := json.NewDecoder(bytes.NewReader(body))
		decoder.DisallowUnknownFields()
		if !json.Valid(body) || decoder.Decode(&rec) != nil || rec.RunID != id ||
			rec.SystemID == "" || rec.AgentID == "" || rec.HostID == "" ||
			rec.Agent2HostVersion == "" || rec.Decision == "" {
			continue
		}
		switch rec.Class {
		case ClassHostProcess, ClassPreLaunch, ClassInfra:
		default:
			continue
		}
		at, err := time.Parse(time.RFC3339, rec.RecordedAt)
		if err != nil {
			continue
		}
		out = append(out, storedRecord{path: p, info: info, rec: rec, at: at})
	}
	return out, nil
}

func expiredRecords(home string) ([]storedRecord, error) {
	recs, err := listRecords(home)
	if err != nil {
		return nil, err
	}
	sort.Slice(recs, func(i, j int) bool {
		return recs[i].at.After(recs[j].at)
	})
	cutoff := time.Now().UTC().Add(-recordRetainDays * 24 * time.Hour)
	for i, rec := range recs {
		if i >= recordRetainCount || rec.at.Before(cutoff) {
			return recs[i:], nil
		}
	}
	return nil, nil
}
