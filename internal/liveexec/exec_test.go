package liveexec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
)

// fakeTB plays CB-Tumblebug: a node created by AddNodeGroup runs after two
// status reads; a control action settles after one.
type fakeTB struct {
	mu        sync.Mutex
	nodes     map[string]*tumblebug.Node
	reads     map[string]int
	canCreate bool
	added     []tumblebug.NodeGroupReq
	controls  []string
	ip        string
	// fail makes a creation fail with a CB-Tumblebug failure class, keyed
	// "specId@zone" (that zone) or "specId" (every zone).
	fail map[string]string
	// specs overrides the spec records (availability); others are Available
	// in three zones.
	specs map[string]tumblebug.Spec
}

func newTB() *fakeTB {
	return &fakeTB{nodes: map[string]*tumblebug.Node{}, reads: map[string]int{}, canCreate: true, ip: "203.0.113.10",
		fail: map[string]string{}, specs: map[string]tumblebug.Spec{}}
}

func (f *fakeTB) Readyz(context.Context) (tumblebug.Readyz, error)            { return tumblebug.Readyz{}, nil }
func (f *fakeTB) ConnConfigs(context.Context) ([]tumblebug.ConnConfig, error) { return nil, nil }

func (f *fakeTB) Spec(_ context.Context, id string) (tumblebug.Spec, error) {
	if s, ok := f.specs[id]; ok {
		return s, nil
	}
	p := strings.Split(id, "+")
	if len(p) != 3 {
		return tumblebug.Spec{}, tumblebug.ErrNotFound
	}
	sep := ""
	if p[0] == "gcp" {
		sep = "-"
	}
	return tumblebug.Spec{ID: id, ProviderName: p[0], RegionName: p[1], CSPSpecName: p[2], AvailabilityStatus: "Available",
		AvailableZones: []string{p[1] + sep + "a", p[1] + sep + "b", p[1] + sep + "c"}}, nil
}

func (f *fakeTB) Nodes(context.Context, string) ([]tumblebug.Node, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []tumblebug.Node
	for _, n := range f.nodes {
		out = append(out, *n)
	}
	return out, nil
}

// Node answers like CB-Tumblebug's single-node read: without infraId, and
// only under the infra the node belongs to.
func (f *fakeTB) Node(_ context.Context, _, infra, id string) (tumblebug.Node, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.nodes[id]
	if ok && infra != n.InfraID {
		return tumblebug.Node{}, tumblebug.ErrNotFound
	}
	if !ok {
		return tumblebug.Node{}, tumblebug.ErrNotFound
	}
	f.reads[id]++
	switch {
	case n.Status == "Creating" && f.reads[id] >= 2:
		n.Status, n.PublicIP = "Running", f.ip
	case n.Status == "Suspending":
		n.Status, n.PublicIP = "Suspended", ""
	case n.Status == "Resuming":
		n.Status, n.PublicIP = "Running", f.ip
	case n.Status == "Terminating":
		n.Status, n.PublicIP = "Terminated", ""
	}
	c := *n
	c.InfraID = ""
	return c, nil
}

func (f *fakeTB) ReviewNodeGroup(context.Context, string, string, tumblebug.NodeGroupReq) (tumblebug.NodeGroupReview, error) {
	if !f.canCreate {
		return tumblebug.NodeGroupReview{CanCreate: false, Status: "Error", Errors: []string{"spec not available"}}, nil
	}
	return tumblebug.NodeGroupReview{CanCreate: true, Status: "Ready"}, nil
}

