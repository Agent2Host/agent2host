package adapter

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// LookPathFunc locates a Host executable. Tests inject a fake.
type LookPathFunc func(file string) (string, error)

// VersionFunc reads a Host version string from an executable.
type VersionFunc func(exe string) (string, error)

func defaultLookPath(file string) (string, error) {
	return exec.LookPath(file)
}

func defaultVersion(exe string) (string, error) {
	res := runBounded(boundedCommand{Exe: exe, Args: []string{"--version"}, Env: checkProcessEnv()})
	if res.Err != nil {
		return "", errors.New(res.reason())
	}
	line, _, _ := strings.Cut(res.Stdout, "\n")
	line = strings.TrimSpace(line)
	if line == "" {
		return "unknown", nil
	}
	return line, nil
}

func ProbeBinary(hostID, bin string, look LookPathFunc, version VersionFunc) (ProbeResult, error) {
	if look == nil {
		look = defaultLookPath
	}
	if version == nil && hostID == HostGrok {
		version = grokVersion
	}
	if version == nil {
		version = defaultVersion
	}
	p := ProbeResult{HostID: hostID}
	exe, err := look(bin)
	if err != nil || exe == "" {
		p.HostVersion = "unknown"
		p.Fingerprint = Fingerprint(hostID, "missing", bin)
		return p, nil
	}
	p.Found = true
	p.Executable = normalizeExe(exe)
	ver, err := version(p.Executable)
	if err != nil {
		// Do not ask a program that just hung or failed any more questions.
		p.HostVersion = "unknown"
		p.Capabilities = CapabilitySnapshot{Missing: requiredCapabilityIDs(hostID)}
		p.Problem = fmt.Sprintf("%s does not answer: %v. Start it once by hand to see what is wrong", bin, err)
		p.Fingerprint = Fingerprint(hostID, "unusable", p.Executable)
		return p, nil
	}
	if ver == "" {
		ver = "unknown"
	}
	p.HostVersion = ver
	p.Capabilities = DiscoverCapabilities(hostID, p.Executable, p.HostVersion, nil)
	p.Fingerprint = Fingerprint(hostID, p.HostVersion, p.Executable, p.Capabilities.Digest())
	return p, nil
}
