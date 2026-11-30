package portal_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/fixtures"
	"ai-web/internal/mock"
	"ai-web/internal/mockexec"
	"ai-web/internal/portal"
	"ai-web/internal/tumblebug"
)

func newPortal(t *testing.T) (*portal.Portal, *mock.World) {
	t.Helper()
	w, err := mock.Load(fixtures.FS(), "gpu-vm")
	if err != nil {
		t.Fatal(err)
	}
	fit := portal.FitRule{VLLMMarginGiB: 4, OllamaMarginGiB: 1.5}
	return portal.New(w.TB(), w.AI(), "gpu-vm", fit, &mockexec.Executor{W: w, Speed: 0.001}, "mock"), w
}

func ptr(f float64) *float64 { return &f }

func TestFitJudge(t *testing.T) {
	r := portal.FitRule{VLLMMarginGiB: 4, OllamaMarginGiB: 1.5}
	cases := []struct {
		name    string
		size    *float64
		runtime string
		args    []string
		ctxLen  int
		mem     float64
		count   int
		want    portal.Fit
	}{
		{"small on L4", ptr(1.2), "vllm", nil, 0, 24, 1, portal.FitOK},     // 5.2/24
		{"tight on L4", ptr(16), "vllm", nil, 0, 24, 1, portal.FitTight},   // 20/24 = 0.83
		{"too big on L4", ptr(52.2), "vllm", nil, 0, 24, 1, portal.FitNo},  // 56.2/24
		{"two GPUs", ptr(30), "vllm", nil, 0, 24, 2, portal.FitOK},         // 34/48
		{"ollama margin", ptr(6.2), "ollama", nil, 0, 16, 1, portal.FitOK}, // 7.7/16
		{"unknown size", nil, "vllm", nil, 0, 24, 1, portal.FitUnknown},
		{"no gpu", ptr(1), "vllm", nil, 0, 0, 0, portal.FitUnknown},
		{"long ctx no limit", ptr(9), "vllm", nil, 262144, 24, 1, portal.FitTight},
		{"long ctx with limit", ptr(9), "vllm", []string{"--max-model-len", "32768"}, 262144, 24, 1, portal.FitOK},
	}
	for _, c := range cases {
		if got := r.Judge(c.size, c.runtime, c.args, c.ctxLen, c.mem, c.count).Fit; got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
}

func TestStatusMapping(t *testing.T) {
	vm := []struct {
		status, action, want string
	}{
		{"Running", "None", portal.StRunning}, {"Suspended", "None", portal.StStopped},
		{"Creating", "Create", portal.StStarting}, {"Running", "Suspend", portal.StStopping},
		{"Failed", "None", portal.StFailed}, {"Terminated", "", portal.StStopped},
	}
	for _, c := range vm {
		if got := portal.VMStatus(tumblebug.Node{Status: c.status, TargetAction: c.action}); got != c.want {
			t.Errorf("vm %s/%s: got %s want %s", c.status, c.action, got, c.want)
		}
	}
	dep := map[string]string{"running": portal.StRunning, "deploying": portal.StStarting, "pending": portal.StStarting,
		"removing": portal.StStopping, "removed": portal.StStopped, "": portal.StStopped, "dry-run": portal.StStopped,
		"failed": portal.StFailed, "partial": portal.StFailed, "interrupted": portal.StFailed}
	for in, want := range dep {
		if got := portal.DeploymentStatus(in); got != want {
			t.Errorf("deployment %q: got %s want %s", in, got, want)
		}
	}
}

func TestServicesFromFixtures(t *testing.T) {
	p, _ := newPortal(t)
	svcs, err := p.Services(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(svcs) != 3 {
		t.Fatalf("want 3 services (one per node), got %d", len(svcs))
	}
	byNode := map[string]portal.Service{}
	for _, s := range svcs {
		byNode[s.NodeID] = s
	}
	aws := byNode["aws-2"]
	if aws.ID != "gpu-vm~aws-2" || aws.CSP != "aws" || aws.Overall.Label != "정상 운영" {
		t.Fatalf("aws-2: %+v", aws)
	}
	if aws.Spec == nil || aws.Spec.GPU == nil || aws.Spec.GPU.Model != "NVIDIA L4" || aws.Spec.GPU.MemoryGB != 24 {
		t.Fatalf("aws-2 GPU from spec: %+v", aws.Spec)
	}
	if aws.Layers[1].Component != "vllm · qwen3-embedding-0.6b" || aws.Layers[1].Port != 8000 {
		t.Errorf("aws-2 inference layer: %+v", aws.Layers[1])
	}
	if aws.Layers[2].Component != "dify" || aws.Layers[2].Port != 80 {
		t.Errorf("aws-2 app layer: %+v", aws.Layers[2])
	}
	for _, e := range aws.Endpoints {
		if e.Kind == "model-api" && e.APIKeyMasked != "" && e.APIKeyMasked[:4] != "****" {
			t.Errorf("api key not masked: %q", e.APIKeyMasked)
		}
	}
	if byNode["azure-1"].Spec.GPU.Model != "NVIDIA H100" {
		t.Errorf("azure-1 GPU: %+v", byNode["azure-1"].Spec.GPU)
	}
	if byNode["azure-1"].Layers[2].Port != 3000 {
		t.Errorf("open-webui port: %d", byNode["azure-1"].Layers[2].Port)
	}
}

func TestModelsFitForSpec(t *testing.T) {
	p, _ := newPortal(t)
	page, err := p.Models(context.Background(), modelQuery(), "ministral", "gcp+us-central1+g2-standard-8")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Models) != 1 {
		t.Fatalf("want ministral only, got %d", len(page.Models))
	}
	// No size in the seed record → unknown, never a guessed ok.
	if f := page.Models[0].Fits["hf-fp8/vllm"].Fit; f != portal.FitUnknown {
		t.Errorf("ministral fit: %s", f)
	}
	if _, err := p.Models(context.Background(), modelQuery(), "", "no-such-spec"); err == nil {
		t.Error("unknown spec should fail")
	}
}

func TestCreateServiceMock(t *testing.T) {
	p, _ := newPortal(t)
	ctx := context.Background()
	req := portal.CreateRequest{Name: "svc-test", Description: "시험", SpecID: "aws+us-east-1+g6.2xlarge",
		ModelID: "qwen3-vl-8b", ArtifactID: "ollama-gguf", RuntimeID: "ollama", AppName: "open-webui"}
	task, err := p.CreateService(ctx, req, "key-1")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := p.CreateService(ctx, req, "key-1")
	if again.ID != task.ID {
		t.Error("same Idempotency-Key must return the same task")
	}
	final := waitTask(t, p, task.ID)
	if final.Status != portal.TaskSucceeded {
		t.Fatalf("task %s: %+v", final.Status, final)
	}
	if task.ServiceName != "svc-test" || final.ServiceName != "svc-test" {
		t.Errorf("a task shows the entered name before and after the node exists: %q, %q", task.ServiceName, final.ServiceName)
	}
	var keys []string
	for _, st := range final.Steps {
		keys = append(keys, st.Key)
		if st.Status != portal.StepDone || st.Via == "" {
			t.Errorf("step %s: %+v", st.Key, st)
		}
	}
	if strings.Join(keys, ",") != "vm,runtime,model,app" {
		t.Errorf("creation steps should follow the mockup, got %v", keys)
	}
	if final.Steps[2].DeploymentID == "" || final.Steps[2].DeploymentID != final.Steps[1].DeploymentID {
		t.Errorf("runtime and model are one AI-App deployment: %+v", final.Steps[1:3])
	}
	svc, err := p.Service(ctx, "svc-test~svc-test")
	if err != nil {
		t.Fatal(err)
	}
	if svc.Overall.Label != "정상 운영" || svc.ManagedBy != portal.ManagedByPortal || svc.Description != "시험" {
		t.Fatalf("created service: %+v", svc)
	}
	if _, err := p.CreateService(ctx, req, ""); !isConflict(err) {
		t.Errorf("duplicate name should conflict, got %v", err)
	}
}

func TestCreateValidation(t *testing.T) {
	p, _ := newPortal(t)
	ctx := context.Background()
	base := portal.CreateRequest{Name: "ok-name", SpecID: "aws+us-east-1+g6.2xlarge", ModelID: "qwen3-vl-8b", ArtifactID: "ollama-gguf", RuntimeID: "ollama"}
	bad := []func(r *portal.CreateRequest){
		func(r *portal.CreateRequest) { r.Name = "Bad Name" },
		func(r *portal.CreateRequest) { r.SpecID = "aws+nowhere+x" },
		func(r *portal.CreateRequest) { r.ModelID = "no-model" },
		func(r *portal.CreateRequest) { r.RuntimeID = "vllm" },   // ollama-gguf has no vllm
		func(r *portal.CreateRequest) { r.AppName = "langflow" }, // needs appSecret
		func(r *portal.CreateRequest) { r.AppName = "nope" },
		func(r *portal.CreateRequest) { // Open WebUI needs Ollama
			r.ModelID, r.ArtifactID, r.RuntimeID, r.AppName = "ministral-3-8b", "hf-fp8", "vllm", "open-webui"
		},
	}
	for i, f := range bad {
		r := base
		f(&r)
		if _, err := p.CreateService(ctx, r, ""); err == nil {
			t.Errorf("case %d should fail", i)
		}
	}
}

func TestLayerRules(t *testing.T) {
	p, _ := newPortal(t)
	ctx := context.Background()
	id := "gpu-vm~aws-2"
	if _, err := p.LayerAction(ctx, id, portal.LayerApp, "start"); !isConflict(err) {
		t.Errorf("starting a running app should conflict, got %v", err)
	}
	task, err := p.LayerAction(ctx, id, portal.LayerInference, "stop")
	if err != nil {
		t.Fatal(err)
	}
	if len(task.Steps) != 2 || task.Steps[0].Key != portal.LayerApp || task.Steps[1].Key != portal.LayerInference {
		t.Fatalf("stopping inference must stop the app first: %+v", task.Steps)
	}
	if task.ServiceName != "aws-2" {
		t.Errorf("a layer task shows the service name, got %q", task.ServiceName)
	}
	waitTask(t, p, task.ID)
	svc, _ := p.Service(ctx, id)
	if svc.Layers[1].Status != portal.StStopped || svc.Layers[2].Status != portal.StStopped {
		t.Fatalf("after stop: %+v", svc.Layers)
	}
	if _, err := p.LayerAction(ctx, id, portal.LayerApp, "start"); !isConflict(err) {
		t.Errorf("app start without inference should conflict, got %v", err)
	}
	task, err = p.LayerAction(ctx, id, "all", "start")
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, p, task.ID)
	svc, _ = p.Service(ctx, id)
	if svc.Overall.Label != "정상 운영" {
		t.Fatalf("after start-all: %+v", svc.Layers)
	}
	task, _ = p.LayerAction(ctx, id, portal.LayerVM, "stop")
	if len(task.Steps) != 1 {
		t.Fatalf("VM stop is a suspend only: %+v", task.Steps)
	}
	waitTask(t, p, task.ID)
	svc, _ = p.Service(ctx, id)
	if svc.Layers[0].Status != portal.StStopped || svc.Overall.Label != "중지됨" {
		t.Fatalf("after vm stop: %+v %+v", svc.Layers, svc.Overall)
	}
	for _, e := range svc.Endpoints {
		if e.Available || e.URL != "" {
			t.Errorf("suspended node must not give addresses: %+v", e)
		}
	}
}

