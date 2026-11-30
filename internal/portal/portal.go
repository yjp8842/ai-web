// Package portal composes the portal's view (services, instances, catalog)
// from CB-Tumblebug and AI-App, and runs the actions behind its buttons.
package portal

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"ai-web/internal/aiapp"
	"ai-web/internal/tumblebug"
)

// ManagedByPortal is the label value the portal puts on infra it creates.
const ManagedByPortal = "ai-mcmp-portal"

// LabelServiceName is the label that keeps the name entered at creation. The
// node group name can differ from it: a creation that retries in another
// zone or spec makes a new node group (name-r2, ...). The key and values use
// only lowercase letters, digits and '-', which GCP labels also accept.
const LabelServiceName = "aimcmp-service-name"

// Executor performs the actions that change state. Mock mode has one that
// changes the in-memory world; live mode has none in the first phase.
type Executor interface {
	CreateService(ctx context.Context, p *Portal, req CreateRequest, t *Task)
	LayerAction(ctx context.Context, p *Portal, svc Service, layer, action string, t *Task)
	// DeleteService runs the steps of DeleteSteps: the application and the
	// inference service down, then the VM terminated and its record deleted.
	DeleteService(ctx context.Context, p *Portal, svc Service, t *Task)
}

type Portal struct {
	TB   tumblebug.Reader
	AI   aiapp.Reader
	NS   string
	Fit  FitRule
	Exec Executor
	Mode string
	// SpecIDs are the specs the executor can create (those with an image),
	// offered even when the namespace has no node of that spec yet.
	SpecIDs []string
	// Fallbacks are the specs a creation tries, in order, when the chosen
	// one is out of stock (shown with the spec).
	Fallbacks map[string][]string

	Tasks *TaskStore

	specMu    sync.Mutex
	specCache map[string]specEntry
	// modelCache keeps catalog models for the endpoint model names.
	modelMu    sync.Mutex
	modelCache map[string]modelEntry
}

type specEntry struct {
	spec *SpecInfo
	at   time.Time
}

const specTTL = 10 * time.Minute

type modelEntry struct {
	m  aiapp.Model
	at time.Time
}

// catalogModel is AI.Model with the same 10-minute cache as specs.
func (p *Portal) catalogModel(ctx context.Context, id string) (aiapp.Model, error) {
	p.modelMu.Lock()
	e, ok := p.modelCache[id]
	p.modelMu.Unlock()
	if ok && time.Since(e.at) < specTTL {
		return e.m, nil
	}
	m, err := p.AI.Model(ctx, id)
	if err != nil {
		return m, err
	}
	p.modelMu.Lock()
	p.modelCache[id] = modelEntry{m: m, at: time.Now()}
	p.modelMu.Unlock()
	return m, nil
}

func New(tb tumblebug.Reader, ai aiapp.Reader, ns string, fit FitRule, exec Executor, mode string) *Portal {
	return &Portal{TB: tb, AI: ai, NS: ns, Fit: fit, Exec: exec, Mode: mode, Tasks: NewTaskStore(),
		specCache: map[string]specEntry{}, modelCache: map[string]modelEntry{}}
}

// ServiceID joins infra and node; a service is one node.
func ServiceID(infraID, nodeID string) string { return infraID + "~" + nodeID }

func splitServiceID(id string) (string, string, bool) {
	i := strings.Index(id, "~")
	if i <= 0 || i == len(id)-1 {
		return "", "", false
	}
	return id[:i], id[i+1:], true
}

// SpecInfo reads a spec through a 10-minute cache. A failed read is not
// cached and returns nil, so the screen shows the node without GPU data.
func (p *Portal) SpecInfo(ctx context.Context, specID string) *SpecInfo {
	info, _ := p.specInfo(ctx, specID)
	return info
}

