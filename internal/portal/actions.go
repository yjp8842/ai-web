package portal

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"ai-web/internal/aiapp"
)

// CreateRequest is the body of POST /api/v1/services.
type CreateRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	SpecID      string `json:"specId"`
	ModelID     string `json:"modelId"`
	ArtifactID  string `json:"artifactId"`
	RuntimeID   string `json:"runtimeId"`
	AppName     string `json:"appName"`
	AppVersion  int    `json:"appVersion"`
	// AppSecret is LANGFLOW_SUPERUSER_PASSWORD for langflow. It is passed to
	// AI-App only and never stored by the BFF.
	AppSecret string `json:"appSecret,omitempty"`

	// Resolved during validation, for the executor.
	Spec     *SpecInfo      `json:"-"`
	Model    aiapp.Model    `json:"-"`
	Artifact aiapp.Artifact `json:"-"`
	Fit      FitResult      `json:"-"`
}

var nameRule = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)

// Validate checks the request against the catalog, the spec and the
// namespace, and fills the resolved fields.
func (p *Portal) Validate(ctx context.Context, r *CreateRequest) error {
	if !nameRule.MatchString(r.Name) {
		return &ValidationError{Msg: "서비스 이름은 소문자로 시작하고 소문자 · 숫자 · '-'만 쓰는 3~40자여야 합니다"}
	}
	nodes, err := p.TB.Nodes(ctx, p.NS)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.ID == r.Name || n.InfraID == r.Name || n.NodeGroupID == r.Name || n.Label[LabelServiceName] == r.Name {
			return &ConflictError{Msg: "같은 이름의 VM이 이미 있습니다: " + r.Name}
		}
	}
	if r.Spec = p.SpecInfo(ctx, r.SpecID); r.Spec == nil {
		return &ValidationError{Msg: "알 수 없는 GPU 스펙입니다: " + r.SpecID}
	}
	if r.Spec.GPU == nil {
		return &ValidationError{Msg: "GPU가 없는 스펙입니다: " + r.SpecID}
	}
	r.Model, err = p.AI.Model(ctx, r.ModelID)
	if errors.Is(err, aiapp.ErrNotFound) {
		return &ValidationError{Msg: "카탈로그에 없는 모델입니다: " + r.ModelID}
	}
	if err != nil {
		return err
	}
	found := false
	for _, a := range r.Model.Artifacts {
		if a.ID != r.ArtifactID {
			continue
		}
		r.Artifact = a
		for _, rt := range a.Runtimes {
			if r.RuntimeID == "" {
				r.RuntimeID = rt.RuntimeID
			}
			if rt.RuntimeID == r.RuntimeID {
				found = true
				r.Fit = p.judge(r.Spec, a, rt, r.Model.ContextLength)
			}
		}
	}
	if !found {
		return &ValidationError{Msg: fmt.Sprintf("모델 %s 에 아티팩트 %s / 런타임 %s 조합이 없습니다", r.ModelID, r.ArtifactID, r.RuntimeID)}
	}
	if !r.Artifact.Deployable {
		return &UnprocessableError{Msg: "지금 런타임으로 띄울 수 없는 아티팩트입니다"}
	}
	if r.Fit.Fit == FitNo {
		return &UnprocessableError{Msg: "VRAM 부족: " + r.Fit.Reason}
	}
	if r.AppName != "" {
		apps, err := p.AI.Apps(ctx)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(apps, func(a aiapp.App) bool { return a.Name == r.AppName }) {
			return &ValidationError{Msg: "응용 카탈로그에 없는 응용입니다: " + r.AppName}
		}
		if !AppFitsRuntime(r.AppName, r.RuntimeID) {
			return &ValidationError{Msg: fmt.Sprintf("%s 은(는) %s 런타임에서만 쓸 수 있습니다", r.AppName, strings.Join(AppRuntimes(r.AppName), " · "))}
		}
		if r.AppName == "langflow" && r.AppSecret == "" {
			return &ValidationError{Msg: "Langflow는 관리자 비밀번호(appSecret)가 필요합니다"}
		}
	}
	return nil
}

// appRuntimes lists the runtimes an application can use, from the AI-App
// start scripts: Open WebUI must get OLLAMA_BASE_URL, so it needs Ollama;
// Dify and Langflow take any OpenAI compatible server (vLLM, or Ollama under
// /v1). An application not listed takes any runtime.
var appRuntimes = map[string][]string{
	"open-webui": {"ollama"},
}

// AppRuntimes returns the runtimes the application can use, nil for any.
func AppRuntimes(app string) []string { return appRuntimes[app] }

// AppFitsRuntime reports whether the application can use the runtime.
func AppFitsRuntime(app, runtime string) bool {
	rs := appRuntimes[app]
	return rs == nil || slices.Contains(rs, runtime)
}

