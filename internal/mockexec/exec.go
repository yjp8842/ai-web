// Package mockexec simulates the portal's actions on the mock world: it
// changes node, deployment and endpoint records over time the way CB-Tumblebug
// and AI-App would, without sending anything anywhere.
package mockexec

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync/atomic"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/mock"
	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
)

type Executor struct {
	W *mock.World
	// Speed scales every simulated wait (1 = demo pace, 0.01 = tests).
	Speed float64
	ipSeq atomic.Int32
}

func (e *Executor) wait(seconds float64) {
	time.Sleep(time.Duration(seconds * e.Speed * float64(time.Second)))
}

func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func ts() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (e *Executor) nextIP() string {
	return fmt.Sprintf("198.51.100.%d", 100+e.ipSeq.Add(1)) // documentation range
}

// CreateService: VM (review, then create) → runtime → model → app, each step
// mirrored on the world.
func (e *Executor) CreateService(_ context.Context, p *portal.Portal, r portal.CreateRequest, t *portal.Task) {
	t.Begin(portal.LayerVM, "")
	t.Progress(portal.LayerVM, "reviewing", "canCreate · "+r.Spec.Availability, "")
	e.wait(0.8)
	t.Progress(portal.LayerVM, "creating", "", "")
	provider := r.Spec.Provider
	node := tumblebug.Node{
		ID: r.Name, Name: r.Name, InfraID: r.Name, Status: "Creating", TargetStatus: "Running", TargetAction: "Create",
		CreatedTime: time.Now().UTC().Format("2006-01-02 15:04:05"), SpecID: r.SpecID, CSPSpecName: r.Spec.Name,
		ConnectionName: provider + "-" + r.Spec.Region, Region: tumblebug.NodeRegion{Region: r.Spec.Region},
		Label: map[string]string{"managed-by": portal.ManagedByPortal, "aimcmp.portal/service": portal.ServiceID(r.Name, r.Name),
			"aimcmp.portal/description": r.Description},
		Image: tumblebug.NodeImage{OSType: "Ubuntu 22.04"}, SSHPort: 22,
	}
	e.W.AddNode(node, tumblebug.Spec{})
	e.wait(3)
	ip := e.nextIP()
	e.W.SetNodeRunning(r.Name, r.Name, ip)
	t.Done(portal.LayerVM, r.Spec.Name+" · "+ip)

	t.Begin(portal.StepRuntime, "")
	n, _ := e.W.Node(r.Name, r.Name)
	infID := e.runInference(t, n, aiapp.InferenceReq{ModelID: r.ModelID, ArtifactID: r.ArtifactID, RuntimeID: r.RuntimeID},
		portal.StepRuntime, portal.StepModel)
	if infID == "" {
		return
	}
	if r.AppName != "" && !e.deployApp(t, r.Name, r.AppName, r.AppVersion) {
		return
	}
	t.Succeed()
}