// specInfo is SpecInfo with the upstream error, for callers that report it.
func (p *Portal) specInfo(ctx context.Context, specID string) (*SpecInfo, error) {
	if specID == "" {
		return nil, nil
	}
	p.specMu.Lock()
	e, ok := p.specCache[specID]
	p.specMu.Unlock()
	if ok && time.Since(e.at) < specTTL {
		return e.spec, nil
	}
	s, err := p.TB.Spec(ctx, specID)
	if err != nil {
		return nil, err
	}
	info := toSpecInfo(s)
	p.specMu.Lock()
	p.specCache[specID] = specEntry{spec: info, at: time.Now()}
	p.specMu.Unlock()
	return info, nil
}

func toSpecInfo(s tumblebug.Spec) *SpecInfo {
	info := &SpecInfo{ID: s.ID, Provider: s.ProviderName, Region: s.RegionName, Name: s.CSPSpecName,
		VCPU: s.VCPU, MemoryGiB: s.MemoryGiB, CostPerHour: s.CostPerHour, Availability: s.AvailabilityStatus}
	if strings.EqualFold(s.AcceleratorType, "gpu") || s.AcceleratorCount > 0 {
		info.GPU = &GPU{Model: s.AcceleratorModel, Count: s.AcceleratorCount, MemoryGB: s.AcceleratorMemoryGB}
	}
	return info
}

// ---- status mapping ----

// VMStatus maps a Tumblebug node status to a layer status. A pending
// targetAction means the node is changing even if its status has not moved.
func VMStatus(n tumblebug.Node) string {
	if a := strings.ToLower(n.TargetAction); a != "" && a != "none" {
		switch a {
		case "suspend", "terminate", "reboot":
			return StStopping
		default:
			return StStarting
		}
	}
	switch strings.ToLower(n.Status) {
	case "running":
		return StRunning
	case "creating", "resuming", "registering":
		return StStarting
	case "suspending", "rebooting", "terminating":
		return StStopping
	case "suspended", "terminated":
		return StStopped
	case "failed":
		return StFailed
	case "":
		return StMissing
	}
	return StFailed
}

// DeploymentStatus maps an AI-App deployment status to a layer status.
func DeploymentStatus(status string) string {
	switch status {
	case "running":
		return StRunning
	case "pending", "deploying":
		return StStarting
	case "removing":
		return StStopping
	case "", "removed", "dry-run":
		return StStopped
	}
	return StFailed // failed, partial, interrupted, remove-failed
}

func overallOf(layers []Layer) (Overall, bool) {
	running, busy, failed := 0, false, false
	for _, l := range layers {
		switch l.Status {
		case StRunning:
			running++
		case StStarting, StStopping:
			busy = true
		case StFailed:
			failed = true
		}
	}
	switch {
	case busy:
		return Overall{"전환 중", "starting"}, true
	case failed:
		return Overall{"실패", "failed"}, false
	case running == len(layers):
		return Overall{"정상 운영", "running"}, false
	case len(layers) > 0 && layers[0].Status != StRunning:
		return Overall{"중지됨", "stopped"}, false
	}
	return Overall{fmt.Sprintf("부분 기동 %d/%d", running, len(layers)), "pending"}, false
}

// MaskKey hides all but the last four characters. Keys that arrive already
// masked ("****abcd") pass through.
func MaskKey(k string) string {
	if k == "" || strings.HasPrefix(k, "****") {
		return k
	}
	if len(k) <= 4 {
		return "****"
	}
	return "****" + k[len(k)-4:]
}

// ---- composition ----

type snapshot struct {
	nodes       []tumblebug.Node
	deployments []aiapp.Deployment
	endpoints   []aiapp.Endpoint
	runtimes    map[string]aiapp.Runtime
}

