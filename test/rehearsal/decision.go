// Package rehearsal evaluates a quiescent, one-attempt, fixed-price lab
// round. There is deliberately no verdict that can authorize a release.
package rehearsal

const local = "LOCAL-ONLY"

type evidence struct {
	generation                            uint64
	ready, watermark, reconciled          bool
	foreignHTTP                           int
	physical, requests, attempts, charges int
	spent, expected, unresolved, backlog  int
	diff                                  [4]int
}

func (e evidence) decision() string {
	if !e.ready || !e.watermark || !e.reconciled || e.foreignHTTP != 404 ||
		e.requests <= 0 || e.physical != e.requests || e.attempts != e.requests || e.charges != e.attempts ||
		e.expected <= 0 || e.spent != e.expected || e.unresolved != 0 || e.backlog != 0 || e.diff != [4]int{} {
		return "NO-GO"
	}
	return local
}