func TestLiveHasNoExecutor(t *testing.T) {
	w, _ := mock.Load(fixtures.FS(), "gpu-vm")
	p := portal.New(w.TB(), w.AI(), "gpu-vm", portal.FitRule{}, nil, "live")
	if _, err := p.LayerAction(context.Background(), "gpu-vm~aws-2", portal.LayerVM, "stop"); !errors.Is(err, portal.ErrNotSupported) {
		t.Errorf("live mode must refuse actions, got %v", err)
	}
}

func isConflict(err error) bool {
	var c *portal.ConflictError
	return errors.As(err, &c)
}

func waitTask(t *testing.T, p *portal.Portal, id string) portal.Task {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		task, _ := p.Tasks.Get(id)
		if task.Status != portal.TaskRunning {
			return task
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("task did not finish")
	return portal.Task{}
}

func TestCreateWithoutApp(t *testing.T) {
	p, _ := newPortal(t)
	req := portal.CreateRequest{Name: "svc-noapp", SpecID: "aws+us-east-1+g6.2xlarge",
		ModelID: "ministral-3-8b", ArtifactID: "hf-fp8", RuntimeID: "vllm"}
	task, err := p.CreateService(context.Background(), req, "")
	if err != nil {
		t.Fatal(err)
	}
	final := waitTask(t, p, task.ID)
	if final.Status != portal.TaskSucceeded || len(final.Steps) != 3 || final.Steps[2].Key != portal.StepModel {
		t.Fatalf("without an application the task should end at the model step: %+v", final)
	}
}

func TestInferenceStep(t *testing.T) {
	for _, c := range []struct{ phase, task, want string }{
		{"reading-node", "", portal.StepRuntime},
		{"install-docker", "Install the NVIDIA Container Toolkit", portal.StepRuntime},
		{"compose-up", "Start the project, replacing what the previous deployment left", portal.StepRuntime},
		{"compose-up", "Wait until the one-shot services exit", portal.StepModel},
		{"compose-up", "Wait until the service answers", portal.StepModel},
		{"opening-ports", "", portal.StepModel},
	} {
		if got := portal.InferenceStep(c.phase, c.task); got != c.want {
			t.Errorf("%s / %q = %s, want %s", c.phase, c.task, got, c.want)
		}
	}
}

func TestModelSearchBeyondFirstPage(t *testing.T) {
	p, _ := newPortal(t)
	ctx := context.Background()
	// A page of 2 from the start of the catalog: the search must still find
	// a model that sits further back, and count every match.
	mq := aiapp.ModelQuery{Limit: 2}
	first, err := p.Models(ctx, mq, "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("first page: %v", ids(first.Models))
	page, err := p.Models(ctx, mq, "ministral", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Models) != 1 || page.Models[0].ID != "ministral-3-8b" || page.Total != 1 {
		t.Fatalf("search should look past the first page (first page: %v): %+v", ids(first.Models), ids(page.Models))
	}
	vllm, _ := p.Models(ctx, aiapp.ModelQuery{RuntimeID: "vllm", Limit: 1000}, "qwen3", "")
	for _, m := range vllm.Models {
		if m.ID == "qwen3-vl-8b" {
			t.Errorf("runtime filter: qwen3-vl-8b has no vLLM artifact")
		}
	}
}

func ids(ms []portal.ModelView) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func TestDryRunRefused(t *testing.T) {
	p, w := newPortal(t)
	ctx := context.Background()
	w.SetDryRun(true)
	req := portal.CreateRequest{Name: "svc-dry", SpecID: "aws+us-east-1+g6.2xlarge", ModelID: "ministral-3-8b", ArtifactID: "hf-fp8", RuntimeID: "vllm"}
	if _, err := p.CreateService(ctx, req, ""); !isConflict(err) || !strings.Contains(err.Error(), "dry-run") {
		t.Fatalf("creation in dry-run must be refused before any VM is made, got %v", err)
	}
	if _, err := p.LayerAction(ctx, "gpu-vm~aws-2", portal.LayerInference, "stop"); !isConflict(err) {
		t.Errorf("an inference action in dry-run must be refused, got %v", err)
	}
	if _, err := p.LayerAction(ctx, "gpu-vm~aws-2", portal.LayerVM, "stop"); isConflict(err) && strings.Contains(err.Error(), "dry-run") {
		t.Errorf("a VM action goes to CB-Tumblebug and is not affected by dry-run: %v", err)
	}
}

func TestDeleteOnlyPortalVMs(t *testing.T) {
	p, _ := newPortal(t)
	ctx := context.Background()
	var fe *portal.ForbiddenError
	if _, err := p.DeleteService(ctx, "gpu-vm~aws-2"); !errors.As(err, &fe) || !strings.Contains(fe.Msg, "gpu-vm-cli") {
		t.Fatalf("ETRI's VM must not be deletable from the portal, got %v", err)
	}
	req := portal.CreateRequest{Name: "svc-del", SpecID: "aws+us-east-1+g6.2xlarge", ModelID: "ministral-3-8b", ArtifactID: "hf-fp8", RuntimeID: "vllm"}
	created, err := p.CreateService(ctx, req, "")
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, p, created.ID)
	task, err := p.DeleteService(ctx, "svc-del~svc-del")
	if err != nil {
		t.Fatal(err)
	}
	if final := waitTask(t, p, task.ID); final.Status != portal.TaskSucceeded || len(final.Steps) != 2 {
		t.Fatalf("delete: %+v", final)
	}
	if _, err := p.Service(ctx, "svc-del~svc-del"); !errors.Is(err, portal.ErrNotFound) {
		t.Errorf("the deleted service should be gone, got %v", err)
	}
}

// noNodes is a namespace whose nodes were all deleted.
type noNodes struct{ tumblebug.Reader }

func (noNodes) Nodes(context.Context, string) ([]tumblebug.Node, error) { return nil, nil }

func TestSpecsWithoutNodes(t *testing.T) {
	w, err := mock.Load(fixtures.FS(), "gpu-vm")
	if err != nil {
		t.Fatal(err)
	}
	fit := portal.FitRule{VLLMMarginGiB: 4, OllamaMarginGiB: 1.5}
	p := portal.New(noNodes{w.TB()}, w.AI(), "gpu-vm", fit, &mockexec.Executor{W: w, Speed: 0.001}, "mock")
	ctx := context.Background()
	if got, err := p.Specs(ctx); err != nil || len(got) != 0 {
		t.Fatalf("no nodes, no SpecIDs: want none, got %d (%v)", len(got), err)
	}
	p.SpecIDs = []string{"gcp+us-central1+g2-standard-8"}
	got, err := p.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "gcp+us-central1+g2-standard-8" || got[0].GPU == nil {
		t.Fatalf("want the spec with an image, got %+v", got)
	}
}

func TestSpecsNoDuplicates(t *testing.T) {
	p, _ := newPortal(t)
	ctx := context.Background()
	before, err := p.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range before {
		p.SpecIDs = append(p.SpecIDs, s.ID)
	}
	after, err := p.Specs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("a spec of a node and of an image twice: %d, want %d", len(after), len(before))
	}
}