func (p *Portal) snapshot(ctx context.Context) (snapshot, error) {
	var s snapshot
	var err error
	if s.nodes, err = p.TB.Nodes(ctx, p.NS); err != nil {
		return s, err
	}
	if s.deployments, err = p.AI.Deployments(ctx, p.NS); err != nil {
		return s, err
	}
	if s.endpoints, err = p.AI.Endpoints(ctx, p.NS); err != nil {
		return s, err
	}
	rts, err := p.AI.Runtimes(ctx)
	if err != nil {
		return s, err
	}
	s.runtimes = map[string]aiapp.Runtime{}
	for _, r := range rts {
		s.runtimes[r.ID] = r
	}
	sort.SliceStable(s.deployments, func(i, j int) bool { return s.deployments[i].CreatedAt > s.deployments[j].CreatedAt })
	return s, nil
}

func targetsNode(d aiapp.Deployment, infraID, nodeID string) bool {
	for _, t := range d.Request.Targets {
		if t.InfraID == infraID && t.NodeID == nodeID {
			return true
		}
	}
	return false
}

// latest returns the newest real (not dry-run) deployment of a type on a node.
func (s snapshot) latest(infraID, nodeID, typ string) *aiapp.Deployment {
	for i := range s.deployments {
		d := &s.deployments[i]
		if d.Type == typ && !d.DryRun && d.Status != "dry-run" && targetsNode(*d, infraID, nodeID) {
			return d
		}
	}
	return nil
}

func (s snapshot) endpoint(infraID, nodeID, typ string) *aiapp.Endpoint {
	for i := range s.endpoints {
		e := &s.endpoints[i]
		if e.InfraID == infraID && e.NodeID == nodeID && e.Type == typ {
			return e
		}
	}
	return nil
}

func isService(s snapshot, n tumblebug.Node) bool {
	if n.Label["managed-by"] == ManagedByPortal {
		return true
	}
	return s.latest(n.InfraID, n.ID, "inference") != nil || s.latest(n.InfraID, n.ID, "app") != nil ||
		s.endpoint(n.InfraID, n.ID, "inference") != nil
}

func nodeError(d *aiapp.Deployment) string {
	for _, n := range d.Nodes {
		if n.Error != "" {
			return n.Error
		}
	}
	return ""
}

func nodePhase(d *aiapp.Deployment) string {
	for _, n := range d.Nodes {
		if n.Phase != "" {
			return n.Phase
		}
	}
	return ""
}

// serviceName is the name the screens show: for a node the portal made, the
// name entered at creation (its LabelServiceName, or for nodes made before
// that label the node group; CB-Tumblebug names its node <group>-<n>),
// otherwise the node ID.
func serviceName(n tumblebug.Node) string {
	if n.Label["managed-by"] == ManagedByPortal {
		if name := n.Label[LabelServiceName]; name != "" {
			return name
		}
		if n.NodeGroupID != "" {
			return n.NodeGroupID
		}
	}
	return n.ID
}

