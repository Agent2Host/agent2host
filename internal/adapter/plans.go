package adapter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// DestinationClass is an Adapter-facing namespace class.
// Physical roots are Runtime-defined; adapters must not invent Store paths.
type DestinationClass string

const (
	DestProjection DestinationClass = "immutable_projection"
	DestWorkspace  DestinationClass = "run_workspace"
	// DestHostPrivate is run-local Host home / secret-bearing config.
	// Runtime keeps it outside any Host --add-dir / model-readable surface.
	DestHostPrivate DestinationClass = "host_private"
	// DestHostAuth is the legacy durable dir under $A2H_HOME/host-auth/.
	// New login material uses DestAuthProfile.
	DestHostAuth DestinationClass = "host_auth"
	// DestAuthProfile is the stable Auth Profile directory for this Host identity.
	DestAuthProfile DestinationClass = "auth_profile"
	DestWorkingDir  DestinationClass = "approved_working_directory"
	// DestNativeHome is the per-run KIRO_HOME inside the run-private directory.
	// Nothing is written to the user's own Host home.
	DestNativeHome DestinationClass = "native_home"
)

// ProjectionContext is the Runtime-supplied mapping environment.
type ProjectionContext struct {
	// ApprovedWorkingDirectory is the Host process cwd (absolute). Empty on check.
	ApprovedWorkingDirectory string
	// RunPrivateDirectory is the run-local Host home partition (absolute). Empty on check.
	RunPrivateDirectory string
	// SessionWorkRoot is the folder the Host will start in, known on both check
	// and run. It may not exist yet.
	SessionWorkRoot string
	// UserHome is the user's real home directory.
	UserHome string
	// ForeignMCPServers are tool servers found on this machine that the Agent
	// does not declare. The projection turns them off for this session.
	ForeignMCPServers []ForeignServer
	// OutsideRoles means that Antigravity CLI would find roles that are not
	// part of this Agent.
	OutsideRoles bool
	// TurnedOff names what else on this machine or in this project the session
	// turns off: plugins of Claude Code, or files of other Skills on Codex.
	TurnedOff []string
	// PipedInput means that the Host gets its input from a pipe or a file, not
	// from a terminal.
	PipedInput bool
}

// ForeignServer is a tool server that the Agent does not declare. The Host
// starts it as a program, or reaches a remote one through a URL.
type ForeignServer struct {
	Name   string
	Remote bool
}

// ProjectionFile is one planned Host-native file. Content is inline bytes
// from ResolvedAgentRun; Destination is a class, not an absolute path.
//
// Executable marks a System-local ProcessSpec command member. Runtime sets the
// execute bit from this flag, never from Source-tree mode bits
// Runtime sets this from the resolved Source member, not file mode bits.
type ProjectionFile struct {
	RelPath     string           `json:"rel_path"`
	Class       DestinationClass `json:"class"`
	Content     []byte           `json:"content,omitempty"`
	FromContent string           `json:"from_content,omitempty"`
	Executable  bool             `json:"executable,omitempty"`
	Verbatim    []ByteRange      `json:"verbatim,omitempty"`
}

// ByteRange is a half-open byte interval in the approved projection. Verbatim
// intervals carry snapshot text, even when embedded inside Host instructions.
// The bounds are part of the plan digest, just like the bytes they protect.
type ByteRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

func (f *ProjectionFile) Preserve(start, end int) {
	f.Verbatim = append(f.Verbatim, ByteRange{start, end})
}

// NativeProjectionPlan is which files to generate. It is not files on disk.
type NativeProjectionPlan struct {
	HostID string           `json:"host_id"`
	Files  []ProjectionFile `json:"files"`
	// Layout tells the delivery check where the Adapter wrote each part.
	Layout *DeliveryLayout `json:"-"`
}

// SecretRef is a late-resolve binding. Plans must not carry secret values.
type SecretRef struct {
	Name     string `json:"name"`
	Consumer string `json:"consumer"`
	Required bool   `json:"required"`
	// DeliverProcessEnv puts the resolved value on the Host process environment.
	// Use this when the Host expands ${NAME} in config and must not receive the
	// value inside a model-readable projection file.
	DeliverProcessEnv bool `json:"deliver_process_env,omitempty"`
}

// HostEnvInterpolation is the Host-documented ${NAME} slot. It is not a
// SecretPlaceholder and Runtime must not overlay it with the raw value.
func HostEnvInterpolation(name string) string {
	if name == "" {
		return ""
	}
	return "${" + name + "}"
}

// SecretOverlayAllowed is true only for Host-private destinations. DestProjection
// is model-readable and must keep placeholders or ${NAME} slots only.
func SecretOverlayAllowed(class DestinationClass) bool {
	switch class {
	case DestHostPrivate, DestHostAuth, DestAuthProfile:
		return true
	default:
		return false
	}
}

// HostProcessConsumer is true when V0 may inject this binding into the Host env.
// Empty consumer is treated as /environment for in-process test plans.
func HostProcessConsumer(consumer string) bool {
	return consumer == "" || consumer == "/environment"
}

// LaunchPlan is how to start the probed Host. It is not a running process.
type LaunchPlan struct {
	// Only this many bytes at the end of the quoted developer_instructions
	// value are generated path hints. Everything before them is literal.
	CodexHintBytes  int               `json:"codex_hint_bytes,omitempty"`
	Executable      string            `json:"executable"`
	Args            []string          `json:"args,omitempty"`
	WorkingDirClass DestinationClass  `json:"working_dir_class"`
	Env             map[string]string `json:"env,omitempty"`
	Secrets         []SecretRef       `json:"secrets,omitempty"`
	AgentSelect     string            `json:"agent_select,omitempty"`
	// Worker names the program that does the work when Executable only starts
	// it and does not pass a stop signal on.
	Worker string `json:"worker,omitempty"`
	// LeavesCommands is set for a Host that does not end the commands it runs
	// when it is stopped.
	LeavesCommands bool `json:"leaves_commands,omitempty"`
	// AskEveryCommand tells the last check before launch that nobody but the
	// user may approve a command.
	AskEveryCommand bool `json:"ask_every_command,omitempty"`
	// ReadOnly repeats the Grok sandbox path check immediately before launch.
	ReadOnly bool `json:"read_only,omitempty"`
	// Bind both the selected working directory and Grok's wider trust
	// scope to this run. Both are empty until the separate trust prompt.
	GrokProject   string `json:"grok_project,omitempty"`
	GrokTrustRoot string `json:"grok_trust_root,omitempty"`
	// SessionRisks binds local consent to the same plans the runtime checks.
	Risks SessionRisks `json:"session_risks"`
	// TurnedOff tells the same check what the session already turns off.
	TurnedOff []string `json:"turned_off,omitempty"`
}

// Plans is the Project pair.
type Plans struct {
	Projection NativeProjectionPlan `json:"projection"`
	Launch     LaunchPlan           `json:"launch"`
}

// DigestPlans is the in-process identity of these exact Plans
// Encoding is not a published cache key.
func DigestPlans(p Plans) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
