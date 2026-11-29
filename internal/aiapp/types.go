// Package aiapp holds the AI-App management API types the portal reads and
// the clients that read them (live HTTP and an in-memory fake).
package aiapp

import (
	"context"
	"errors"
)

var ErrNotFound = errors.New("aiapp: not found")

type DependencyStatus struct {
	URL       string `json:"url"`
	Reachable bool   `json:"reachable"`
	Message   string `json:"message"`
}

type SemaphoreStatus struct {
	Reachable     bool   `json:"reachable"`
	Authenticated bool   `json:"authenticated"`
	Version       string `json:"version"`
	UIURL         string `json:"uiUrl"`
}

type Status struct {
	CheckedAt string           `json:"checkedAt"`
	DryRun    bool             `json:"dryRun"`
	OpenPorts bool             `json:"openPorts"`
	Semaphore SemaphoreStatus  `json:"semaphore"`
	Tumblebug DependencyStatus `json:"tumblebug"`
}

type Runtime struct {
	ID          string   `json:"id"`
	Image       string   `json:"image"`
	Formats     []string `json:"formats"`
	Port        int      `json:"port"`
	HealthPath  string   `json:"healthPath"`
	APIBasePath string   `json:"apiBasePath"`
}

type ArtifactRuntime struct {
	RuntimeID  string   `json:"runtimeId"`
	Args       []string `json:"args,omitempty"`
	VerifiedAt string   `json:"verifiedAt,omitempty"`
}

type Artifact struct {
	ID         string            `json:"id"`
	Source     string            `json:"source"`
	Ref        string            `json:"ref"`
	Format     string            `json:"format"`
	Precision  string            `json:"precision,omitempty"`
	Parameters string            `json:"parameters,omitempty"`
	SizeGiB    *float64          `json:"sizeGiB,omitempty"`
	Runtimes   []ArtifactRuntime `json:"runtimes"`
	Deployable bool              `json:"deployable"`
}

type Model struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Family          string     `json:"family,omitempty"`
	Publisher       string     `json:"publisher,omitempty"`
	Parameters      string     `json:"parameters,omitempty"`
	Tasks           []string   `json:"tasks"`
	InputModalities []string   `json:"inputModalities"`
	ContextLength   int        `json:"contextLength,omitempty"`
	License         string     `json:"license,omitempty"`
	Origin          string     `json:"origin,omitempty"`
	Deployable      bool       `json:"deployable"`
	Artifacts       []Artifact `json:"artifacts"`
}

type ModelQuery struct {
	Task       string
	RuntimeID  string
	Deployable *bool
	Verified   *bool
	Limit      int
	Offset     int
}

type ModelList struct {
	Models []Model `json:"models"`
	Total  int     `json:"total"`
	Limit  int     `json:"limit"`
	Offset int     `json:"offset"`
}

type AppVersion struct {
	Version   int    `json:"version"`
	Ports     []int  `json:"ports"`
	CreatedAt string `json:"createdAt"`
}

type App struct {
	Name     string       `json:"name"`
	Versions []AppVersion `json:"versions"`
}

type Target struct {
	Kind    string `json:"kind"`
	NsID    string `json:"nsId"`
	InfraID string `json:"infraId"`
	NodeID  string `json:"nodeId"`
}

type InferenceReq struct {
	ModelID    string `json:"modelId"`
	ArtifactID string `json:"artifactId"`
	RuntimeID  string `json:"runtimeId,omitempty"`
	GPU        *bool  `json:"gpu,omitempty"`
}

type AppReq struct {
	Name    string `json:"name"`
	Version int    `json:"version,omitempty"`
}

// DeploymentRequest is the request as recorded on a deployment. Env values and
// API keys are deliberately not decoded so they never reach the portal.
type DeploymentRequest struct {
	Type      string        `json:"type"`
	Targets   []Target      `json:"targets"`
	Inference *InferenceReq `json:"inference,omitempty"`
	App       *AppReq       `json:"app,omitempty"`
}

type DeploymentNode struct {
	Target Target `json:"target"`
	Status string `json:"status"`
	Phase  string `json:"phase"`
	Error  string `json:"error,omitempty"`
}