// oneNode is a namespace with a single node.
type oneNode struct {
	tumblebug.Reader
	n tumblebug.Node
}

func (o oneNode) Nodes(context.Context, string) ([]tumblebug.Node, error) {
	return []tumblebug.Node{o.n}, nil
}

func TestServiceNameIsEnteredName(t *testing.T) {
	w, err := mock.Load(fixtures.FS(), "gpu-vm")
	if err != nil {
		t.Fatal(err)
	}
	fit := portal.FitRule{VLLMMarginGiB: 4, OllamaMarginGiB: 1.5}
	for _, tc := range []struct {
		label, name, group, want string
	}{
		{portal.ManagedByPortal, "", "ai-svc-new-01", "ai-svc-new-01"},                 // made by the portal before the name label: the node group
		{portal.ManagedByPortal, "ai-svc-new-01", "ai-svc-new-01-r3", "ai-svc-new-01"}, // made on a retry: the name label
		{"gpu-vm-cli", "", "aws", "ai-svc-new-01-2"},                                   // another organization's node: its ID
	} {
		label := map[string]string{"managed-by": tc.label}
		if tc.name != "" {
			label[portal.LabelServiceName] = tc.name
		}
		n := tumblebug.Node{ID: "ai-svc-new-01-2", InfraID: "gpu-vm", NodeGroupID: tc.group, Status: "Running",
			SpecID: "gcp+us-central1+g2-standard-8", Label: label}
		p := portal.New(oneNode{w.TB(), n}, w.AI(), "gpu-vm", fit, &mockexec.Executor{W: w, Speed: 0.001}, "mock")
		svc, err := p.Service(context.Background(), "gpu-vm~ai-svc-new-01-2")
		if err != nil {
			t.Fatalf("%s: %v", tc.label, err)
		}
		if svc.Name != tc.want || svc.NodeID != "ai-svc-new-01-2" {
			t.Errorf("%s: name %q node %q, want name %q", tc.label, svc.Name, svc.NodeID, tc.want)
		}
	}
}