// AddNodeGroup places the node in the request's zone, or in the first zone
// that offers the spec, as CB-Tumblebug does. A stock-out leaves the node
// Failed with its failure record and fails the call.
func (f *fakeTB) AddNodeGroup(ctx context.Context, _, infra string, r tumblebug.NodeGroupReq) error {
	sp, _ := f.Spec(ctx, r.SpecID)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, r)
	zone := r.Zone
	if zone == "" && len(sp.AvailableZones) > 0 {
		zone = sp.AvailableZones[0]
	}
	id := r.Name + "-1"
	n := &tumblebug.Node{ID: id, Name: id, InfraID: infra, NodeGroupID: r.Name, Status: "Creating", SpecID: r.SpecID,
		CSPSpecName: sp.CSPSpecName, Label: r.Label, Region: tumblebug.NodeRegion{Region: sp.RegionName, Zone: zone}}
	f.nodes[id] = n
	class := f.fail[r.SpecID+"@"+zone]
	if class == "" {
		class = f.fail[r.SpecID]
	}
	if class != "" {
		n.Status, n.SystemMessage = "Failed", class+" in "+zone
		n.Failure = &tumblebug.ProvisioningFailure{Class: class, AttemptedZone: zone, Message: class + " in " + zone}
		return errors.New("VM " + id + ": " + class)
	}
	return nil
}

// DeleteNodeGroupSecurityGroup refuses while the group has a node, as AI-API does.
func (f *fakeTB) DeleteNodeGroupSecurityGroup(_ context.Context, _, infra, group string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, n := range f.nodes {
		if n.InfraID == infra && n.NodeGroupID == group {
			return errors.New("node left in group " + group)
		}
	}
	f.controls = append(f.controls, "sg:"+infra+"-"+group+":delete")
	return nil
}

func (f *fakeTB) DeleteFailedNode(_ context.Context, _, _, node string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.nodes[node]
	if !ok {
		return tumblebug.ErrNotFound
	}
	if n.Status != "Failed" {
		return errors.New("force delete of a node that is " + n.Status)
	}
	delete(f.nodes, node)
	f.controls = append(f.controls, node+":delete-failed")
	return nil
}

func (f *fakeTB) ControlNode(_ context.Context, _, _, node, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.controls = append(f.controls, node+":"+action)
	n := f.nodes[node]
	switch action {
	case "suspend":
		n.Status = "Suspending"
	case "terminate":
		n.Status = "Terminating"
	default:
		n.Status = "Resuming"
	}
	return nil
}

func (f *fakeTB) DeleteNode(_ context.Context, _, _, node string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.nodes[node]; !ok {
		return tumblebug.ErrNotFound
	}
	delete(f.nodes, node)
	f.controls = append(f.controls, node+":delete")
	return nil
}

// fakeAI plays AI-App: a deployment passes install-docker and the model wait,
// then runs (or fails when failNext is set); a DELETE is done after one read.
type fakeAI struct {
	mu       sync.Mutex
	seq      int
	deps     map[string]*fakeDep
	failNext bool
	instant  bool // deployments are done at the first progress read
	ip       func() string
}

type fakeDep struct {
	req    map[string]any
	status string
	reads  int
	fail   bool
	target aiapp.Target
}

func newAI(tb *fakeTB) *fakeAI {
	return &fakeAI{deps: map[string]*fakeDep{}, ip: func() string { tb.mu.Lock(); defer tb.mu.Unlock(); return tb.ip }}
}

func (f *fakeAI) Status(context.Context) (aiapp.Status, error)      { return aiapp.Status{}, nil }
func (f *fakeAI) Runtimes(context.Context) ([]aiapp.Runtime, error) { return nil, nil }
func (f *fakeAI) Models(context.Context, aiapp.ModelQuery) (aiapp.ModelList, error) {
	return aiapp.ModelList{}, nil
}
func (f *fakeAI) Model(context.Context, string) (aiapp.Model, error)              { return aiapp.Model{}, nil }
func (f *fakeAI) Apps(context.Context) ([]aiapp.App, error)                       { return nil, nil }
func (f *fakeAI) Deployments(context.Context, string) ([]aiapp.Deployment, error) { return nil, nil }
func (f *fakeAI) Logs(context.Context, string) (aiapp.Logs, error)                { return aiapp.Logs{}, nil }

func (f *fakeAI) CreateDeployment(_ context.Context, body aiapp.NewDeployment) (aiapp.Deployment, error) {
	return f.create(body)
}