// runInference deploys the runtime and model, reporting the phases on
// runtimeKey then modelKey (the same key for a layer action).
func (e *Executor) runInference(t *portal.Task, n tumblebug.Node, req aiapp.InferenceReq, runtimeKey, modelKey string) string {
	gpu := true
	req.GPU = &gpu
	target := aiapp.Target{Kind: "node", NsID: "mock", InfraID: n.InfraID, NodeID: n.ID}
	id := uuid()
	e.W.AddDeployment(aiapp.Deployment{ID: id, Type: "inference", Status: "pending", CreatedAt: ts(),
		Request: aiapp.DeploymentRequest{Type: "inference", Targets: []aiapp.Target{target}, Inference: &req},
		Nodes:   []aiapp.DeploymentNode{{Target: target, Status: "pending", Phase: "reading-node"}}})
	for _, ph := range []struct {
		phase, task string
		secs        float64
		done        int
	}{
		{"reading-node", "", 0.5, 0}, {"checking-ssh", "", 0.7, 0},
		{"install-docker", "Install the NVIDIA Container Toolkit", 2, 0},
		{"compose-up", "Start the project, replacing what the previous deployment left", 1.5, 0},
		{"compose-up", "Wait until the service answers", 3, 1}, {"opening-ports", "", 0.5, 2},
	} {
		e.W.SetDeployment(id, "deploying", ph.phase, ph.task, ph.done)
		t.InferenceProgress(runtimeKey, modelKey, ph.phase, ph.task, id)
		e.wait(ph.secs)
	}
	e.W.SetDeployment(id, "running", "done", "", 2)
	port := e.W.RuntimePort(req.RuntimeID)
	url := fmt.Sprintf("http://%s:%d/v1", n.PublicIP, port)
	ep := aiapp.Endpoint{NsID: "mock", InfraID: n.InfraID, NodeID: n.ID, Type: "inference", WorkKey: "ms-" + req.RuntimeID,
		DeploymentID: id, DeployedAt: ts(), RuntimeID: req.RuntimeID, ModelID: req.ModelID, ArtifactID: req.ArtifactID,
		URL: url, Ports: []int{port}, PortsOpened: true, NodeStatus: "Running", Available: true, Host: n.PublicIP}
	if req.RuntimeID == "vllm" {
		ep.APIKey = "****" + id[len(id)-4:]
		ep.HealthURL = fmt.Sprintf("http://%s:%d/health", n.PublicIP, port)
	}
	e.W.UpsertEndpoint(ep)
	t.Done(modelKey, url)
	return id
}

func (e *Executor) deployApp(t *portal.Task, nodeID, name string, version int) bool {
	t.Begin("app", "")
	n, _ := e.W.Node(nodeID, nodeID)
	return e.runApp(t, n, name, version)
}

func (e *Executor) runApp(t *portal.Task, n tumblebug.Node, name string, version int) bool {
	ports, ver, ok := e.W.AppPorts(name, version)
	if !ok {
		t.Fail("app", "응용 카탈로그에 없는 응용입니다: "+name)
		return false
	}
	target := aiapp.Target{Kind: "node", NsID: "mock", InfraID: n.InfraID, NodeID: n.ID}
	id := uuid()
	e.W.AddDeployment(aiapp.Deployment{ID: id, Type: "app", Status: "pending", CreatedAt: ts(),
		Request: aiapp.DeploymentRequest{Type: "app", Targets: []aiapp.Target{target}, App: &aiapp.AppReq{Name: name, Version: ver}},
		Nodes:   []aiapp.DeploymentNode{{Target: target, Status: "pending", Phase: "reading-node"}}})
	for _, ph := range []struct {
		phase, task string
		secs        float64
		done        int
	}{
		{"staging", "", 0.5, 0}, {"install-docker", "", 1, 0},
		{"copy-and-run", "Wait until the application answers", 3, 1}, {"opening-ports", "", 0.5, 2},
	} {
		e.W.SetDeployment(id, "deploying", ph.phase, ph.task, ph.done)
		t.Progress("app", ph.phase, ph.task, id)
		e.wait(ph.secs)
	}
	e.W.SetDeployment(id, "running", "done", "", 2)
	var urls []aiapp.EndpointURL
	for _, p := range ports {
		urls = append(urls, aiapp.EndpointURL{Port: p, URL: fmt.Sprintf("http://%s:%d", n.PublicIP, p)})
	}
	e.W.UpsertEndpoint(aiapp.Endpoint{NsID: "mock", InfraID: n.InfraID, NodeID: n.ID, Type: "app", WorkKey: "app-" + name,
		DeploymentID: id, DeployedAt: ts(), Name: name, Version: ver, URLs: urls, Ports: ports, PortsOpened: true,
		NodeStatus: "Running", Available: true, Host: n.PublicIP})
	if len(urls) > 0 {
		t.Done("app", urls[0].URL)
	} else {
		t.Done("app", "")
	}
	return true
}

func (e *Executor) removeDeployment(t *portal.Task, key string, svc portal.Service, layerIdx int, workKey string) {
	t.Begin(key, "")
	l := svc.Layers[layerIdx]
	e.W.SetDeployment(l.DeploymentID, "removing", "compose-down", "", 0)
	t.Progress(key, "compose-down", "", l.DeploymentID)
	e.wait(1.5)
	e.W.SetDeployment(l.DeploymentID, "removed", "done", "", 1)
	e.W.RemoveEndpoint(svc.InfraID, svc.NodeID, workKey)
	t.Done(key, "")
}