// CreateSteps are the steps of a service creation, as the mockup shows them:
// the VM through the infra framework (its review included), then the runtime,
// the model and the application through AI-App. Runtime and model are one
// AI-App deployment; InferenceProgress splits its phases between them.
func CreateSteps(r CreateRequest) []Step {
	steps := []Step{
		{Key: LayerVM, Label: "GPU-VM 생성", Detail: r.SpecID, Via: ViaInfra},
		{Key: StepRuntime, Label: "Runtime 설치 · 기동", Detail: r.RuntimeID, Via: ViaApp},
		{Key: StepModel, Label: "Model 배포 · 로드", Detail: r.ModelID, Via: ViaApp},
	}
	// The application step only when one is chosen; without it the model API
	// alone is exposed and the task has three steps.
	if r.AppName != "" {
		steps = append(steps, Step{Key: LayerApp, Label: "AI-App 배포 · Endpoint 발급", Detail: r.AppName, Via: ViaApp})
	}
	return steps
}

// refuseDryRun stops an action AI-App would not carry out. In dry-run AI-App
// only stages the files and never touches the node, while the VM step of a
// creation would still be real, so the request is refused before anything
// starts. VM-only actions go to CB-Tumblebug and are not affected.
func (p *Portal) refuseDryRun(ctx context.Context, what string) error {
	// AI-API under AIAPI_MODE=live refuses every write: say so
	// before a task starts rather than in its first step.
	if a, ok := p.AI.(interface {
		ActionsEnabled(context.Context) (bool, error)
	}); ok {
		on, err := a.ActionsEnabled(ctx)
		if err != nil {
			return err
		}
		if !on {
			return ErrNotSupported
		}
	}
	st, err := p.AI.Status(ctx)
	if err != nil {
		return err
	}
	if st.DryRun {
		return &ConflictError{Msg: "AI-App이 dry-run 모드라 " + what + "을(를) 노드에 하지 않습니다. AI-App 설정 AIAPP_TUMBLEBUG_DRY_RUN=false를 확인하세요"}
	}
	return nil
}

// CreateService validates and starts the creation task. An Idempotency-Key
// seen before returns the earlier task.
func (p *Portal) CreateService(ctx context.Context, r CreateRequest, idemKey string) (Task, error) {
	if t, ok := p.Tasks.ByIdempotencyKey(idemKey); ok {
		return t, nil
	}
	if p.Exec == nil {
		return Task{}, ErrNotSupported
	}
	if err := p.refuseDryRun(ctx, "배포"); err != nil {
		return Task{}, err
	}
	if err := p.Validate(ctx, &r); err != nil {
		return Task{}, err
	}
	t := p.Tasks.New(ServiceID(r.Name, r.Name), "create", CreateSteps(r)).Named(r.Name)
	p.Tasks.Remember(idemKey, t.ID)
	snap := t.copy() // before the executor starts writing to the task
	go p.Exec.CreateService(context.WithoutCancel(ctx), p, r, t)
	return snap, nil
}

// DeleteSteps are the steps of a service deletion: what is deployed comes
// down first (application, then inference service), then the VM goes.
func DeleteSteps(svc Service) []Step {
	var steps []Step
	for _, k := range []string{LayerApp, LayerInference} {
		for _, l := range svc.Layers {
			if l.Key == k && l.DeploymentID != "" && l.Status != StStopped {
				label := map[string]string{LayerApp: "AI-App 내리기", LayerInference: "추론 서비스 내리기"}[k]
				steps = append(steps, Step{Key: k, Label: label, Detail: l.Component, Via: ViaApp})
			}
		}
	}
	return append(steps, Step{Key: LayerVM, Label: "GPU-VM 종료 · 삭제", Detail: svc.NodeID, Via: ViaInfra})
}