func (f *fakeAI) create(body any) (aiapp.Deployment, error) {
	b, _ := json.Marshal(body)
	var req map[string]any
	_ = json.Unmarshal(b, &req)
	var parsed aiapp.NewDeployment
	_ = json.Unmarshal(b, &parsed)
	if len(parsed.Targets) == 0 || parsed.Targets[0].InfraID == "" {
		return aiapp.Deployment{}, errors.New("targets[0].infraId required") // as AI-App answers
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	id := fmt.Sprintf("dep-%d", f.seq)
	f.deps[id] = &fakeDep{req: req, status: "deploying", fail: f.failNext, target: parsed.Targets[0]}
	f.failNext = false
	return aiapp.Deployment{ID: id, Status: "pending"}, nil
}

func (f *fakeAI) Progress(_ context.Context, id string) (aiapp.Progress, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.deps[id]
	d.reads++
	node := aiapp.NodeProgress{Target: d.target}
	switch {
	case d.status == "removing":
		d.status = "removed"
		return aiapp.Progress{ID: id, Status: "removed", Done: true}, nil
	case d.status == "removed":
		return aiapp.Progress{ID: id, Status: "removed", Done: true}, nil
	case f.instant && d.status == "deploying":
		d.status = "running"
		return aiapp.Progress{ID: id, Status: "running", Done: true, Running: true}, nil
	case d.reads == 1:
		node.Phase, node.Step = "install-docker", &aiapp.ProgressStep{CurrentTask: "Install Docker Engine and the compose plugin"}
	case d.reads == 2:
		node.Phase, node.Step = "compose-up", &aiapp.ProgressStep{CurrentTask: "Wait until the service answers"}
	case d.fail:
		d.status = "failed"
		node.Error = "compose-up.yml ended with status \"error\""
		return aiapp.Progress{ID: id, Status: "failed", Done: true, Nodes: []aiapp.NodeProgress{node}}, nil
	default:
		d.status = "running"
		return aiapp.Progress{ID: id, Status: "running", Done: true, Running: true}, nil
	}
	return aiapp.Progress{ID: id, Status: "deploying", Nodes: []aiapp.NodeProgress{node}}, nil
}

func (f *fakeAI) Endpoints(context.Context, string) ([]aiapp.Endpoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []aiapp.Endpoint
	for id, d := range f.deps {
		if d.status != "running" {
			continue
		}
		ep := aiapp.Endpoint{InfraID: d.target.InfraID, NodeID: d.target.NodeID, DeploymentID: id, Type: d.req["type"].(string)}
		if inf, ok := d.req["inference"].(map[string]any); ok {
			rt := inf["runtimeId"].(string)
			ep.RuntimeID = rt
			if rt == "ollama" {
				ep.URL = "http://" + f.ip() + ":11434/v1"
			} else {
				ep.URL, ep.APIKey = "http://"+f.ip()+":8000/v1", strings.Repeat("k", 32)
			}
		}
		if app, ok := d.req["app"].(map[string]any); ok {
			ep.Name = app["name"].(string)
			ep.URLs = []aiapp.EndpointURL{{Port: 7860, URL: "http://" + f.ip() + ":7860"}}
		}
		out = append(out, ep)
	}
	return out, nil
}

func (f *fakeAI) DeleteDeployment(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deps[id].status = "removing"
	return nil
}

// Redeploy plays AI-API: the stored request again, env keys replaced.
func (f *fakeAI) Redeploy(_ context.Context, id string, env map[string]string) (aiapp.Deployment, error) {
	f.mu.Lock()
	b, _ := json.Marshal(f.deps[id].req)
	f.mu.Unlock()
	var req map[string]any
	_ = json.Unmarshal(b, &req)
	if app, ok := req["app"].(map[string]any); ok && len(env) > 0 {
		e, _ := app["env"].(map[string]any)
		if e == nil {
			e = map[string]any{}
		}
		for k, v := range env {
			e[k] = v
		}
		app["env"] = e
	}
	return f.create(req)
}

func (f *fakeAI) Deployment(_ context.Context, id string) (aiapp.Deployment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.deps[id]
	if !ok {
		return aiapp.Deployment{}, aiapp.ErrNotFound
	}
	b, _ := json.Marshal(d.req)
	var r aiapp.DeploymentRequest
	_ = json.Unmarshal(b, &r)
	return aiapp.Deployment{ID: id, Type: r.Type, Status: d.status, Request: r}, nil
}

// APIKey gives the whole key, as the endpoint list would mask it.
func (f *fakeAI) APIKey(ctx context.Context, _, infra, node string) (string, error) {
	eps, _ := f.Endpoints(ctx, "")
	for _, e := range eps {
		if e.Type == "inference" && e.InfraID == infra && e.NodeID == node {
			return e.APIKey, nil
		}
	}
	return "", nil
}

func (f *fakeAI) env(id string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deps[id].req["app"].(map[string]any)["env"].(map[string]any)
}

func newExec() (*Executor, *fakeTB, *fakeAI) {
	tb := newTB()
	ai := newAI(tb)
	e := &Executor{TB: tb, AI: ai, NS: "gpu-vm", InfraID: "gpu-vm", Images: DefaultImages, RootDiskGiB: 128,
		TBPoll: time.Millisecond, AIPoll: time.Millisecond, VMWait: time.Second, StepWait: time.Second}
	return e, tb, ai
}

func createReq(app, secret string) portal.CreateRequest {
	return portal.CreateRequest{Name: "svc-a", Description: "시험", SpecID: "aws+us-east-1+g6.2xlarge",
		ModelID: "ministral-3-8b", ArtifactID: "hf-fp8", RuntimeID: "vllm", AppName: app, AppSecret: secret}
}

func newTask(r portal.CreateRequest) *portal.Task {
	return portal.NewTaskStore().New(portal.ServiceID(r.Name, r.Name), "create", portal.CreateSteps(r))
}

func snapshot(t *portal.Task) map[string]portal.Step {
	out := map[string]portal.Step{}
	for _, s := range t.StepsSnapshot() {
		out[s.Key] = s
	}
	return out
}

func taskOf(t *portal.Task) portal.Task {
	var c portal.Task
	t.Update(func(x *portal.Task) { c = *x })
	return c
}

func TestCreateServiceLive(t *testing.T) {
	e, tb, ai := newExec()
	r := createReq("langflow", "pw-secret-1")
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)

	got := taskOf(task)
	if got.Status != portal.TaskSucceeded {
		t.Fatalf("task %s: %s %+v", got.Status, got.Error, got.Steps)
	}
	if got.ServiceID != "gpu-vm~svc-a-1" {
		t.Errorf("service id should follow the new node, got %s", got.ServiceID)
	}
	for k, s := range snapshot(task) {
		if s.Status != portal.StepDone {
			t.Errorf("step %s: %+v", k, s)
		}
	}
	add := tb.added[0]
	if add.ImageID != DefaultImages[r.SpecID] || add.RootDiskSize != 128 || add.Label["managed-by"] != portal.ManagedByPortal || add.Description != "시험" {
		t.Errorf("node group request: %+v", add)
	}
	env := ai.env("dep-2")
	if env["MODEL_BASE_URL"] != "http://203.0.113.10:8000/v1" || env["MODEL_API_KEY"] != strings.Repeat("k", 32) || env["LANGFLOW_SUPERUSER_PASSWORD"] != "pw-secret-1" {
		t.Errorf("langflow env: %v", env)
	}
	if d := snapshot(task)[portal.LayerApp].Detail; d != "http://203.0.113.10:7860" {
		t.Errorf("app step detail: %q", d)
	}
}