func (p *Portal) compose(ctx context.Context, s snapshot, n tumblebug.Node) Service {
	svc := Service{
		ID: ServiceID(n.InfraID, n.ID), Name: serviceName(n), NsID: p.NS, InfraID: n.InfraID, NodeID: n.ID,
		CSP: providerOf(n), Region: n.Region.Region, Zone: n.Region.Zone,
		PublicIP: n.PublicIP, PrivateIP: n.PrivateIP, CreatedAt: n.CreatedTime,
		ManagedBy: n.Label["managed-by"], Spec: p.SpecInfo(ctx, n.SpecID),
		Description: firstNonEmpty(n.Label["aimcmp.portal/description"], n.Description),
	}

	vm := Layer{Key: LayerVM, Label: "GPU-VM", Status: VMStatus(n), Component: n.CSPSpecName, Detail: n.Image.OSType}
	if svc.Spec != nil && svc.Spec.GPU != nil {
		vm.Detail = strings.TrimSpace(fmt.Sprintf("%s %s × %d · %.0fGB", vm.Detail, svc.Spec.GPU.Model, svc.Spec.GPU.Count, svc.Spec.GPU.MemoryGB))
	}

	inf := Layer{Key: LayerInference, Label: "추론 서비스", Status: StStopped}
	if d := s.latest(n.InfraID, n.ID, "inference"); d != nil {
		inf.Status, inf.DeploymentID, inf.Phase, inf.Error = DeploymentStatus(d.Status), d.ID, nodePhase(d), nodeError(d)
		if r := d.Request.Inference; r != nil {
			inf.Component = r.RuntimeID + " · " + r.ModelID
			inf.Detail = r.ArtifactID
			inf.Port = s.runtimes[r.RuntimeID].Port
		}
	}
	app := Layer{Key: LayerApp, Label: "AI-App", Status: StStopped}
	if d := s.latest(n.InfraID, n.ID, "app"); d != nil {
		app.Status, app.DeploymentID, app.Phase, app.Error = DeploymentStatus(d.Status), d.ID, nodePhase(d), nodeError(d)
		if r := d.Request.App; r != nil {
			app.Component = r.Name
		}
	}
	if e := s.endpoint(n.InfraID, n.ID, "app"); e != nil {
		app.Component, app.Detail = e.Name, fmt.Sprintf("v%d", e.Version)
		if len(e.Ports) > 0 {
			app.Port = e.Ports[0]
		}
	}
	svc.Layers = []Layer{vm, inf, app}
	svc.Overall, svc.Busy = overallOf(svc.Layers)

	if e := s.endpoint(n.InfraID, n.ID, "inference"); e != nil {
		kind := "OpenAI 호환"
		if e.RuntimeID == "ollama" {
			kind = "Ollama API"
		}
		svc.Endpoints = append(svc.Endpoints, Endpoint{Kind: "model-api", URL: e.URL, Available: e.Available,
			APIKind: kind, APIKeyMasked: MaskKey(e.APIKey), PortsOpened: e.PortsOpened,
			RuntimeID: e.RuntimeID, ModelID: e.ModelID, ArtifactID: e.ArtifactID})
	}
	if e := s.endpoint(n.InfraID, n.ID, "app"); e != nil {
		u := ""
		if len(e.URLs) > 0 {
			u = e.URLs[0].URL
		}
		svc.Endpoints = append(svc.Endpoints, Endpoint{Kind: "app", URL: u, Available: e.Available, PortsOpened: e.PortsOpened, AppName: e.Name})
	}
	if svc.Description == "" {
		svc.Description = stackSummary(svc.Layers)
	}
	return svc
}

func stackSummary(layers []Layer) string {
	var parts []string
	for _, l := range layers[1:] {
		if l.Component != "" {
			parts = append(parts, l.Component)
		}
	}
	if len(parts) == 0 {
		return "미배포 (GPU-VM만 있음)"
	}
	return strings.Join(parts, " · ")
}

func providerOf(n tumblebug.Node) string {
	if i := strings.Index(n.SpecID, "+"); i > 0 {
		return n.SpecID[:i]
	}
	if i := strings.Index(n.ConnectionName, "-"); i > 0 {
		return n.ConnectionName[:i]
	}
	return ""
}

