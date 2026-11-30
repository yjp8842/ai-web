package portal

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"
	"sync"
	"time"
)

// Task step and task status values.
const (
	StepWait = "wait"
	StepBusy = "busy"
	StepDone = "done"
	StepFail = "failed"

	// Keys of the creation steps besides the layer keys (vm, app). The
	// inference layer shows as two steps, as in the mockup: one AI-App
	// deployment starts the runtime and then loads the model.
	StepRuntime = "runtime"
	StepModel   = "model"

	// Frameworks a step goes through, shown under the step.
	ViaInfra = "AI-Infra FW"
	ViaApp   = "AI-App FW"

	TaskRunning   = "running"
	TaskSucceeded = "succeeded"
	TaskFailed    = "failed"
)

type Step struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Status       string `json:"status"`
	Detail       string `json:"detail,omitempty"`
	Via          string `json:"via,omitempty"`
	Phase        string `json:"phase,omitempty"`
	CurrentTask  string `json:"currentTask,omitempty"`
	DeploymentID string `json:"deploymentId,omitempty"`
	StartedAt    string `json:"startedAt,omitempty"`
	FinishedAt   string `json:"finishedAt,omitempty"`
}

type Task struct {
	ID        string `json:"id"`
	ServiceID string `json:"serviceId"`
	// ServiceName is the service's name as the portal shows it (the name
	// entered at creation), so a task reads the same before and after the
	// node, and with it the service ID, exists.
	ServiceName string `json:"serviceName,omitempty"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	Steps       []Step `json:"steps"`
	CurrentStep int    `json:"currentStep"`
	Error       string `json:"error,omitempty"`
	CreatedAt   string `json:"createdAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`

	store *TaskStore
}

type TaskStore struct {
	mu          sync.RWMutex
	tasks       map[string]*Task
	idempotency map[string]string
}

func NewTaskStore() *TaskStore {
	return &TaskStore{tasks: map[string]*Task{}, idempotency: map[string]string{}}
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "task-" + hex.EncodeToString(b)
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// New creates a running task with the given steps, all waiting.
func (s *TaskStore) New(serviceID, kind string, steps []Step) *Task {
	for i := range steps {
		steps[i].Status = StepWait
	}
	t := &Task{ID: newID(), ServiceID: serviceID, Kind: kind, Status: TaskRunning, Steps: steps, CreatedAt: now(), store: s}
	s.mu.Lock()
	s.tasks[t.ID] = t
	s.mu.Unlock()
	return t
}

// ByIdempotencyKey returns the task an earlier request with the same key made.
func (s *TaskStore) ByIdempotencyKey(key string) (Task, bool) {
	if key == "" {
		return Task{}, false
	}
	s.mu.RLock()
	id, ok := s.idempotency[key]
	s.mu.RUnlock()
	if !ok {
		return Task{}, false
	}
	return s.Get(id)
}

func (s *TaskStore) Remember(key, taskID string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	s.idempotency[key] = taskID
	s.mu.Unlock()
}

// Get returns a copy, safe to encode while the task keeps running.
func (s *TaskStore) Get(id string) (Task, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, false
	}
	return t.copy(), true
}