func TestSpecsCarryFallbacksAndNameIsTaken(t *testing.T) {
	w, err := mock.Load(fixtures.FS(), "gpu-vm")
	if err != nil {
		t.Fatal(err)
	}
	n := tumblebug.Node{ID: "svc-x-r2-1", InfraID: "gpu-vm", NodeGroupID: "svc-x-r2", Status: "Running", SpecID: "aws+us-east-1+g6.2xlarge",
		Label: map[string]string{"managed-by": portal.ManagedByPortal, portal.LabelServiceName: "svc-x"}}
	p := portal.New(oneNode{w.TB(), n}, w.AI(), "gpu-vm", portal.FitRule{VLLMMarginGiB: 4, OllamaMarginGiB: 1.5}, &mockexec.Executor{W: w, Speed: 0.001}, "mock")
	p.Fallbacks = map[string][]string{"aws+us-east-1+g6.2xlarge": {"aws+us-east-1+g6.4xlarge"}}
	specs, err := p.Specs(context.Background())
	if err != nil || len(specs) != 1 || !slices.Equal(specs[0].Fallbacks, []string{"aws+us-east-1+g6.4xlarge"}) {
		t.Fatalf("the spec should carry its fallbacks: %+v %v", specs, err)
	}
	r := portal.CreateRequest{Name: "svc-x", SpecID: "aws+us-east-1+g6.2xlarge", ModelID: "qwen3-vl-8b", ArtifactID: "ollama-gguf", RuntimeID: "ollama"}
	if err := p.Validate(context.Background(), &r); !isConflict(err) {
		t.Errorf("a name kept in the label is taken, got %v", err)
	}
}