// Services lists every node that carries a portal service.
func (p *Portal) Services(ctx context.Context) ([]Service, error) {
	s, err := p.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	var out []Service
	for _, n := range s.nodes {
		if isService(s, n) {
			svc := p.compose(ctx, s, n)
			p.addModelNames(ctx, svc.Endpoints)
			out = append(out, svc)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (p *Portal) Service(ctx context.Context, id string) (Service, error) {
	infraID, nodeID, ok := splitServiceID(id)
	if !ok {
		return Service{}, ErrNotFound
	}
	s, err := p.snapshot(ctx)
	if err != nil {
		return Service{}, err
	}
	for _, n := range s.nodes {
		if n.InfraID == infraID && n.ID == nodeID {
			svc := p.compose(ctx, s, n)
			p.addModelNames(ctx, svc.Endpoints)
			return svc, nil
		}
	}
	return Service{}, ErrNotFound
}

// addModelNames fills the model API endpoint with the name its API expects
// and the model's tasks, from the catalog. A catalog miss leaves them empty.
func (p *Portal) addModelNames(ctx context.Context, eps []Endpoint) {
	for i := range eps {
		e := &eps[i]
		if e.Kind != "model-api" || e.ModelID == "" {
			continue
		}
		m, err := p.catalogModel(ctx, e.ModelID)
		if err != nil {
			continue
		}
		e.ModelTasks = m.Tasks
		for _, a := range m.Artifacts {
			if a.ID == e.ArtifactID {
				e.ModelName = a.Ref
			}
		}
	}
}

// APIKey returns the whole API key of the service's inference service, for
// the person who registers it in an application. Empty when the runtime has
// no key (Ollama).
func (p *Portal) APIKey(ctx context.Context, id string) (string, error) {
	infraID, nodeID, ok := splitServiceID(id)
	if !ok {
		return "", ErrNotFound
	}
	s, err := p.snapshot(ctx)
	if err != nil {
		return "", err
	}
	e := s.endpoint(infraID, nodeID, "inference")
	if e == nil {
		return "", ErrNotFound
	}
	// Through AI-API the endpoint list is masked; the key comes on request.
	if k, ok := p.AI.(interface {
		APIKey(ctx context.Context, ns, infra, node string) (string, error)
	}); ok {
		return k.APIKey(ctx, p.NS, infraID, nodeID)
	}
	return e.APIKey, nil
}

// Instances lists every node in the namespace, service or not.
func (p *Portal) Instances(ctx context.Context) ([]Instance, error) {
	s, err := p.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Instance, 0, len(s.nodes))
	for _, n := range s.nodes {
		inst := Instance{InfraID: n.InfraID, NodeID: n.ID, CSP: providerOf(n), Region: n.Region.Region,
			Status: VMStatus(n), RawStatus: n.Status, CreatedAt: n.CreatedTime, Spec: p.SpecInfo(ctx, n.SpecID),
			ManagedBy: n.Label["managed-by"]}
		if VMStatus(n) == StRunning {
			inst.PublicIP = n.PublicIP
		}
		if isService(s, n) {
			svc := p.compose(ctx, s, n)
			inst.ServiceID, inst.Stack = svc.ID, stackSummary(svc.Layers)
		} else {
			inst.Stack = "미배포 (GPU-VM만 있음)"
		}
		out = append(out, inst)
	}
	return out, nil
}

// Connections lists the verified CSP connections, optionally for one provider.
func (p *Portal) Connections(ctx context.Context, provider string) ([]Connection, error) {
	ccs, err := p.TB.ConnConfigs(ctx)
	if err != nil {
		return nil, err
	}
	var out []Connection
	for _, c := range ccs {
		if !c.Verified || (provider != "" && !strings.EqualFold(c.ProviderName, provider)) {
			continue
		}
		conn := Connection{Name: c.ConfigName, Provider: c.ProviderName, Region: c.RegionZoneInfo.AssignedRegion,
			Zone: c.RegionZoneInfo.AssignedZone, Verified: c.Verified}
		if c.RegionDetail != nil {
			conn.Location = c.RegionDetail.Location.Display
		}
		out = append(out, conn)
	}
	return out, nil
}

// Specs lists the GPU specs the portal can offer. The first phase does not
// call recommendSpec; it offers the specs of the nodes already in the
// namespace, which are known to work, and the specs with an image (SpecIDs),
// so deleting the existing nodes does not empty the list.
func (p *Portal) Specs(ctx context.Context) ([]SpecInfo, error) {
	nodes, err := p.TB.Nodes(ctx, p.NS)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(nodes)+len(p.SpecIDs))
	for _, n := range nodes {
		ids = append(ids, n.SpecID)
	}
	ids = append(ids, p.SpecIDs...)
	seen := map[string]bool{}
	var out []SpecInfo
	var lastErr error
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		s, err := p.specInfo(ctx, id)
		if err != nil {
			lastErr = err
			continue
		}
		if s != nil && s.GPU != nil {
			si := *s
			si.Fallbacks = p.Fallbacks[id]
			out = append(out, si)
		}
	}
	// Every lookup failed: say so instead of showing an empty list.
	if len(out) == 0 && lastErr != nil {
		return nil, lastErr
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CostPerHour < out[j].CostPerHour })
	return out, nil
}