func TestCreateStopsAtReview(t *testing.T) {
	e, tb, _ := newExec()
	tb.canCreate = false
	r := createReq("", "")
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)
	got := taskOf(task)
	if got.Status != portal.TaskFailed || !strings.Contains(got.Error, "spec not available") || len(tb.added) != 0 {
		t.Fatalf("a failed review must not create a VM: %+v added=%d", got, len(tb.added))
	}
}

func TestCreateNeedsImage(t *testing.T) {
	e, tb, _ := newExec()
	r := createReq("", "")
	r.SpecID = "aws+us-east-1+unknown"
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)
	if got := taskOf(task); got.Status != portal.TaskFailed || len(tb.added) != 0 {
		t.Fatalf("no image should stop before the VM: %+v", got)
	}
}

func TestCreateInferenceFailureKeepsVM(t *testing.T) {
	e, tb, ai := newExec()
	ai.failNext = true
	r := createReq("dify", "")
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)
	got := taskOf(task)
	steps := snapshot(task)
	if got.Status != portal.TaskFailed || steps[portal.StepModel].Status != portal.StepFail || steps[portal.StepRuntime].Status != portal.StepDone {
		t.Fatalf("the model step should fail after the runtime came up: %+v", got.Steps)
	}
	if !strings.Contains(got.Error, "compose-up.yml") || steps[portal.LayerApp].Status != portal.StepWait {
		t.Errorf("error and app step: %q %+v", got.Error, steps[portal.LayerApp])
	}
	if n := tb.nodes["svc-a-1"]; n == nil || n.Status != "Running" {
		t.Errorf("the VM must stay: %+v", n)
	}
}