type Deployment struct {
	ID         string            `json:"id"`
	Type       string            `json:"type"`
	Status     string            `json:"status"`
	DryRun     bool              `json:"dryRun"`
	CreatedAt  string            `json:"createdAt"`
	FinishedAt string            `json:"finishedAt,omitempty"`
	Request    DeploymentRequest `json:"request"`
	Nodes      []DeploymentNode  `json:"nodes"`
}

type ProgressStep struct {
	Playbook    string `json:"playbook"`
	Status      string `json:"status"`
	CurrentTask string `json:"currentTask,omitempty"`
	StartedAt   string `json:"startedAt,omitempty"`
	FinishedAt  string `json:"finishedAt,omitempty"`
}

type NodeProgress struct {
	Target         Target        `json:"target"`
	Status         string        `json:"status"`
	Done           bool          `json:"done"`
	Phase          string        `json:"phase"`
	PhaseStartedAt string        `json:"phaseStartedAt,omitempty"`
	Step           *ProgressStep `json:"step,omitempty"`
	StepsDone      int           `json:"stepsDone"`
	StepsTotal     int           `json:"stepsTotal"`
	Error          string        `json:"error,omitempty"`
}

type Progress struct {
	ID             string         `json:"id"`
	Type           string         `json:"type"`
	Status         string         `json:"status"`
	Done           bool           `json:"done"`
	Running        bool           `json:"running"`
	CreatedAt      string         `json:"createdAt"`
	FinishedAt     string         `json:"finishedAt,omitempty"`
	ElapsedSeconds int            `json:"elapsedSeconds"`
	Nodes          []NodeProgress `json:"nodes"`
}

type LogStep struct {
	Playbook string   `json:"playbook"`
	Status   string   `json:"status"`
	Output   []string `json:"output"`
}

type LogNode struct {
	Target Target    `json:"target"`
	Status string    `json:"status"`
	Steps  []LogStep `json:"steps"`
}

type Logs struct {
	ID     string    `json:"id"`
	Status string    `json:"status"`
	Nodes  []LogNode `json:"nodes"`
}

type EndpointURL struct {
	Port int    `json:"port"`
	URL  string `json:"url"`
}

type Endpoint struct {
	NsID         string        `json:"nsId"`
	InfraID      string        `json:"infraId"`
	NodeID       string        `json:"nodeId"`
	CSP          string        `json:"csp"`
	Region       string        `json:"region"`
	NodeStatus   string        `json:"nodeStatus"`
	Available    bool          `json:"available"`
	Host         string        `json:"host,omitempty"`
	Type         string        `json:"type"`
	WorkKey      string        `json:"workKey"`
	DeploymentID string        `json:"deploymentId"`
	DeployedAt   string        `json:"deployedAt"`
	RuntimeID    string        `json:"runtimeId,omitempty"`
	ModelID      string        `json:"modelId,omitempty"`
	ArtifactID   string        `json:"artifactId,omitempty"`
	URL          string        `json:"url,omitempty"`
	HealthURL    string        `json:"healthUrl,omitempty"`
	APIKey       string        `json:"apiKey,omitempty"`
	Name         string        `json:"name,omitempty"`
	Version      int           `json:"version,omitempty"`
	URLs         []EndpointURL `json:"urls,omitempty"`
	Ports        []int         `json:"ports"`
	PortsOpened  bool          `json:"portsOpened"`
}

// Reader is everything the portal reads from AI-App.
type Reader interface {
	Status(ctx context.Context) (Status, error)
	Runtimes(ctx context.Context) ([]Runtime, error)
	Models(ctx context.Context, q ModelQuery) (ModelList, error)
	Model(ctx context.Context, id string) (Model, error)
	Apps(ctx context.Context) ([]App, error)
	Deployments(ctx context.Context, ns string) ([]Deployment, error)
	Deployment(ctx context.Context, id string) (Deployment, error)
	Progress(ctx context.Context, id string) (Progress, error)
	Logs(ctx context.Context, id string) (Logs, error)
	Endpoints(ctx context.Context, ns string) ([]Endpoint, error)
}
