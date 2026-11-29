// Package upstream carries what the adapters share: the trace ID in the
// request context and the error type for a failed upstream call.
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
)

type traceKey struct{}

func WithTraceID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, traceKey{}, id)
}

// RequestID is the x-request-id for one upstream call: the trace ID with a
// sequence number, so every call of one portal request shares the trace and
// none repeats an ID. CB-Tumblebug refuses (500) a request whose x-request-id
// it has already seen.
func RequestID(ctx context.Context) string {
	id := TraceID(ctx)
	if id == "" {
		return ""
	}
	return fmt.Sprintf("%s-%d", id, requestSeq.Add(1))
}

var requestSeq atomic.Uint64

func TraceID(ctx context.Context) string {
	id, _ := ctx.Value(traceKey{}).(string)
	return id
}

// Error is an upstream call that failed. Its message never carries the
// upstream body, so it is safe to log; the API layer shows only Service and
// Operation to the client.
type Error struct {
	Service   string
	Operation string
	Status    int
	Timeout   bool
	Err       error
	// Message is the upstream's own "message" field, cut to 300 characters,
	// set only for state-changing calls so a task can say why it failed. It
	// is not part of Error() and is never logged.
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s %s: status=%d timeout=%v: %v", e.Service, e.Operation, e.Status, e.Timeout, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

func Wrap(service, op string, status int, err error) error {
	var ne net.Error
	timeout := errors.As(err, &ne) && ne.Timeout()
	if errors.Is(err, context.DeadlineExceeded) {
		timeout = true
	}
	return &Error{Service: service, Operation: op, Status: status, Timeout: timeout, Err: err}
}

// MessageOf returns the upstream message of err, or err's text when there is none.
func MessageOf(err error) string {
	var ue *Error
	if errors.As(err, &ue) {
		if ue.Message != "" {
			return ue.Message
		}
		if ue.Timeout {
			return ue.Service + " 응답 시간 초과"
		}
		if ue.Status > 0 {
			return fmt.Sprintf("%s 오류 (HTTP %d)", ue.Service, ue.Status)
		}
		return ue.Service + "에 연결하지 못했습니다"
	}
	return err.Error()
}

// BodyMessage reads {"message": "..."} from an error body, cut to 300 characters.
func BodyMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
		Error   any    `json:"error"`
	}
	if json.Unmarshal(body, &m) != nil {
		return ""
	}
	msg := m.Message
	if msg == "" {
		if e, ok := m.Error.(string); ok {
			msg = e
		} else if e, ok := m.Error.(map[string]any); ok {
			msg, _ = e["message"].(string)
		}
	}
	if r := []rune(msg); len(r) > 300 {
		msg = string(r[:300]) + "…"
	}
	return msg
}