func (s *TaskStore) List(serviceID string) []Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Task
	for _, t := range s.tasks {
		if serviceID == "" || t.ServiceID == serviceID {
			out = append(out, t.copy())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// Running reports whether the service has a task still running.
func (s *TaskStore) Running(serviceID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.tasks {
		if t.ServiceID == serviceID && t.Status == TaskRunning {
			return true
		}
	}
	return false
}

func (t *Task) copy() Task {
	c := *t
	c.Steps = append([]Step(nil), t.Steps...)
	c.store = nil
	return c
}

// Update changes the task under the store lock.
func (t *Task) Update(f func(t *Task)) {
	t.store.mu.Lock()
	defer t.store.mu.Unlock()
	f(t)
}

func (t *Task) StepIndex(key string) int {
	for i, s := range t.Steps {
		if s.Key == key {
			return i
		}
	}
	return -1
}

// Begin marks a step busy.
func (t *Task) Begin(key, detail string) {
	t.Update(func(t *Task) {
		if i := t.StepIndex(key); i >= 0 {
			t.CurrentStep = i
			t.Steps[i].Status = StepBusy
			t.Steps[i].StartedAt = now()
			if detail != "" {
				t.Steps[i].Detail = detail
			}
		}
	})
}

// Progress records the upstream phase of a busy step.
func (t *Task) Progress(key, phase, currentTask, deploymentID string) {
	t.Update(func(t *Task) {
		if i := t.StepIndex(key); i >= 0 {
			t.Steps[i].Phase, t.Steps[i].CurrentTask = phase, currentTask
			if deploymentID != "" {
				t.Steps[i].DeploymentID = deploymentID
			}
		}
	})
}

// InferenceStep says which creation step an AI-App inference phase belongs
// to. The runtime is up once compose has started its containers; waiting for
// the one-shot services (Ollama pulls the model there) and for the service to
// answer (vLLM loads the weights) is the model load, and so is opening ports.
func InferenceStep(phase, currentTask string) string {
	switch {
	case phase == "opening-ports" || phase == "done":
		return StepModel
	case phase == "compose-up" && (strings.HasPrefix(currentTask, "Wait until the service answers") ||
		strings.HasPrefix(currentTask, "Wait until the one-shot services exit")):
		return StepModel
	}
	return StepRuntime
}

// InferenceProgress records an inference phase on the runtime or the model
// step. When the phase moves to the model, the runtime step is finished and
// the model step begins. With the same key for both (a layer action) it is
// plain Progress.
func (t *Task) InferenceProgress(runtimeKey, modelKey, phase, currentTask, deploymentID string) {
	key := runtimeKey
	if modelKey != runtimeKey && InferenceStep(phase, currentTask) == StepModel {
		key = modelKey
		t.Update(func(t *Task) {
			if r := t.StepIndex(runtimeKey); r >= 0 && t.Steps[r].Status == StepBusy {
				t.Steps[r].Status, t.Steps[r].FinishedAt = StepDone, now()
				t.Steps[r].Phase, t.Steps[r].CurrentTask = "done", ""
			}
			if m := t.StepIndex(modelKey); m >= 0 && t.Steps[m].Status == StepWait {
				t.CurrentStep = m
				t.Steps[m].Status, t.Steps[m].StartedAt = StepBusy, now()
				if deploymentID != "" {
					t.Steps[m].DeploymentID = deploymentID
				}
			}
		})
	}
	t.Progress(key, phase, currentTask, deploymentID)
}

func (t *Task) Done(key, detail string) {
	t.Update(func(t *Task) {
		if i := t.StepIndex(key); i >= 0 {
			t.Steps[i].Status = StepDone
			t.Steps[i].FinishedAt = now()
			t.Steps[i].CurrentTask = ""
			t.Steps[i].Phase = "done"
			if detail != "" {
				t.Steps[i].Detail = detail
			}
		}
	})
}

// Fail fails the step and the task.
func (t *Task) Fail(key, msg string) {
	t.Update(func(t *Task) {
		if i := t.StepIndex(key); i >= 0 {
			t.Steps[i].Status = StepFail
			t.Steps[i].FinishedAt = now()
		}
		t.Status, t.Error, t.FinishedAt = TaskFailed, msg, now()
	})
}

func (t *Task) Succeed() {
	t.Update(func(t *Task) { t.Status, t.FinishedAt = TaskSucceeded, now() })
}

// StepsSnapshot returns a copy of the steps.
func (t *Task) StepsSnapshot() []Step {
	t.store.mu.RLock()
	defer t.store.mu.RUnlock()
	return append([]Step(nil), t.Steps...)
}

// Named sets the service name the task shows. Call it before the task is
// handed to an executor.
func (t *Task) Named(name string) *Task {
	t.Update(func(t *Task) { t.ServiceName = name })
	return t
}

func (t *Task) SetService(id string) {
	t.Update(func(t *Task) { t.ServiceID = id })
}