func TestLayerStopAndStart(t *testing.T) {
	e, tb, ai := newExec()
	r := createReq("langflow", "pw-secret-1")
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)
	svc := portal.Service{ID: "gpu-vm~svc-a-1", InfraID: "gpu-vm", NodeID: "svc-a-1", Layers: []portal.Layer{
		{Key: portal.LayerVM}, {Key: portal.LayerInference, DeploymentID: "dep-1"}, {Key: portal.LayerApp, DeploymentID: "dep-2"}}}
	store := portal.NewTaskStore()

	// Stop inference: the app goes down first, then the inference service.
	stop := store.New(svc.ID, "inference-stop", []portal.Step{{Key: portal.LayerApp}, {Key: portal.LayerInference}})
	e.LayerAction(context.Background(), nil, svc, portal.LayerInference, "stop", stop)
	if got := taskOf(stop); got.Status != portal.TaskSucceeded || ai.deps["dep-1"].status != "removed" || ai.deps["dep-2"].status != "removed" {
		t.Fatalf("stop: %+v", got)
	}

	// Suspend and resume the VM; the IP changes on resume.
	vmStop := store.New(svc.ID, "vm-stop", []portal.Step{{Key: portal.LayerVM}})
	e.LayerAction(context.Background(), nil, svc, portal.LayerVM, "stop", vmStop)
	tb.ip = "203.0.113.99"
	vmStart := store.New(svc.ID, "vm-start", []portal.Step{{Key: portal.LayerVM}})
	e.LayerAction(context.Background(), nil, svc, portal.LayerVM, "start", vmStart)
	if taskOf(vmStop).Status != portal.TaskSucceeded || taskOf(vmStart).Status != portal.TaskSucceeded ||
		strings.Join(tb.controls, ",") != "svc-a-1:suspend,svc-a-1:resume" {
		t.Fatalf("vm: %+v %+v %v", taskOf(vmStop), taskOf(vmStart), tb.controls)
	}

	// Start all: the same requests again; the app gets the new address and keeps its password.
	start := store.New(svc.ID, "all-start", []portal.Step{{Key: portal.LayerInference}, {Key: portal.LayerApp}})
	e.LayerAction(context.Background(), nil, svc, "all", "start", start)
	if got := taskOf(start); got.Status != portal.TaskSucceeded {
		t.Fatalf("start: %s %+v", got.Error, got.Steps)
	}
	env := ai.env("dep-4")
	if env["MODEL_BASE_URL"] != "http://203.0.113.99:8000/v1" || env["LANGFLOW_SUPERUSER_PASSWORD"] != "pw-secret-1" {
		t.Errorf("restarted app env: %v", env)
	}
	if inf := ai.deps["dep-3"].req["inference"].(map[string]any); inf["modelId"] != "ministral-3-8b" {
		t.Errorf("restarted inference request: %v", inf)
	}
}

