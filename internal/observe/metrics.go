// Package observe collects fixed-schema gateway signals. No request data,
// URLs, headers, provider errors or ledger records go to an exporter.
package observe

import (
	"bytes"
	"fmt"
	"maps"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"time"
)

// Only package-local constants and closed enumerations may form series keys.
// Take a copy before encoding. A slow scraper must never own the registry lock.
type registry struct {
	mu     sync.Mutex
	values map[string]float64
	times  map[series]histogram
	used   func() int64
}

type series struct{ name, labels string }

var bounds = [...]float64{.0001, .001, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 120}

type histogram struct {
	buckets [len(bounds)]uint64
	count   uint64
	sum     float64
}

func (m *registry) add(key string, delta float64) {
	m.mu.Lock()
	m.values[key] += delta
	m.mu.Unlock()
}

func (m *registry) elapsed(name, labels string, start time.Time) {
	d := time.Since(start).Seconds()
	k := series{name, labels}
	m.mu.Lock()
	h := m.times[k]
	h.count++
	h.sum += d
	for i, b := range bounds {
		if d <= b {
			h.buckets[i]++
		}
	}
	m.times[k] = h
	m.mu.Unlock()
}

func (m *registry) snapshot() []byte {
	m.mu.Lock()
	values, times := maps.Clone(m.values), maps.Clone(m.times)
	m.mu.Unlock()
	if m.used != nil {
		values["gw_stream_buffer_bytes"] = float64(m.used())
	}
	var buf bytes.Buffer
	var last string
	for _, k := range slices.Sorted(maps.Keys(values)) {
		name, _, _ := strings.Cut(k, "{")
		if name != last {
			kind := "gauge"
			if strings.HasSuffix(name, "_total") {
				kind = "counter"
			}
			fmt.Fprintf(&buf, "# TYPE %s %s\n", name, kind)
			last = name
		}
		fmt.Fprintf(&buf, "%s %g\n", k, values[k])
	}
	for _, k := range slices.SortedFunc(maps.Keys(times), compareSeries) {
		if k.name != last {
			fmt.Fprintf(&buf, "# TYPE %s histogram\n", k.name)
			last = k.name
		}
		h := times[k]
		for i, b := range bounds {
			fmt.Fprintf(&buf, "%s_bucket{%s,le=\"%g\"} %d\n", k.name, k.labels, b, h.buckets[i])
		}
		fmt.Fprintf(&buf, "%s_bucket{%s,le=\"+Inf\"} %d\n", k.name, k.labels, h.count)
		fmt.Fprintf(&buf, "%s_count{%s} %d\n%s_sum{%s} %g\n", k.name, k.labels, h.count, k.name, k.labels, h.sum)
	}
	samples := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}, {Name: "/sched/pauses/total/gc:seconds"}}
	metrics.Read(samples)
	fmt.Fprintf(&buf, "# TYPE gw_alloc_bytes_total counter\ngw_alloc_bytes_total %d\n", samples[0].Value.Uint64())
	gc := samples[1].Value.Float64Histogram()
	var count uint64
	for i, n := range gc.Counts {
		count += n
		fmt.Fprintf(&buf, "gw_gc_pause_seconds_bucket{le=\"%g\"} %d\n", gc.Buckets[i+1], count)
	}
	fmt.Fprintf(&buf, "gw_gc_pause_seconds_count %d\n", count)
	return buf.Bytes()
}

func compareSeries(a, b series) int {
	if a.name != b.name {
		return strings.Compare(a.name, b.name)
	}
	return strings.Compare(a.labels, b.labels)
}
