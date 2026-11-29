package aiapp

import "context"

// NewDeployment is a deployment request body. Unlike DeploymentRequest
// (what the portal reads back) it carries args and env.
type NewDeployment struct {
	Type      string        `json:"type"`
	Targets   []Target      `json:"targets"`
	Inference *NewInference `json:"inference,omitempty"`
	App       *NewApp       `json:"app,omitempty"`
}

type NewInference struct {
	ModelID    string   `json:"modelId"`
	ArtifactID string   `json:"artifactId"`
	RuntimeID  string   `json:"runtimeId,omitempty"`
	GPU        *bool    `json:"gpu,omitempty"`
	Args       []string `json:"args,omitempty"`
}

type NewApp struct {
	Name    string            `json:"name"`
	Version int               `json:"version,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// Writer is what the live executor changes on the app side, through AI-API.
type Writer interface {
	// CreateDeployment sends a NewDeployment and returns the pending record.
	CreateDeployment(ctx context.Context, body NewDeployment) (Deployment, error)
	// Redeploy sends a past deployment's request again (AI-App has no
	// separate start). env replaces those app env keys and keeps the rest,
	// which stay inside AI-API.
	Redeploy(ctx context.Context, id string, env map[string]string) (Deployment, error)
	// DeleteDeployment takes the deployment down (docker compose down).
	DeleteDeployment(ctx context.Context, id string) error
	// APIKey is the whole vLLM key of the node's inference service, for an
	// application that needs it (Langflow MODEL_API_KEY) or a person who
	// registers it. Empty when the runtime has none.
	APIKey(ctx context.Context, ns, infra, node string) (string, error)
}