func TestAppEnv(t *testing.T) {
	ollama := aiapp.Endpoint{URL: "http://198.51.100.7:11434/v1"}
	if env := AppEnv("open-webui", "ollama", ollama, "", nil); env["OLLAMA_BASE_URL"] != "http://198.51.100.7:11434" {
		t.Errorf("open-webui: %v", env)
	}
	if env := AppEnv("dify", "ollama", ollama, "", nil); env["VLLM_BASE_URL"] != "http://198.51.100.7:11434/v1" {
		t.Errorf("dify on ollama: %v", env)
	}
	if env := AppEnv("langflow", "ollama", aiapp.Endpoint{URL: "http://h:11434/v1", APIKey: "x"}, "", nil); env["MODEL_API_KEY"] != "" {
		t.Errorf("an Ollama service has no API key: %v", env)
	}
	if env := AppEnv("other", "vllm", ollama, "", nil); env != nil {
		t.Errorf("unknown app gets no env: %v", env)
	}
}

func TestLoadImages(t *testing.T) {
	p := t.TempDir() + "/images.json"
	if err := writeFile(p, `{"aws+us-east-1+g6.2xlarge": "", "aws+ap-northeast-2+g5.2xlarge": "ami-x"}`); err != nil {
		t.Fatal(err)
	}
	m, err := LoadImages(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m["aws+us-east-1+g6.2xlarge"]; ok || m["aws+ap-northeast-2+g5.2xlarge"] != "ami-x" || len(DefaultImages) != 3 {
		t.Errorf("images: %v (defaults must stay untouched: %d)", m, len(DefaultImages))
	}
}

func writeFile(p, s string) error { return os.WriteFile(p, []byte(s), 0o600) }

// A deployment that is done at the first poll still leaves both steps done.
func TestFastDeploymentClosesRuntime(t *testing.T) {
	e, _, ai := newExec()
	ai.instant = true
	r := createReq("", "")
	task := newTask(r)
	e.CreateService(context.Background(), nil, r, task)
	for k, st := range snapshot(task) {
		if st.Status != portal.StepDone {
			t.Errorf("step %s left %s", k, st.Status)
		}
	}
}

func TestDeleteService(t *testing.T) {
	e, tb, ai := newExec()
	r := createReq("langflow", "pw-secret-1")
	e.CreateService(context.Background(), nil, r, newTask(r))
	svc := portal.Service{ID: "gpu-vm~svc-a-1", InfraID: "gpu-vm", NodeID: "svc-a-1", ManagedBy: portal.ManagedByPortal, Layers: []portal.Layer{
		{Key: portal.LayerVM, Status: portal.StRunning}, {Key: portal.LayerInference, Status: portal.StRunning, DeploymentID: "dep-1"},
		{Key: portal.LayerApp, Status: portal.StRunning, DeploymentID: "dep-2"}}}
	steps := portal.DeleteSteps(svc)
	if keys := []string{steps[0].Key, steps[1].Key, steps[2].Key}; strings.Join(keys, ",") != "app,inference,vm" {
		t.Fatalf("delete order: %v", keys)
	}
	task := portal.NewTaskStore().New(svc.ID, "delete", steps)
	e.DeleteService(context.Background(), nil, svc, task)
	if got := taskOf(task); got.Status != portal.TaskSucceeded {
		t.Fatalf("delete: %s %+v", got.Error, got.Steps)
	}
	if ai.deps["dep-1"].status != "removed" || ai.deps["dep-2"].status != "removed" {
		t.Errorf("deployments should be down first")
	}
	if _, ok := tb.nodes["svc-a-1"]; ok || !strings.Contains(strings.Join(tb.controls, ","), "svc-a-1:terminate,svc-a-1:delete,sg:gpu-vm-svc-a:delete") {
		t.Errorf("the VM should be terminated, then its record and its group's security group deleted: %v", tb.controls)
	}
}
