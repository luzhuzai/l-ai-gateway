// Command priority runs only synthetic traffic on an ephemeral loopback H3
// endpoint. Durations in the JSON output are nanoseconds.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/signal"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/stream/experiment"
)

const (
	events     = 200
	burst      = 20
	period     = 7 * time.Millisecond
	blocks     = (32 << 20) / blockSize
	blockSize  = 16 << 10
	starvation = 20 * time.Millisecond
	seed       = 31
)

type mode struct {
	Aggregate, Priority, Claim bool
}

func (m mode) name() string {
	return fmt.Sprintf("aggregate=%t,priority=%t,claim=%t", m.Aggregate, m.Priority, m.Claim)
}

// MaxGap only covers adjacent validated content. Include initial silence
// and unfinished tails separately so a completely starved flow stays visible.
type flow struct {
	Hint                               string
	Units, Starved                     int
	First, MaxGap, MaxSilence, Elapsed time.Duration
	Complete                           bool
	start, last                        time.Time
	parsed                             []time.Time // SSE only, bounded by events
}

func (f *flow) silence(d time.Duration) {
	f.MaxSilence = max(f.MaxSilence, d)
	if d >= starvation {
		f.Starved++
	}
}

func (f *flow) progress(now time.Time) {
	if f.Units == 0 {
		f.First = now.Sub(f.start)
		f.silence(f.First)
	} else {
		gap := now.Sub(f.last)
		f.MaxGap = max(f.MaxGap, gap)
		f.silence(gap)
	}
	f.last = now
	f.Units++
}

func (f *flow) finish(now time.Time, complete bool) {
	f.Elapsed = now.Sub(f.start)
	f.Complete = complete
	if !complete {
		last := f.last
		if last.IsZero() {
			last = f.start
		}
		f.silence(now.Sub(last))
	}
}

type sample struct {
	Mode                           mode
	ALPN                           string
	Handshakes, Dispatched, Active int32
	ProbeHint                      string
	ProbeStatus                    int
	UpdateSent                     bool
	CPU, Overlap                   time.Duration
	MeanEventLag, MaxEventLag      time.Duration
	SSE, Download                  flow
	Batch                          experiment.Stats
}

func main() {
	var m mode
	flag.BoolVar(&m.Aggregate, "aggregate", false, "batch subsequent complete SSE events")
	flag.BoolVar(&m.Priority, "priority", false, "send SDK urgency hints 1 and 6")
	flag.BoolVar(&m.Claim, "claim", false, "separate V56 probe, requires -priority")
	matrix := flag.Bool("matrix", false, "compare all four combinations in seeded order")
	rounds := flag.Int("rounds", 3, "rounds per selected combination (1..100)")
	flag.Parse()
	if flag.NArg() != 0 || *rounds < 1 || *rounds > 100 || (*matrix && m != (mode{})) || (m.Claim && !m.Priority) {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := measure(ctx, *matrix, m, *rounds)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func measure(ctx context.Context, matrix bool, m mode, rounds int) error {
	modes := []mode{m}
	if matrix {
		modes = []mode{{}, {Aggregate: true}, {Priority: true}, {Priority: true, Aggregate: true}}
	}
	rng := rand.New(rand.NewPCG(seed, 20))
	out := json.NewEncoder(os.Stdout)
	for round := 1; round <= rounds; round++ {
		for _, i := range rng.Perm(len(modes)) {
			row, err := run(ctx, modes[i])
			line := struct {
				Round, Seed, Events, Burst, Blocks, BlockBytes int
				BurstPeriod, Starvation                        time.Duration
				Valid                                          bool
				sample
			}{round, seed, events, burst, blocks, blockSize, period, starvation, err == nil, row}
			if e := out.Encode(line); e != nil {
				return e
			}
			if err != nil {
				return errors.Join(errors.New("invalid H3 experiment"), err)
			}
		}
	}
	return nil
}
