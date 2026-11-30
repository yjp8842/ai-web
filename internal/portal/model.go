package portal

import "errors"

// Layer keys. The portal shows three layers: the GPU VM, the inference service
// (runtime + model, one AI-App deployment) and the AI application.
const (
	LayerVM        = "vm"
	LayerInference = "inference"
	LayerApp       = "app"
)

// Layer status values, the same set the mockup uses plus failed and missing.
const (
	StRunning  = "running"
	StStarting = "starting"
	StStopping = "stopping"
	StStopped  = "stopped"
	StFailed   = "failed"
	StMissing  = "missing"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrNotSupported = errors.New("not supported in this mode")
)

// ValidationError is a 400 with a message the user can act on.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// ConflictError is a 409: the target is changing or the name is taken.
// ForbiddenError is an action the portal does not allow on this resource
// (403): deleting a VM another organization made.
type ForbiddenError struct{ Msg string }

func (e *ForbiddenError) Error() string { return e.Msg }

type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// UnprocessableError is a 422: valid request the target cannot take (VRAM).
type UnprocessableError struct{ Msg string }

func (e *UnprocessableError) Error() string { return e.Msg }

type GPU struct {
	Model    string  `json:"model"`
	Count    int     `json:"count"`
	MemoryGB float64 `json:"memoryGB"`
}

type SpecInfo struct {
	ID           string  `json:"id"`
	Provider     string  `json:"provider"`
	Region       string  `json:"region"`
	Name         string  `json:"name"`
	VCPU         int     `json:"vCPU"`
	MemoryGiB    float64 `json:"memoryGiB"`
	GPU          *GPU    `json:"gpu,omitempty"`
	CostPerHour  float64 `json:"costPerHour"`
	Availability string  `json:"availability"`
	// Fallbacks are the spec IDs tried in order when this one is out of stock.
	Fallbacks []string `json:"fallbacks,omitempty"`
}

type Layer struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Status       string `json:"status"`
	Component    string `json:"component"`
	Detail       string `json:"detail,omitempty"`
	Port         int    `json:"port,omitempty"`
	DeploymentID string `json:"deploymentId,omitempty"`
	Phase        string `json:"phase,omitempty"`
	Error        string `json:"error,omitempty"`
}

type Overall struct {
	Label string `json:"label"`
	Badge string `json:"badge"`
}

type Endpoint struct {
	Kind      string `json:"kind"`
	URL       string `json:"url,omitempty"`
	Available bool   `json:"available"`
	APIKind   string `json:"apiKind,omitempty"`
	// APIKeyMasked is the key with all but its last four characters hidden.
	// The whole key is only given by POST /services/{id}/api-key.
	APIKeyMasked string `json:"apiKeyMasked,omitempty"`
	PortsOpened  bool   `json:"portsOpened"`

	// Model API: what an application or client needs besides the URL.
	RuntimeID  string `json:"runtimeId,omitempty"`
	ModelID    string `json:"modelId,omitempty"`
	ArtifactID string `json:"artifactId,omitempty"`
	// ModelName is the name the API expects in "model": the artifact's ref
	// (a Hugging Face repo id for vLLM, an Ollama tag for Ollama).
	ModelName string `json:"modelName,omitempty"`
	// ModelTasks are the catalog tasks (chat, embedding, vision-chat, ...).
	ModelTasks []string `json:"modelTasks,omitempty"`

	// Application: its name, for the setup guide.
	AppName string `json:"appName,omitempty"`
}

type Service struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	NsID        string     `json:"nsId"`
	InfraID     string     `json:"infraId"`
	NodeID      string     `json:"nodeId"`
	CSP         string     `json:"csp"`
	Region      string     `json:"region"`
	Zone        string     `json:"zone,omitempty"`
	PublicIP    string     `json:"publicIp,omitempty"`
	PrivateIP   string     `json:"privateIp,omitempty"`
	CreatedAt   string     `json:"createdAt,omitempty"`
	ManagedBy   string     `json:"managedBy,omitempty"`
	Spec        *SpecInfo  `json:"spec,omitempty"`
	Layers      []Layer    `json:"layers"`
	Overall     Overall    `json:"overall"`
	Endpoints   []Endpoint `json:"endpoints"`
	Busy        bool       `json:"busy"`
}

type Instance struct {
	InfraID   string    `json:"infraId"`
	NodeID    string    `json:"nodeId"`
	CSP       string    `json:"csp"`
	Region    string    `json:"region"`
	Status    string    `json:"status"`
	RawStatus string    `json:"rawStatus"`
	PublicIP  string    `json:"publicIp,omitempty"`
	CreatedAt string    `json:"createdAt,omitempty"`
	Spec      *SpecInfo `json:"spec,omitempty"`
	Stack     string    `json:"stack"`
	ServiceID string    `json:"serviceId,omitempty"`
	ManagedBy string    `json:"managedBy,omitempty"`
}

type Connection struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Region   string `json:"region"`
	Zone     string `json:"zone,omitempty"`
	Location string `json:"location,omitempty"`
	Verified bool   `json:"verified"`
}