// DeleteService deletes a service the portal made: its deployments come
// down and its VM is terminated and removed. A VM another organization made
// (ETRI's gpu-vm-cli nodes) is refused; ask its owner instead.
func (p *Portal) DeleteService(ctx context.Context, id string) (Task, error) {
	if p.Exec == nil {
		return Task{}, ErrNotSupported
	}
	svc, err := p.Service(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if svc.ManagedBy != ManagedByPortal {
		owner := svc.ManagedBy
		if owner == "" {
			owner = "표시 없음"
		}
		return Task{}, &ForbiddenError{Msg: "포털이 만든 VM만 삭제할 수 있습니다. 이 VM(관리: " + owner + ")은 담당 기관에 삭제를 요청하세요"}
	}
	if svc.Busy || p.Tasks.Running(svc.ID) {
		return Task{}, &ConflictError{Msg: "전환 중인 서비스입니다. 끝난 뒤 다시 시도하세요"}
	}
	steps := DeleteSteps(svc)
	if len(steps) > 1 {
		if err := p.refuseDryRun(ctx, "내리기"); err != nil {
			return Task{}, err
		}
	} else if a, ok := p.AI.(interface {
		ActionsEnabled(context.Context) (bool, error)
	}); ok {
		if on, err := a.ActionsEnabled(ctx); err != nil {
			return Task{}, err
		} else if !on {
			return Task{}, ErrNotSupported
		}
	}
	t := p.Tasks.New(svc.ID, "delete", steps).Named(svc.Name)
	snap := t.copy() // before the executor starts writing to the task
	go p.Exec.DeleteService(context.WithoutCancel(ctx), p, svc, t)
	return snap, nil
}

// LayerAction starts or stops one layer, or all with layer "all".
func (p *Portal) LayerAction(ctx context.Context, id, layer, action string) (Task, error) {
	if p.Exec == nil {
		return Task{}, ErrNotSupported
	}
	if action != "start" && action != "stop" {
		return Task{}, &ValidationError{Msg: "action은 start 또는 stop입니다"}
	}
	if layer != LayerVM && layer != LayerInference && layer != LayerApp && layer != "all" {
		return Task{}, &ValidationError{Msg: "layer는 vm · inference · app · all 중 하나입니다"}
	}
	svc, err := p.Service(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if svc.Busy || p.Tasks.Running(svc.ID) {
		return Task{}, &ConflictError{Msg: "전환 중인 서비스입니다. 끝난 뒤 다시 시도하세요"}
	}
	if err := checkLayerRule(svc, layer, action); err != nil {
		return Task{}, err
	}
	steps := layerSteps(svc, layer, action)
	if len(steps) == 0 {
		return Task{}, &ConflictError{Msg: "바꿀 계층이 없습니다"}
	}
	if slices.ContainsFunc(steps, func(s Step) bool { return s.Key != LayerVM }) {
		if err := p.refuseDryRun(ctx, "추론 · 응용 "+map[string]string{"start": "기동", "stop": "중지"}[action]); err != nil {
			return Task{}, err
		}
	}
	t := p.Tasks.New(svc.ID, layer+"-"+action, steps).Named(svc.Name)
	snap := t.copy() // before the executor starts writing to the task
	go p.Exec.LayerAction(context.WithoutCancel(ctx), p, svc, layer, action, t)
	return snap, nil
}

func layerStatus(svc Service, key string) string {
	for _, l := range svc.Layers {
		if l.Key == key {
			return l.Status
		}
	}
	return ""
}

// checkLayerRule enforces: start bottom-up, each layer needs the one below running.
func checkLayerRule(svc Service, layer, action string) error {
	if action != "start" || layer == "all" || layer == LayerVM {
		if action == "start" && layer == LayerVM && layerStatus(svc, LayerVM) == StRunning {
			return &ConflictError{Msg: "GPU-VM이 이미 실행 중입니다"}
		}
		return nil
	}
	below := LayerVM
	if layer == LayerApp {
		below = LayerInference
	}
	if layerStatus(svc, below) != StRunning {
		return &ConflictError{Msg: "하위 계층을 먼저 기동하세요: " + below}
	}
	if layerStatus(svc, layer) == StRunning {
		return &ConflictError{Msg: "이미 실행 중입니다: " + layer}
	}
	if layer == LayerInference && svc.Layers[1].DeploymentID == "" {
		return &ConflictError{Msg: "이 노드에는 기동할 추론 배포 기록이 없습니다"}
	}
	if layer == LayerApp && svc.Layers[2].DeploymentID == "" {
		return &ConflictError{Msg: "이 노드에는 기동할 응용 배포 기록이 없습니다"}
	}
	return nil
}

// layerSteps lists the steps of a layer action in execution order: start goes
// bottom-up over stopped layers, stop goes top-down over running ones.
func layerSteps(svc Service, layer, action string) []Step {
	order := []string{LayerVM, LayerInference, LayerApp}
	label := map[string]string{LayerVM: "GPU-VM", LayerInference: "추론 서비스", LayerApp: "AI-App"}
	var keys []string
	if action == "start" {
		from := slices.Index(order, layer)
		if layer == "all" {
			from = 0
		}
		to := from
		if layer == "all" {
			to = len(order) - 1
		}
		for _, k := range order[from : to+1] {
			if layerStatus(svc, k) != StRunning && (k == LayerVM || svc.Layers[slices.Index(order, k)].DeploymentID != "") {
				keys = append(keys, k)
			}
		}
	} else if layer == LayerVM {
		// Suspending the VM keeps the inference and app deployments; they come
		// back with the VM (design: VM 중지 = suspend, 배포 레코드 유지).
		if layerStatus(svc, LayerVM) == StRunning {
			keys = []string{LayerVM}
		}
	} else {
		from := slices.Index(order, layer)
		if layer == "all" {
			from = 0
		}
		for i := len(order) - 1; i >= from; i-- {
			if layerStatus(svc, order[i]) == StRunning {
				keys = append(keys, order[i])
			}
		}
	}
	verb := map[string]string{"start": "기동", "stop": "중지"}[action]
	steps := make([]Step, 0, len(keys))
	for _, k := range keys {
		via := ViaApp
		if k == LayerVM {
			via = ViaInfra
		}
		steps = append(steps, Step{Key: k, Label: label[k] + " " + verb, Via: via})
	}
	return steps
}
