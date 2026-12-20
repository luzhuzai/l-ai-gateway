package common

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
)

const tasksPath = "/gw/v1/tasks"

// TaskInput contains only the create parameters. The task service checks
// policy and deadline freshness after looking up a possible duplicate.
type TaskInput struct {
	BudgetNanos domain.Nanos `json:"budget_nanos"`
	DeadlineAt  time.Time    `json:"deadline_at"`
	MaxAttempts int32        `json:"max_attempts"`
	MaxParallel int32        `json:"max_parallel"`
	MaxSteps    int32        `json:"max_steps"`
}

// Task supplies authenticated input to separately registered task handlers.
// GET has no operation. For create, the service assigns Ref.Task on insert.
func Task(ctx context.Context) (domain.Request, TaskInput, bool) {
	if a := from(ctx); a != nil && a.task != nil {
		return a.intent.Request, *a.task, true
	}
	return domain.Request{}, TaskInput{}, false
}

func parseTask(data []byte) (TaskInput, bool) {
	var in TaskInput
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	ok := object(d, func(name string, value json.Token) bool {
		if name == "deadline_at" {
			s, ok := value.(string)
			if !ok {
				return false
			}
			at, err := time.Parse(time.RFC3339Nano, s)
			in.DeadlineAt = at.UTC()
			return err == nil
		}
		num, ok := value.(json.Number)
		if !ok {
			return false
		}
		n, err := num.Int64()
		if err != nil || n < 1 || (name != "budget_nanos" && n > math.MaxInt32) {
			return false
		}
		switch name {
		case "budget_nanos":
			in.BudgetNanos = domain.Nanos(n)
		case "max_attempts":
			in.MaxAttempts = int32(n)
		case "max_parallel":
			in.MaxParallel = int32(n)
		case "max_steps":
			in.MaxSteps = int32(n)
		default:
			return false
		}
		return true
	})
	_, err := d.Token()
	return in, ok && err == io.EOF && !in.DeadlineAt.IsZero() && in.BudgetNanos > 0 && in.MaxAttempts > 0 && in.MaxParallel > 0 && in.MaxSteps > 0
}

func (g *gateway) taskInput(ctx context.Context, w http.ResponseWriter, r *http.Request, h http.Header, a *access) domain.Reason {
	q := &a.intent.Request
	path := r.URL.Path
	a.task = &TaskInput{}
	if path == tasksPath {
		if r.Method != "POST" || !validJSONType(h.Get("Content-Type")) {
			return domain.InvalidRequest
		}
		data, reason := readBody(ctx, w, r, g.admission.limits.BodyTimeout)
		if reason != "" {
			return reason
		}
		in, ok := parseTask(data)
		if !ok {
			return domain.InvalidRequest
		}
		a.task = &in
		q.Operation = domain.TasksCreate
		return g.sign(q, h, path, in)
	}
	raw, cancel := strings.CutSuffix(strings.TrimPrefix(path, tasksPath+"/"), "/cancel")
	q.Ref.Task = domain.TaskID(identity.UUID(raw))
	if q.Ref.Task == "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		return domain.InvalidRequest
	}
	if !cancel && r.Method == "GET" {
		return ""
	}
	if !cancel || r.Method != "POST" {
		return domain.InvalidRequest
	}
	q.Operation = domain.TasksCancel
	return g.sign(q, h, tasksPath+"/"+string(q.Ref.Task)+"/cancel", nil)
}