// ModelView is a catalog model with, when a spec is given, the fit of each artifact.
type ModelView struct {
	aiapp.Model
	Fits map[string]FitResult `json:"fits,omitempty"`
}

type ModelPage struct {
	Models []ModelView `json:"models"`
	Total  int         `json:"total"`
	Limit  int         `json:"limit"`
	Offset int         `json:"offset"`
}

// Models reads the catalog and, with specID, adds the fit per artifact and
// runtime ("artifactId/runtimeId"). q filters the returned page by name.
func (p *Portal) Models(ctx context.Context, mq aiapp.ModelQuery, q, specID string) (ModelPage, error) {
	var spec *SpecInfo
	if specID != "" {
		spec = p.SpecInfo(ctx, specID)
		if spec == nil {
			return ModelPage{}, &ValidationError{Msg: "알 수 없는 스펙입니다: " + specID}
		}
	}
	q = strings.ToLower(strings.TrimSpace(q))
	var models []aiapp.Model
	page := ModelPage{Limit: mq.Limit, Offset: mq.Offset}
	if q == "" {
		l, err := p.AI.Models(ctx, mq)
		if err != nil {
			return ModelPage{}, err
		}
		models, page.Total, page.Limit, page.Offset = l.Models, l.Total, l.Limit, l.Offset
	} else {
		// AI-App has no name search, so a search reads the whole filtered
		// catalog and pages the matches here; otherwise it would only see
		// the first page.
		all := mq
		all.Limit, all.Offset = 1000, 0
		var hits []aiapp.Model
		for {
			l, err := p.AI.Models(ctx, all)
			if err != nil {
				return ModelPage{}, err
			}
			for _, m := range l.Models {
				if strings.Contains(strings.ToLower(m.ID+" "+m.Name), q) {
					hits = append(hits, m)
				}
			}
			all.Offset += len(l.Models)
			if len(l.Models) == 0 || all.Offset >= l.Total {
				break
			}
		}
		page.Total = len(hits)
		start := min(mq.Offset, len(hits))
		end := len(hits)
		if mq.Limit > 0 {
			end = min(start+mq.Limit, len(hits))
		}
		models = hits[start:end]
	}
	page.Models = make([]ModelView, 0, len(models))
	for _, m := range models {
		mv := ModelView{Model: m}
		if spec != nil {
			mv.Fits = map[string]FitResult{}
			for _, a := range m.Artifacts {
				for _, r := range a.Runtimes {
					mv.Fits[a.ID+"/"+r.RuntimeID] = p.judge(spec, a, r, m.ContextLength)
				}
			}
		}
		page.Models = append(page.Models, mv)
	}
	return page, nil
}

func (p *Portal) judge(spec *SpecInfo, a aiapp.Artifact, r aiapp.ArtifactRuntime, ctxLen int) FitResult {
	if spec == nil || spec.GPU == nil {
		return FitResult{Fit: FitUnknown, Reason: "GPU가 없는 스펙입니다"}
	}
	return p.Fit.Judge(a.SizeGiB, r.RuntimeID, r.Args, ctxLen, spec.GPU.MemoryGB, spec.GPU.Count)
}

// Logs returns the AI-App logs of the latest deployments on the service's node.
func (p *Portal) Logs(ctx context.Context, id string) ([]aiapp.Logs, error) {
	svc, err := p.Service(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []aiapp.Logs
	for _, l := range svc.Layers[1:] {
		if l.DeploymentID == "" {
			continue
		}
		lg, err := p.AI.Logs(ctx, l.DeploymentID)
		if errors.Is(err, aiapp.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, lg)
	}
	return out, nil
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}
