package adapter

import (
	"strconv"
	"strings"
)

// verifiedHostVersions is the run-admission prefix set per committed Host.
var verifiedHostVersions = map[string][]string{
	HostClaudeCode: {"2.1."},
	HostKiro:       {"2.20.", "2.21."},
	HostCodex:      {"0.149.", "0.180."},
	// Antigravity CLI and Grok have no historically verified family. Admission still
	// depends on discovered launch capabilities.
}

// HostVersionVerified reports whether a probed version string matches a verified prefix.
// Versions ending in "-test" are accepted for unit tests. "unknown" and missing Host
// entries are not verified.
// HostVersionFamily returns the historically verified version prefixes for a Host.
func HostVersionFamily(hostID string) []string {
	return append([]string(nil), verifiedHostVersions[hostID]...)
}

// HostVersionUnverifiedReason explains why a probed version is outside the
// historically verified family. Empty means the version is verified or unknown.
func HostVersionUnverifiedReason(hostID, version string) string {
	if version == "" || version == "unknown" || HostVersionVerified(hostID, version) {
		return ""
	}
	family := HostVersionFamily(hostID)
	if len(family) == 0 {
		return "this Host has no historically verified version family; launch still depends on discovered capabilities"
	}
	return "historically verified family is " + strings.Join(family, ", ") + "; launch still depends on discovered capabilities"
}

func HostVersionVerified(hostID, version string) bool {
	v := normalizeHostVersion(version)
	if v == "" || v == "unknown" {
		return false
	}
	if strings.HasSuffix(v, "-test") {
		return true
	}
	prefixes, ok := verifiedHostVersions[hostID]
	if !ok {
		return false
	}
	for _, p := range prefixes {
		if strings.HasPrefix(v, p) {
			return true
		}
	}
	return false
}

// HostVersionAtLeast compares the dotted numbers of a probed version. A version
// that cannot be read is never new enough.
func HostVersionAtLeast(version string, want ...int) bool {
	number, _, _ := strings.Cut(normalizeHostVersion(version), "-")
	parts := strings.Split(number, ".")
	for i, n := range want {
		if i >= len(parts) {
			return false
		}
		got, err := strconv.Atoi(parts[i])
		if err != nil {
			return false
		}
		if got != n {
			return got > n
		}
	}
	return true
}

// HostVersionBefore reports whether a version is known to be older. One that
// cannot be read is not.
func HostVersionBefore(version string, want ...int) bool {
	return HostVersionAtLeast(version, 0) && !HostVersionAtLeast(version, want...)
}

func normalizeHostVersion(version string) string {
	v := strings.TrimSpace(version)
	if v == "" {
		return ""
	}
	if i := strings.IndexByte(v, '('); i > 0 {
		v = strings.TrimSpace(v[:i])
	}
	parts := strings.Fields(v)
	for i := len(parts) - 1; i >= 0; i-- {
		if len(parts[i]) > 0 && parts[i][0] >= '0' && parts[i][0] <= '9' {
			return parts[i]
		}
	}
	return v
}
