package domain

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func checkMatrix[S ~string](t *testing.T, states []S, edges map[S][]S, change func(S, S) error) {
	t.Helper()
	all := append(slices.Clone(states), "", "unrecognized")
	for _, from := range all {
		for _, to := range all {
			err := change(from, to)
			if slices.Contains(edges[from], to) {
				if err != nil {
					t.Errorf("allowed %s -> %s: %v", from, to, err)
				}
			} else if !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("expected invalid transition for %s -> %s, got %v", from, to, err)
			}
		}
	}
}

var (
	tasks    = []TaskStatus{Active, Cancelling, TaskCancelled, Expired, Completed}
	requests = []RequestStatus{Accepted, Running, RequestSucceeded, RequestFailed, RequestCancelled, RequestUnknown}
	attempts = []AttemptStatus{Reserved, Sending, Streaming, AttemptSucceeded, AttemptFailed, AttemptCancelled, AttemptUnknown}
	billing  = []BillingStatus{Held, Settled, Released, Pending}
)

func TestTransitions(t *testing.T) {
	checkMatrix(t, tasks, map[TaskStatus][]TaskStatus{
		Active: {Cancelling, TaskCancelled, Expired}, Cancelling: {TaskCancelled},
	}, TaskStatus.Transition)
	checkMatrix(t, requests, map[RequestStatus][]RequestStatus{
		Accepted: {Running, RequestSucceeded, RequestFailed, RequestCancelled},
		Running:  {RequestSucceeded, RequestFailed, RequestCancelled, RequestUnknown},
	}, RequestStatus.Transition)
	checkMatrix(t, attempts, map[AttemptStatus][]AttemptStatus{
		Reserved:  {Sending, AttemptFailed, AttemptCancelled},
		Sending:   {Streaming, AttemptSucceeded, AttemptFailed, AttemptCancelled, AttemptUnknown},
		Streaming: {AttemptSucceeded, AttemptFailed, AttemptCancelled, AttemptUnknown},
	}, AttemptStatus.Transition)
	checkMatrix(t, billing, map[BillingStatus][]BillingStatus{
		Held: {Settled, Released, Pending}, Pending: {Settled, Released},
	}, BillingStatus.Transition)
	for _, a := range attempts {
		for _, b := range billing {
			live := a == Reserved || a == Sending || a == Streaming
			if a.ValidPair(b) != (live == (b == Held)) {
				t.Errorf("invalid pair check for %s/%s", a, b)
			}
		}
	}
}

func names[T ~string](items ...T) string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = string(v)
	}
	return strings.Join(out, ",")
}

// Compare the inline lists in the two checked-in contracts. Fail visibly if
// the contracts move to a different representation.
func TestContractEnums(t *testing.T) {
	api, err := os.ReadFile("../../contracts/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sql, err := os.ReadFile("../../contracts/ledger.sql")
	if err != nil {
		t.Fatal(err)
	}
	check := func(source []byte, pattern string, want []string) {
		t.Helper()
		var got []string
		for _, m := range regexp.MustCompile(pattern).FindAllSubmatch(source, -1) {
			got = append(got, strings.Join(strings.Fields(strings.ReplaceAll(string(m[1]), "'", "")), ""))
		}
		if !slices.Equal(got, want) {
			t.Errorf("contract lists %q, Go lists %q", got, want)
		}
	}
	states := []string{names(tasks...), names(ChatCompletions, TasksCreate, TasksCancel),
		names(requests...), names(attempts...), names(billing...)}
	check(api, `enum:\s*\[([^\]]+)\]`, append([]string{
		names(System, User, Assistant), names(Stop, Length, ContentFilter),
	}, states...))
	check(sql, `CHECK \((?:status|api_operation|billing_status) IN\s*\(([^)]+)\)`, states)
}

func TestBindingsAndSnapshot(t *testing.T) {
	if (Principal{Tenant: "t", ID: "p"}).Valid() || (Principal{Project: "p", ID: "u"}).Valid() {
		t.Fatal("missing identity scope")
	}
	for _, r := range []TaskRef{{}, {Task: "t"}, {Step: "s"}, {Task: "t", Step: "s"}} {
		if r.ValidFor(ChatCompletions) != ((r.Task == "") == (r.Step == "")) ||
			r.ValidFor(TasksCreate) != (r.Task != "" && r.Step == "") ||
			r.ValidFor(TasksCancel) != r.ValidFor(TasksCreate) || r.ValidFor("unknown") {
			t.Fatal("bad task/step binding")
		}
	}
	c := []Candidate{{Price: PriceBook{Version: "v1"}}}
	s := NewSnapshot(Policy{Version: "p1"}, c)
	c[0].Price.Version = "v2"
	s.Candidates()[0].Price.Version = "v3"
	if s.Candidates()[0].Price.Version != "v1" || s.Policy().Version != "p1" {
		t.Fatal("snapshot changed through alias")
	}
}

func TestEarliestDeadline(t *testing.T) {
	d := time.Unix(100, 0)
	var zero time.Time
	for _, tc := range [][4]time.Time{
		{d, zero, zero, d}, {d, d.Add(time.Second), zero, d},
		{d, d.Add(-time.Second), zero, d.Add(-time.Second)},
		{d, d.Add(-time.Second), d.Add(-2 * time.Second), d.Add(-2 * time.Second)},
		{zero, d, d, zero},
	} {
		if got := EarliestDeadline(tc[0], tc[1], tc[2]); !got.Equal(tc[3]) {
			t.Fatalf("got %v, want %v", got, tc[3])
		}
	}
}
