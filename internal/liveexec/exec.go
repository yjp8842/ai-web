// Package liveexec is the executor of the portal's buttons: it runs the
// deployment steps by calling AI-API, the open API Facade, which reaches
// CB-Tumblebug and AI-App. Whether the calls change real resources is
// AI-API's setting (mock simulates, live only reads, live-write writes).
//
// A service creation runs the steps the portal prepared (portal.CreateSteps):
//
//  1. GPU-VM: nodeGroupDynamicReview, then nodeGroupDynamic on the existing
//     infra, then wait until the node runs with an IP.
//  2. and 3. Runtime and Model: one AI-App inference deployment, its phases
//     split between the two steps (portal.InferenceStep).
//  4. AI-App (when chosen): env built from the inference endpoint, one AI-App
//     app deployment.
//
// A VM it created is never deleted on failure; the service shows as partly up.
package liveexec

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
	"ai-web/internal/upstream"
)

// TB is the CB-Tumblebug side the executor needs.
type TB interface {
	tumblebug.Reader
	tumblebug.Writer
}

// AI is the AI-App side the executor needs.
type AI interface {
	aiapp.Reader
	aiapp.Writer
}

// DefaultImages are the images of the three integration-VM nodes (design
// decision 10): GPU images with the NVIDIA driver that AI-App deployed onto.
var DefaultImages = map[string]string{
	"aws+us-east-1+g6.2xlarge":              "ami-04d7347cf1033bb39",
	"azure+eastus+standard_nc40ads_h100_v5": "microsoft-dsvm:ubuntu-hpc:2404:24.04.2026092501",
	"gcp+us-central1+g2-standard-8":         "https://www.googleapis.com/compute/v1/projects/ubuntu-os-accelerator-images/global/images/ubuntu-accelerator-2404-amd64-with-nvidia-580-v20261104a",
}

type Executor struct {
	TB TB
	AI AI
	NS string
	// InfraID is the infra new nodes join (gpu-vm on the integration VM).
	InfraID string
	// Images maps a spec ID to the image a new node gets.
	Images map[string]string
	// RootDiskGiB is the root disk of a new node (the integration VM uses 128).
	RootDiskGiB int

	// Polling and limits; zero means the default.
	TBPoll   time.Duration // VM state, default 10s
	AIPoll   time.Duration // AI-App progress, default 5s
	VMWait   time.Duration // VM running or suspended, default 30m
	StepWait time.Duration // one AI-App deployment or removal, default 70m
}

func (e *Executor) tbPoll() time.Duration   { return or(e.TBPoll, 10*time.Second) }
func (e *Executor) aiPoll() time.Duration   { return or(e.AIPoll, 5*time.Second) }
func (e *Executor) vmWait() time.Duration   { return or(e.VMWait, 30*time.Minute) }
func (e *Executor) stepWait() time.Duration { return or(e.StepWait, 70*time.Minute) }

