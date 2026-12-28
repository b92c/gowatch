package trace

import (
	"hash/fnv"
	"math"
	"sort"
	"sync"
	"time"
)

type Span struct {
	StartTime     time.Time         `json:"start_time"`
	Attributes    map[string]string `json:"attributes,omitempty"`
	TraceID       string            `json:"trace_id"`
	SpanID        string            `json:"span_id"`
	ParentSpanID  string            `json:"parent_span_id,omitempty"`
	ServiceName   string            `json:"service_name"`
	OperationName string            `json:"operation_name"`
	StatusCode    string            `json:"status_code"`
	Duration      time.Duration     `json:"duration"`
}

type Trace struct {
	StartTime time.Time     `json:"start_time"`
	RootSpan  *Span         `json:"root_span,omitempty"`
	TraceID   string        `json:"trace_id"`
	Spans     []*Span       `json:"spans"`
	Duration  time.Duration `json:"duration"`
	HasError  bool          `json:"has_error"`
}

const (
	MaxTraceStoreSize       = 500
	MaxSpansPerTrace        = 1000
	MaxSpansPerRequest      = 4096
	MaxTraceIDLength        = 128
	MaxSpanIDLength         = 64
	MaxServiceNameLength    = 128
	MaxOperationNameLength  = 256
	MaxStatusCodeLength     = 32
	MaxAttributesPerSpan    = 32
	MaxAttributeKeyLength   = 64
	MaxAttributeValueLength = 512
	TraceTTL                = 5 * time.Minute
)

type TraceStore struct {
	traces     map[string]*Trace
	lastSeen   map[string]time.Time
	exporter   *Exporter
	nowFn      func() time.Time
	order      []string
	sampleRate float64
	mu         sync.RWMutex
}

func NewTraceStore() *TraceStore {
	return &TraceStore{
		traces:     make(map[string]*Trace),
		lastSeen:   make(map[string]time.Time),
		nowFn:      time.Now,
		order:      make([]string, 0, MaxTraceStoreSize),
		sampleRate: 1.0,
	}
}

func (ts *TraceStore) now() time.Time {
	if ts.nowFn != nil {
		return ts.nowFn()
	}
	return time.Now()
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for i := range s {
		if i > maxBytes {
			return s[:n]
		}
		n = i
	}
	return s[:n]
}

func cloneAndSanitizeSpan(span *Span) *Span {
	cloned := *span
	cloned.SpanID = truncateUTF8(cloned.SpanID, MaxSpanIDLength)
	cloned.ParentSpanID = truncateUTF8(cloned.ParentSpanID, MaxSpanIDLength)
	cloned.ServiceName = truncateUTF8(cloned.ServiceName, MaxServiceNameLength)
	cloned.OperationName = truncateUTF8(cloned.OperationName, MaxOperationNameLength)
	cloned.StatusCode = truncateUTF8(cloned.StatusCode, MaxStatusCodeLength)
	if cloned.Duration < 0 {
		cloned.Duration = 0
	}

	if len(span.Attributes) == 0 {
		cloned.Attributes = nil
		return &cloned
	}

	limit := min(len(span.Attributes), MaxAttributesPerSpan)
	attrs := make(map[string]string, limit)
	if rawLine, ok := span.Attributes["raw_line"]; ok {
		attrs["raw_line"] = truncateUTF8(rawLine, MaxAttributeValueLength)
	}
	keys := make([]string, 0, len(span.Attributes))
	for k := range span.Attributes {
		if k == "raw_line" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, rawKey := range keys {
		if len(attrs) >= MaxAttributesPerSpan {
			break
		}
		k := truncateUTF8(rawKey, MaxAttributeKeyLength)
		v := truncateUTF8(span.Attributes[rawKey], MaxAttributeValueLength)
		attrs[k] = v
	}
	cloned.Attributes = attrs
	return &cloned
}

func (ts *TraceStore) pruneExpiredLocked(now time.Time) {
	if len(ts.order) == 0 {
		return
	}
	fresh := ts.order[:0]
	for _, id := range ts.order {
		_, hasTrace := ts.traces[id]
		seen, hasSeen := ts.lastSeen[id]
		if hasTrace && hasSeen && now.Sub(seen) <= TraceTTL {
			fresh = append(fresh, id)
		} else {
			delete(ts.traces, id)
			delete(ts.lastSeen, id)
		}
	}
	for i := len(fresh); i < len(ts.order); i++ {
		ts.order[i] = ""
	}
	ts.order = fresh
}

func (ts *TraceStore) promoteOrderLocked(id string) {
	for i, existing := range ts.order {
		if existing == id {
			copy(ts.order[i:], ts.order[i+1:])
			ts.order[len(ts.order)-1] = id
			return
		}
	}
	ts.order = append(ts.order, id)
}

// SetSampleRate configures deterministic trace sampling in [0.0, 1.0].
func (ts *TraceStore) SetSampleRate(rate float64) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if rate < 0 {
		rate = 0
	} else if rate > 1 {
		rate = 1
	}
	ts.sampleRate = rate
}

