package runtime

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/agent2host/agent2host/internal/adapter"
)

type nativeHomeBackup struct {
	Path    string
	Existed bool
	Body    []byte
	Mode    os.FileMode
}

func nativeHostHome(hostID, userHome string) string {
	if userHome == "" {
		return ""
	}
	switch hostID {
	case adapter.HostClaudeCode:
		return filepath.Join(userHome, ".claude")
	case adapter.HostCodex:
		return filepath.Join(userHome, ".codex")
	case adapter.HostKiro:
		return filepath.Join(userHome, ".kiro")
	default:
		return ""
	}
}

func attachNativeHome(p Prepared, hostID string, getenv func(string) string) Prepared {
	p.HostID = hostID
	home := ""
	if getenv != nil {
		home = getenv("HOME")
	} else {
		home = os.Getenv("HOME")
	}
	p.NativeHome = nativeHostHome(hostID, home)
	return p
}

func ensureNativeHome(p Prepared) error {
	if p.NativeHome == "" {
		return nil
	}
	fi, err := os.Lstat(p.NativeHome)
	if os.IsNotExist(err) {
		return os.Mkdir(p.NativeHome, runtimeDirMode)
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, serr := os.Stat(p.NativeHome)
		if serr != nil {
			return serr
		}
		if !target.IsDir() {
			return fmt.Errorf("%w: native host home is not a directory", ErrPathEscape)
		}
		return nil
	}
	if !fi.IsDir() {
		return fmt.Errorf("%w: native host home is not a directory", ErrPathEscape)
	}
	return nil
}

func backupNativeHomeFiles(p Prepared, plan adapter.NativeProjectionPlan) (Prepared, error) {
	if p.NativeHome == "" {
		return p, nil
	}
	for _, f := range plan.Files {
		if f.Class != adapter.DestNativeHome {
			continue
		}
		dest, err := joinUnder(p.NativeHome, f.RelPath)
		if err != nil {
			return p, err
		}
		item := nativeHomeBackup{Path: dest}
		fi, err := os.Lstat(dest)
		if err == nil && fi.Mode().IsRegular() {
			body, rerr := os.ReadFile(dest)
			if rerr != nil {
				return p, rerr
			}
			item.Existed = true
			item.Body = body
			item.Mode = fi.Mode()
		} else if err != nil && !os.IsNotExist(err) {
			return p, err
		}
		p.nativeFiles = append(p.nativeFiles, item)
	}
	return p, nil
}

func restoreNativeHomeFiles(p Prepared) error {
	var first error
	for i := len(p.nativeFiles) - 1; i >= 0; i-- {
		item := p.nativeFiles[i]
		if item.Existed {
			if err := os.MkdirAll(filepath.Dir(item.Path), runtimeDirMode); err != nil && first == nil {
				first = err
				continue
			}
			mode := item.Mode
			if mode == 0 {
				mode = runtimeFileMode
			}
			if err := os.WriteFile(item.Path, item.Body, mode); err != nil && first == nil {
				first = err
			}
			continue
		}
		if err := os.Remove(item.Path); err != nil && !os.IsNotExist(err) && first == nil {
			first = err
		}
	}
	if first != nil {
		return fmt.Errorf("restore native host files: %w", first)
	}
	return nil
}