func or(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// CreateService runs the creation steps on the task.
func (e *Executor) CreateService(ctx context.Context, _ *portal.Portal, r portal.CreateRequest, t *portal.Task) {
	node, ok := e.createVM(ctx, r, t)
	if !ok {
		return
	}
	target := aiapp.Target{Kind: "node", NsID: e.NS, InfraID: node.InfraID, NodeID: node.ID}

	gpu := true
	t.Begin(portal.StepRuntime, "")
	dep, err := e.AI.CreateDeployment(ctx, aiapp.NewDeployment{
		Type: "inference", Targets: []aiapp.Target{target},
		Inference: &aiapp.NewInference{ModelID: r.ModelID, ArtifactID: r.ArtifactID, RuntimeID: r.RuntimeID, GPU: &gpu},
	})
	if err != nil {
		t.Fail(portal.StepRuntime, "추론 배포 요청 실패: "+upstream.MessageOf(err))
		return
	}
	t.Progress(portal.StepRuntime, "pending", "", dep.ID)
	if !e.waitDeployment(ctx, t, dep.ID, portal.StepRuntime, portal.StepModel) {
		return
	}
	ep, err := e.inferenceEndpoint(ctx, target)
	if err != nil {
		t.Fail(portal.StepModel, "추론 주소를 읽지 못했습니다: "+upstream.MessageOf(err))
		return
	}
	t.Done(portal.StepModel, ep.URL)

	if r.AppName != "" {
		t.Begin(portal.LayerApp, "")
		if r.AppName == "langflow" && r.RuntimeID == "vllm" {
			// Langflow stores the vLLM key as MODEL_API_KEY; the endpoint list masks it.
			if key, err := e.AI.APIKey(ctx, e.NS, target.InfraID, target.NodeID); err == nil {
				ep.APIKey = key
			}
		}
		env := AppEnv(r.AppName, r.RuntimeID, ep, r.AppSecret, nil)
		dep, err := e.AI.CreateDeployment(ctx, aiapp.NewDeployment{
			Type: "app", Targets: []aiapp.Target{target},
			App: &aiapp.NewApp{Name: r.AppName, Version: r.AppVersion, Env: env},
		})
		if err != nil {
			t.Fail(portal.LayerApp, "응용 배포 요청 실패: "+upstream.MessageOf(err))
			return
		}
		t.Progress(portal.LayerApp, "pending", "", dep.ID)
		if !e.waitDeployment(ctx, t, dep.ID, portal.LayerApp, portal.LayerApp) {
			return
		}
		t.Done(portal.LayerApp, e.appURL(ctx, target, r.AppName))
	}
	t.Succeed()
}

// createVM reviews and adds the node, then waits until it runs with an IP.
func (e *Executor) createVM(ctx context.Context, r portal.CreateRequest, t *portal.Task) (tumblebug.Node, bool) {
	t.Begin(portal.LayerVM, "")
	image := e.Images[r.SpecID]
	if image == "" {
		t.Fail(portal.LayerVM, "이 GPU 스펙의 기본 이미지가 설정되어 있지 않습니다: "+r.SpecID)
		return tumblebug.Node{}, false
	}
	req := tumblebug.NodeGroupReq{
		Name: r.Name, SpecID: r.SpecID, ImageID: image, NodeGroupSize: 1, RootDiskSize: e.RootDiskGiB,
		Description: r.Description, Label: map[string]string{"managed-by": portal.ManagedByPortal},
	}

	t.Progress(portal.LayerVM, "reviewing", "", "")
	rv, err := e.TB.ReviewNodeGroup(ctx, e.NS, e.InfraID, req)
	if err != nil {
		t.Fail(portal.LayerVM, "사전 검토 실패: "+upstream.MessageOf(err))
		return tumblebug.Node{}, false
	}
	if !rv.CanCreate {
		t.Fail(portal.LayerVM, "사전 검토에서 만들 수 없다고 답했습니다: "+reviewReason(rv))
		return tumblebug.Node{}, false
	}

	t.Progress(portal.LayerVM, "creating", "", "")
	if err := e.TB.AddNodeGroup(ctx, e.NS, e.InfraID, req); err != nil {
		t.Fail(portal.LayerVM, "VM 생성 실패: "+upstream.MessageOf(err))
		return tumblebug.Node{}, false
	}
	node, err := e.findNode(ctx, r.Name)
	if err != nil {
		t.Fail(portal.LayerVM, "만든 노드를 찾지 못했습니다: "+upstream.MessageOf(err))
		return tumblebug.Node{}, false
	}
	t.SetService(portal.ServiceID(node.InfraID, node.ID))
	node, err = e.waitNode(ctx, node, "Running", true)
	if err != nil {
		t.Fail(portal.LayerVM, err.Error())
		return node, false
	}
	t.Done(portal.LayerVM, node.CSPSpecName+" · "+node.PublicIP)
	return node, true
}

func reviewReason(rv tumblebug.NodeGroupReview) string {
	parts := append([]string{}, rv.Errors...)
	if len(parts) == 0 && rv.Message != "" {
		parts = append(parts, rv.Message)
	}
	if len(parts) == 0 {
		parts = append(parts, rv.Status)
	}
	return strings.Join(parts, "; ")
}

// findNode returns the node of the new node group (its first node, name-1).
func (e *Executor) findNode(ctx context.Context, group string) (tumblebug.Node, error) {
	nodes, err := e.TB.Nodes(ctx, e.NS)
	if err != nil {
		return tumblebug.Node{}, err
	}
	var found *tumblebug.Node
	for i, n := range nodes {
		if n.InfraID != e.InfraID || (n.NodeGroupID != group && n.ID != group+"-1") {
			continue
		}
		if found == nil || n.ID < found.ID {
			found = &nodes[i]
		}
	}
	if found == nil {
		return tumblebug.Node{}, fmt.Errorf("infra %s 에 노드 그룹 %s 가 없습니다", e.InfraID, group)
	}
	return *found, nil
}

// waitNode polls the node until it reaches status (and, with needIP, has a
// public IP). A failed or terminated node ends the wait.
func (e *Executor) waitNode(ctx context.Context, n tumblebug.Node, status string, needIP bool) (tumblebug.Node, error) {
	deadline := time.Now().Add(e.vmWait())
	misses := 0
	infra := n.InfraID
	for {
		cur, err := e.TB.Node(ctx, e.NS, infra, n.ID)
		if err == nil && cur.InfraID == "" {
			// The deployment target needs it, and the next poll goes to the same infra.
			cur.InfraID = infra
		}
		switch {
		case err != nil:
			if misses++; misses >= 5 {
				return n, errors.New("VM 상태를 읽지 못했습니다: " + upstream.MessageOf(err))
			}
		case cur.Status == status && (!needIP || cur.PublicIP != ""):
			return cur, nil
		case cur.Status == "Failed" || cur.Status == "Terminated":
			return cur, fmt.Errorf("VM이 %s 상태가 되었습니다", cur.Status)
		default:
			misses, n = 0, cur
		}
		if time.Now().After(deadline) {
			return n, fmt.Errorf("VM이 %s 안에 %s 상태가 되지 않았습니다 (지금 %s)", e.vmWait(), status, n.Status)
		}
		if !sleep(ctx, e.tbPoll()) {
			return n, ctx.Err()
		}
	}
}

// waitDeployment polls AI-App progress, reporting phases on runtimeKey then
// modelKey (the same key for an application or a layer action). It fails
// the busy step when the deployment ends without running.
func (e *Executor) waitDeployment(ctx context.Context, t *portal.Task, id, runtimeKey, modelKey string) bool {
	deadline := time.Now().Add(e.stepWait())
	misses := 0
	for {
		pr, err := e.AI.Progress(ctx, id)
		if err != nil {
			if misses++; misses >= 5 {
				t.Fail(busyKey(t, modelKey), "배포 진행을 읽지 못했습니다: "+upstream.MessageOf(err))
				return false
			}
		} else {
			misses = 0
			phase, task, nodeErr := "", "", ""
			if len(pr.Nodes) > 0 {
				n := pr.Nodes[0]
				phase, nodeErr = n.Phase, n.Error
				if n.Step != nil {
					task = n.Step.CurrentTask
				}
			}
			if pr.Done {
				if pr.Running {
					// A deployment can finish between two polls: close the
					// runtime step and open the model step all the same.
					t.InferenceProgress(runtimeKey, modelKey, "done", "", id)
					return true
				}
				msg := "AI-App 배포가 " + pr.Status + " 로 끝났습니다"
				if nodeErr != "" {
					msg += ": " + nodeErr
				}
				t.Fail(busyKey(t, modelKey), msg)
				return false
			}
			if phase != "" {
				t.InferenceProgress(runtimeKey, modelKey, phase, task, id)
			}
		}
		if time.Now().After(deadline) {
			t.Fail(busyKey(t, modelKey), fmt.Sprintf("AI-App 배포가 %s 안에 끝나지 않았습니다 (배포 %s)", e.stepWait(), id))
			return false
		}
		if !sleep(ctx, e.aiPoll()) {
			t.Fail(busyKey(t, modelKey), "중단됨")
			return false
		}
	}
}

// waitRemoved polls until a DELETE has taken the deployment down.
func (e *Executor) waitRemoved(ctx context.Context, t *portal.Task, key, id string) bool {
	deadline := time.Now().Add(e.stepWait())
	for {
		pr, err := e.AI.Progress(ctx, id)
		if err == nil {
			if pr.Done {
				if pr.Status == "removed" {
					return true
				}
				t.Fail(key, "내리기가 "+pr.Status+" 로 끝났습니다")
				return false
			}
			t.Progress(key, "compose-down", "", id)
		}
		if time.Now().After(deadline) {
			t.Fail(key, fmt.Sprintf("내리기가 %s 안에 끝나지 않았습니다", e.stepWait()))
			return false
		}
		if !sleep(ctx, e.aiPoll()) {
			t.Fail(key, "중단됨")
			return false
		}
	}
}

// busyKey is the step that is running now, or fallback.
func busyKey(t *portal.Task, fallback string) string {
	for _, s := range t.StepsSnapshot() {
		if s.Status == portal.StepBusy {
			return s.Key
		}
	}
	return fallback
}

// inferenceEndpoint finds the running inference service on the node. AI-App
// lists it a moment after the deployment ends, so it retries a few times.
func (e *Executor) inferenceEndpoint(ctx context.Context, target aiapp.Target) (aiapp.Endpoint, error) {
	var last error = errors.New("추론 서비스 주소가 아직 없습니다")
	for i := 0; i < 6; i++ {
		eps, err := e.AI.Endpoints(ctx, e.NS)
		if err != nil {
			last = err
		} else {
			for _, ep := range eps {
				if ep.Type == "inference" && ep.InfraID == target.InfraID && ep.NodeID == target.NodeID && ep.URL != "" {
					return ep, nil
				}
			}
		}
		if !sleep(ctx, e.aiPoll()) {
			break
		}
	}
	return aiapp.Endpoint{}, last
}

// appURL is the first address of the application on the node, for the step detail.
func (e *Executor) appURL(ctx context.Context, target aiapp.Target, name string) string {
	eps, err := e.AI.Endpoints(ctx, e.NS)
	if err != nil {
		return ""
	}
	for _, ep := range eps {
		if ep.Type == "app" && ep.Name == name && ep.InfraID == target.InfraID && ep.NodeID == target.NodeID && len(ep.URLs) > 0 {
			return ep.URLs[0].URL
		}
	}
	return ""
}

func sleep(ctx context.Context, d time.Duration) bool {
	tm := time.NewTimer(d)
	defer tm.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-tm.C:
		return true
	}
}

var _ portal.Executor = (*Executor)(nil)