// SetExporter attaches an optional trace exporter invoked when spans arrive.
func (ts *TraceStore) SetExporter(exp *Exporter) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.exporter = exp
}

func shouldSampleTrace(traceID string, rate float64) bool {
	if rate >= 1.0 {
		return true
	}
	if rate <= 0.0 {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(traceID))
	ratio := float64(h.Sum32()) / float64(^uint32(0))
	return ratio <= rate
}

func (ts *TraceStore) AddSpan(span *Span) {
	if span == nil || span.TraceID == "" || len(span.TraceID) > MaxTraceIDLength {
		return
	}

	ts.mu.Lock()
	if !shouldSampleTrace(span.TraceID, ts.sampleRate) {
		ts.mu.Unlock()
		return
	}

	cloned := cloneAndSanitizeSpan(span)
	now := ts.now()
	ts.pruneExpiredLocked(now)

	tr, exists := ts.traces[cloned.TraceID]
	if exists {
		if rawLine := cloned.Attributes["raw_line"]; rawLine != "" {
			for _, existing := range tr.Spans {
				if existing.ServiceName == cloned.ServiceName &&
					existing.SpanID == cloned.SpanID &&
					existing.Attributes["raw_line"] == rawLine {
					ts.mu.Unlock()
					return
				}
			}
		}
		if len(tr.Spans) >= MaxSpansPerTrace {
			ts.mu.Unlock()
			return
		}
		ts.lastSeen[cloned.TraceID] = now
		ts.promoteOrderLocked(cloned.TraceID)
	} else {
		if len(ts.order) >= MaxTraceStoreSize {
			oldest := ts.order[0]
			copy(ts.order, ts.order[1:])
			ts.order[len(ts.order)-1] = ""
			ts.order = ts.order[:len(ts.order)-1]
			delete(ts.traces, oldest)
			delete(ts.lastSeen, oldest)
		}
		startTime := cloned.StartTime
		if startTime.IsZero() {
			startTime = now
		}
		tr = &Trace{
			TraceID:   cloned.TraceID,
			Spans:     make([]*Span, 0, 4),
			StartTime: startTime,
		}
		ts.traces[cloned.TraceID] = tr
		ts.lastSeen[cloned.TraceID] = now
		ts.order = append(ts.order, cloned.TraceID)
	}

	tr.Spans = append(tr.Spans, cloned)
	if cloned.ParentSpanID == "" || tr.RootSpan == nil {
		tr.RootSpan = cloned
	}
	if cloned.StatusCode == "ERROR" {
		tr.HasError = true
	}

	if !cloned.StartTime.IsZero() {
		prevEnd := tr.StartTime.Add(tr.Duration)
		if cloned.StartTime.Before(tr.StartTime) {
			tr.StartTime = cloned.StartTime
		}
		spanEnd := cloned.StartTime.Add(cloned.Duration)
		if spanEnd.After(prevEnd) {
			prevEnd = spanEnd
		}
		if prevEnd.After(tr.StartTime) {
			d := prevEnd.Sub(tr.StartTime)
			if d < 0 {
				d = math.MaxInt64
			}
			tr.Duration = d
		} else {
			tr.Duration = 0
		}
	}

	exp := ts.exporter
	var trCopy Trace
	if exp != nil {
		trCopy = *tr
		trCopy.Spans = append([]*Span(nil), tr.Spans...)
	}
	ts.mu.Unlock()

	if exp != nil {
		exp.EnqueueTrace(trCopy)
	}
}

func (ts *TraceStore) GetTraces() []Trace {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	ts.pruneExpiredLocked(ts.now())

	result := make([]Trace, 0, len(ts.order))
	for _, id := range ts.order {
		if tr, ok := ts.traces[id]; ok {
			tCopy := *tr
			tCopy.Spans = append([]*Span(nil), tr.Spans...)
			result = append(result, tCopy)
		}
	}
	return result
}

func (ts *TraceStore) GetTraceCount() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	ts.pruneExpiredLocked(ts.now())
	return len(ts.traces)
}