// LayerAction runs the steps the portal prepared, in their order.
func (e *Executor) LayerAction(ctx context.Context, p *portal.Portal, svc portal.Service, layer, action string, t *portal.Task) {
	steps := t.StepsSnapshot()
	for _, s := range steps {
		switch {
		case s.Key == portal.LayerVM && action == "start":
			t.Begin(s.Key, "")
			e.W.SetNodeStatus(svc.InfraID, svc.NodeID, "Resuming")
			e.wait(2.5)
			e.W.SetNodeRunning(svc.InfraID, svc.NodeID, "")
			t.Done(s.Key, "")
		case s.Key == portal.LayerVM && action == "stop":
			t.Begin(s.Key, "")
			e.W.SetNodeStatus(svc.InfraID, svc.NodeID, "Suspending")
			e.wait(2)
			e.W.SetNodeStatus(svc.InfraID, svc.NodeID, "Suspended")
			t.Done(s.Key, "")
		case s.Key == portal.LayerInference && action == "start":
			t.Begin(s.Key, "")
			d, err := p.AI.Deployment(ctx, svc.Layers[1].DeploymentID)
			if err != nil || d.Request.Inference == nil {
				t.Fail(s.Key, "이전 추론 배포 기록을 읽지 못했습니다")
				return
			}
			n, _ := e.W.Node(svc.InfraID, svc.NodeID)
			if e.runInference(t, n, *d.Request.Inference, s.Key, s.Key) == "" {
				return
			}
		case s.Key == portal.LayerInference && action == "stop":
			workKey := "ms-"
			if d, err := p.AI.Deployment(ctx, svc.Layers[1].DeploymentID); err == nil && d.Request.Inference != nil {
				workKey += d.Request.Inference.RuntimeID
			}
			e.removeDeployment(t, s.Key, svc, 1, workKey)
		case s.Key == portal.LayerApp && action == "start":
			t.Begin(s.Key, "")
			d, err := p.AI.Deployment(ctx, svc.Layers[2].DeploymentID)
			if err != nil || d.Request.App == nil {
				t.Fail(s.Key, "이전 응용 배포 기록을 읽지 못했습니다")
				return
			}
			n, _ := e.W.Node(svc.InfraID, svc.NodeID)
			if !e.runApp(t, n, d.Request.App.Name, d.Request.App.Version) {
				return
			}
		case s.Key == portal.LayerApp && action == "stop":
			workKey := "app-"
			if d, err := p.AI.Deployment(ctx, svc.Layers[2].DeploymentID); err == nil && d.Request.App != nil {
				workKey += d.Request.App.Name
			}
			e.removeDeployment(t, s.Key, svc, 2, workKey)
		}
	}
	t.Succeed()
}

// DeleteService takes the deployments down and drops the node.
func (e *Executor) DeleteService(ctx context.Context, p *portal.Portal, svc portal.Service, t *portal.Task) {
	for _, s := range t.StepsSnapshot() {
		switch s.Key {
		case portal.LayerApp:
			workKey := "app-"
			if d, err := p.AI.Deployment(ctx, svc.Layers[2].DeploymentID); err == nil && d.Request.App != nil {
				workKey += d.Request.App.Name
			}
			e.removeDeployment(t, s.Key, svc, 2, workKey)
		case portal.LayerInference:
			workKey := "ms-"
			if d, err := p.AI.Deployment(ctx, svc.Layers[1].DeploymentID); err == nil && d.Request.Inference != nil {
				workKey += d.Request.Inference.RuntimeID
			}
			e.removeDeployment(t, s.Key, svc, 1, workKey)
		case portal.LayerVM:
			t.Begin(s.Key, "")
			e.W.SetNodeStatus(svc.InfraID, svc.NodeID, "Terminating")
			t.Progress(s.Key, "terminating", "", "")
			e.wait(2)
			e.W.RemoveNode(svc.InfraID, svc.NodeID)
			t.Done(s.Key, "")
		}
	}
	t.Succeed()
}
