package path

import "fmt"

// Snapshot is one register's validated file bytes. After Load, later stages
// consume only this map — they must not re-read Source.
type Snapshot struct {
	fs    *FS
	files map[string][]byte
	// checked lists the roles each path already passed.
	checked map[string]map[Role]bool
}

// NewSnapshot starts an empty per-register byte snapshot.
func NewSnapshot(fs *FS) *Snapshot {
	return &Snapshot{fs: fs, files: map[string][]byte{}, checked: map[string]map[Role]bool{}}
}

// Load reads each canonical path once and returns a copy of the stored bytes.
// A second Load does not touch the filesystem, but a role the path has not
// been checked for yet is checked against the stored bytes.
func (s *Snapshot) Load(canonical string, role Role) ([]byte, error) {
	if raw, ok := s.files[canonical]; ok {
		if !s.checked[canonical][role] {
			if err := checkEncoding(role, canonical, raw); err != nil {
				return nil, err
			}
			s.checked[canonical][role] = true
		}
		return append([]byte(nil), raw...), nil
	}
	raw, err := s.fs.CheckDeclared(canonical, role)
	if err != nil {
		return nil, err
	}
	s.files[canonical] = append([]byte(nil), raw...)
	s.checked[canonical] = map[Role]bool{role: true}
	return append([]byte(nil), raw...), nil
}

// Bytes returns a copy of already-loaded bytes. It never reads Source.
func (s *Snapshot) Bytes(canonical string) ([]byte, error) {
	raw, ok := s.files[canonical]
	if !ok {
		return nil, fmt.Errorf("snapshot: %s was not loaded in this register", canonical)
	}
	return append([]byte(nil), raw...), nil
}
