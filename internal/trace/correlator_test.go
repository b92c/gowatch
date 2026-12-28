package trace

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTraceStoreAddSpanAndEviction(t *testing.T) {
	ts := NewTraceStore()
	span1 := &Span{
		TraceID:       "trace-1",
		SpanID:        "span-1",
		ServiceName:   "api",
		OperationName: "GET /users",
		StartTime:     time.Now(),
		Duration:      100 * time.Millisecond,
		StatusCode:    "OK",
	}

	ts.AddSpan(span1)

	if ts.GetTraceCount() != 1 {
		t.Fatalf("expected trace count 1, got %d", ts.GetTraceCount())
	}

	traces := ts.GetTraces()
	if len(traces) != 1 || traces[0].TraceID != "trace-1" {
		t.Fatalf("expected trace-1 in traces")
	}

	if traces[0].RootSpan == nil || traces[0].RootSpan.OperationName != "GET /users" {
		t.Fatalf("expected root span GET /users")
	}
}

func TestCorrelatorProcessLogLine(t *testing.T) {
	ts := NewTraceStore()
	c := NewCorrelator(ts)

	line1 := "2026-04-21 12:00:00 [INFO] 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01 GET /api/v1/orders"
	span1 := c.ProcessLogLine("orders-service", line1)

	if span1 == nil {
		t.Fatalf("expected span extracted from W3C traceparent")
	}
	if span1.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || span1.SpanID != "00f067aa0ba902b7" {
		t.Fatalf("unexpected trace/span ID: %s / %s", span1.TraceID, span1.SpanID)
	}
	if span1.OperationName != "GET /api/v1/orders" {
		t.Fatalf("expected operation 'GET /api/v1/orders', got %q", span1.OperationName)
	}

	line2 := `{"level":"error","trace_id":"1234567890abcdef1234567890abcdef","span_id":"abcdef1234567890","msg":"POST /api/v1/checkout failed 500"}`
	span2 := c.ProcessLogLine("checkout-service", line2)

	if span2 == nil {
		t.Fatalf("expected span extracted from JSON trace_id")
	}
	if span2.StatusCode != "ERROR" {
		t.Fatalf("expected span status ERROR, got %s", span2.StatusCode)
	}

	if ts.GetTraceCount() != 2 {
		t.Fatalf("expected 2 active traces, got %d", ts.GetTraceCount())
	}
}

func TestCorrelatorDeduplicatesRepeatedLogLine(t *testing.T) {
	ts := NewTraceStore()
	c := NewCorrelator(ts)

	line := "2026-04-21 12:00:00 [INFO] 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01 GET /api/v1/orders"
	if span := c.ProcessLogLine("orders-service", line); span == nil {
		t.Fatalf("expected initial span to be extracted")
	}
	if span := c.ProcessLogLine("orders-service", line); span == nil {
		t.Fatalf("expected repeated call to still return parsed span")
	}

	traces := ts.GetTraces()
	if len(traces) != 1 {
		t.Fatalf("expected 1 trace, got %d", len(traces))
	}
	if len(traces[0].Spans) != 1 {
		t.Fatalf("expected 1 span after deduplication, got %d", len(traces[0].Spans))
	}
}

func BenchmarkProcessLogLine(b *testing.B) {
	b.Run("Miss", func(b *testing.B) {
		c := NewCorrelator(NewTraceStore())
		line := "2026-04-21 12:00:00 [INFO] health check ok status=200 latency=2ms"
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = c.ProcessLogLine("api", line)
		}
	})

	b.Run("Hit", func(b *testing.B) {
		c := NewCorrelator(NewTraceStore())
		line := "2026-04-21 12:00:00 [INFO] 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01 GET /api/v1/orders"
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = c.ProcessLogLine("api", line)
		}
	})
}

// A log line is container output, so it must never take the collector down.
// Upper-casing changes the byte length of some letters (ɐ is 2 bytes, Ɐ is 3),
// so an offset found in an upper-cased copy can lie past the end of the line.
func TestCorrelatorSurvivesCaseMappingThatChangesLength(t *testing.T) {
	c := NewCorrelator(NewTraceStore())
	line := strings.Repeat("ɐ", 40) + " GET /orders request_id=abc123"

	span := c.ProcessLogLine("api", line)

	if span == nil {
		t.Fatal("expected a span for a line with a request ID")
	}
	if span.OperationName != "GET /orders" {
		t.Errorf("OperationName = %q, want %q", span.OperationName, "GET /orders")
	}
}

func TestExtractOperationName(t *testing.T) {
	for _, tc := range []struct {
		name, line, want string
	}{
		{name: "method and path", line: "INFO GET /api/v1/orders 200", want: "GET /api/v1/orders"},
		{name: "method keeps its case", line: "info post /login", want: "post /login"},
		{name: "method without a path", line: "request_id=1 GET ", want: "log_event"},
		{name: "no method", line: "request_id=1 done", want: "log_event"},
		{name: "letters that grow when upper-cased", line: strings.Repeat("ɐ", 64) + " DELETE /x", want: "DELETE /x"},
		{name: "letters that shrink when upper-cased", line: strings.Repeat("ı", 64) + " PUT /y", want: "PUT /y"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractOperationName(tc.line); got != tc.want {
				t.Errorf("extractOperationName() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTruncateUTF8(t *testing.T) {
	for _, tc := range []struct {
		name     string
		input    string
		want     string
		maxBytes int
	}{
		{name: "negative max", input: "abc", maxBytes: -1, want: ""},
		{name: "zero max", input: "abc", maxBytes: 0, want: ""},
		{name: "fits", input: "abc", maxBytes: 5, want: "abc"},
		{name: "exact", input: "abé", maxBytes: 4, want: "abé"},
		{name: "splits 2-byte rune", input: "abé", maxBytes: 3, want: "ab"},
		{name: "splits 4-byte emoji", input: "a😀b", maxBytes: 4, want: "a"},
		{name: "keeps 4-byte emoji at boundary", input: "a😀b", maxBytes: 5, want: "a😀"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateUTF8(tc.input, tc.maxBytes)
			if got != tc.want {
				t.Errorf("truncateUTF8(%q, %d) = %q, want %q", tc.input, tc.maxBytes, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("truncateUTF8(%q, %d) produced invalid UTF-8: %q", tc.input, tc.maxBytes, got)
			}
		})
	}
}

func TestTraceStoreDropsInvalidAndOversizedTraceIDs(t *testing.T) {
	ts := NewTraceStore()
	ts.AddSpan(nil)
	ts.AddSpan(&Span{TraceID: ""})
	ts.AddSpan(&Span{TraceID: strings.Repeat("a", MaxTraceIDLength+1)})
	if got := ts.GetTraceCount(); got != 0 {
		t.Fatalf("expected 0 traces for invalid/oversized trace IDs, got %d", got)
	}

	ts.AddSpan(&Span{TraceID: strings.Repeat("a", MaxTraceIDLength)})
	if got := ts.GetTraceCount(); got != 1 {
		t.Fatalf("expected 1 trace for max-length trace ID, got %d", got)
	}
}

func TestTraceStoreClonesAndTruncatesWithoutMutatingCaller(t *testing.T) {
	ts := NewTraceStore()
	c := NewCorrelator(ts)

	longPrefix := strings.Repeat("x", MaxAttributeValueLength+64)
	longLine := "2026-04-21 12:00:00 [INFO] 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01 GET /orders " + longPrefix
	longService := strings.Repeat("é", MaxServiceNameLength)

	returned := c.ProcessLogLine(longService, longLine)
	if returned == nil {
		t.Fatal("expected correlated span")
	}
	if returned.ServiceName != longService {
		t.Errorf("caller ServiceName was mutated: len=%d, want %d", len(returned.ServiceName), len(longService))
	}
	if returned.Attributes["raw_line"] != longLine {
		t.Errorf("caller raw_line was mutated: len=%d, want %d", len(returned.Attributes["raw_line"]), len(longLine))
	}

	// Repeating the same oversized log line still deduplicates cleanly.
	_ = c.ProcessLogLine(longService, longLine)

	traces := ts.GetTraces()
	if len(traces) != 1 || len(traces[0].Spans) != 1 {
		t.Fatalf("expected 1 trace with 1 deduplicated span, got %d traces", len(traces))
	}
	stored := traces[0].Spans[0]
	if len(stored.ServiceName) > MaxServiceNameLength || !utf8.ValidString(stored.ServiceName) {
		t.Errorf("stored ServiceName invalid/oversized: len=%d, valid=%v", len(stored.ServiceName), utf8.ValidString(stored.ServiceName))
	}
	if len(stored.Attributes["raw_line"]) > MaxAttributeValueLength || !utf8.ValidString(stored.Attributes["raw_line"]) {
		t.Errorf("stored raw_line invalid/oversized: len=%d, valid=%v", len(stored.Attributes["raw_line"]), utf8.ValidString(stored.Attributes["raw_line"]))
	}

	// Direct AddSpan caps attributes and truncates fields without mutating caller.
	attrs := make(map[string]string, MaxAttributesPerSpan+10)
	for i := 0; i < MaxAttributesPerSpan+10; i++ {
		attrs[fmt.Sprintf("key-%02d-%s", i, strings.Repeat("k", MaxAttributeKeyLength))] = strings.Repeat("v", MaxAttributeValueLength+20)
	}
	direct := &Span{
		TraceID:       "trace-attrs",
		SpanID:        strings.Repeat("s", MaxSpanIDLength+10),
		ParentSpanID:  strings.Repeat("p", MaxSpanIDLength+10),
		ServiceName:   strings.Repeat("n", MaxServiceNameLength+10),
		OperationName: strings.Repeat("o", MaxOperationNameLength+10),
		StatusCode:    strings.Repeat("c", MaxStatusCodeLength+10),
		Duration:      -5 * time.Second,
		Attributes:    attrs,
	}
	ts.AddSpan(direct)
	if len(direct.Attributes) != MaxAttributesPerSpan+10 {
		t.Errorf("caller attributes map mutated: len=%d", len(direct.Attributes))
	}
	if direct.Duration != -5*time.Second {
		t.Errorf("caller duration mutated: %v", direct.Duration)
	}
	direct.Attributes["mutated_after"] = "bad"

	var found *Trace
	for i := range ts.GetTraces() {
		tr := ts.GetTraces()[i]
		if tr.TraceID == "trace-attrs" {
			found = &tr
			break
		}
	}
	if found == nil || len(found.Spans) != 1 {
		t.Fatal("expected trace-attrs in store")
	}
	s := found.Spans[0]
	if len(s.SpanID) != MaxSpanIDLength || len(s.ParentSpanID) != MaxSpanIDLength ||
		len(s.ServiceName) != MaxServiceNameLength || len(s.OperationName) != MaxOperationNameLength ||
		len(s.StatusCode) != MaxStatusCodeLength {
		t.Errorf("stored span fields not truncated to limits: %+v", s)
	}
	if s.Duration != 0 {
		t.Errorf("stored negative duration should clamp to 0, got %v", s.Duration)
	}
	if len(s.Attributes) != MaxAttributesPerSpan {
		t.Errorf("stored attributes len = %d, want %d", len(s.Attributes), MaxAttributesPerSpan)
	}
	for k, v := range s.Attributes {
		if k == "mutated_after" {
			t.Errorf("caller map mutation leaked into store")
		}
		if len(k) > MaxAttributeKeyLength || len(v) > MaxAttributeValueLength {
			t.Errorf("attribute %q=%q exceeded limits", k, v)
		}
	}
}

func TestTraceStoreServerClockTTLEviction(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	ts := NewTraceStore()
	ts.nowFn = func() time.Time { return now }

	// Future client StartTime (+100 years) must still expire after TraceTTL.
	ts.AddSpan(&Span{
		TraceID:   "future-trace",
		SpanID:    "s1",
		StartTime: now.Add(100 * 365 * 24 * time.Hour),
		Duration:  10 * time.Millisecond,
	})
	// Past client StartTime (-1 hour) must NOT expire immediately.
	ts.AddSpan(&Span{
		TraceID:   "past-trace",
		SpanID:    "s1",
		StartTime: now.Add(-1 * time.Hour),
		Duration:  10 * time.Millisecond,
	})

	if got := ts.GetTraceCount(); got != 2 {
		t.Fatalf("expected 2 traces initially, got %d", got)
	}

	// Advance 4 minutes; add child span with old StartTime to past-trace to refresh lastSeen.
	now = now.Add(4 * time.Minute)
	ts.AddSpan(&Span{
		TraceID:      "past-trace",
		SpanID:       "s2",
		ParentSpanID: "s1",
		StartTime:    now.Add(-2 * time.Hour),
		Duration:     5 * time.Millisecond,
	})
	if got := ts.GetTraceCount(); got != 2 {
		t.Fatalf("expected both traces alive at 4m, got %d", got)
	}

	// Advance 2 more minutes (6m from start, 2m from past-trace's second span):
	// future-trace must be pruned on GetTraceCount/GetTraces even with no new spans;
	// past-trace remains alive because its lastSeen was refreshed at 4m.
	now = now.Add(2 * time.Minute)
	if got := ts.GetTraceCount(); got != 1 {
		t.Fatalf("expected 1 active trace after future-trace TTL expired, got %d", got)
	}
	traces := ts.GetTraces()
	if len(traces) != 1 || traces[0].TraceID != "past-trace" {
		t.Fatalf("expected past-trace to remain, got %+v", traces)
	}

	// Advance past TraceTTL since last span on past-trace.
	now = now.Add(TraceTTL + time.Second)
	if got := ts.GetTraceCount(); got != 0 {
		t.Fatalf("expected 0 traces after idle TTL expiry, got %d", got)
	}
	if got := len(ts.GetTraces()); got != 0 {
		t.Fatalf("expected empty GetTraces after idle TTL expiry, got %d", got)
	}
}

func TestTraceStoreLRUEvictionAndCapProtection(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	ts := NewTraceStore()
	ts.nowFn = func() time.Time { return now }

	for i := 0; i < MaxTraceStoreSize; i++ {
		now = now.Add(time.Millisecond)
		ts.AddSpan(&Span{
			TraceID:   fmt.Sprintf("trace-%03d", i),
			SpanID:    "s1",
			StartTime: now,
		})
	}
	if got := ts.GetTraceCount(); got != MaxTraceStoreSize {
		t.Fatalf("expected %d traces, got %d", MaxTraceStoreSize, got)
	}

	// Touch trace-000 with a valid new span -> promotes it to MRU.
	now = now.Add(time.Millisecond)
	ts.AddSpan(&Span{
		TraceID:   "trace-000",
		SpanID:    "s2",
		StartTime: now,
	})

	// Insert trace-new -> trace-001 (now LRU) should be evicted, while trace-000 survives.
	now = now.Add(time.Millisecond)
	ts.AddSpan(&Span{
		TraceID:   "trace-new",
		SpanID:    "s1",
		StartTime: now,
	})

	hasTrace := func(id string) bool {
		for _, tr := range ts.GetTraces() {
			if tr.TraceID == id {
				return true
			}
		}
		return false
	}
	if !hasTrace("trace-000") {
		t.Errorf("expected promoted trace-000 to survive LRU eviction")
	}
	if hasTrace("trace-001") {
		t.Errorf("expected least recently seen trace-001 to be evicted")
	}

	// Verify deduplicated and MaxSpansPerTrace-capped spans do NOT promote LRU.
	// Right now trace-002 is the oldest (LRU). Give it a dedup line first, then cap it?
	// Test dedup: add raw_line span to trace-003 (second oldest), evict trace-002, then trace-003 is LRU.
	// Send duplicate raw_line to trace-003, then insert another new trace -> trace-003 must be evicted.
	now = now.Add(time.Millisecond)
	ts.AddSpan(&Span{
		TraceID:     "trace-003",
		SpanID:      "s-dedup",
		ServiceName: "svc",
		StartTime:   now,
		Attributes:  map[string]string{"raw_line": "duplicate-line"},
	})
	// Evict trace-002 so trace-004 becomes LRU (trace-003 was promoted by its first raw_line span).
	now = now.Add(time.Millisecond)
	ts.AddSpan(&Span{TraceID: "trace-new-2", SpanID: "s1", StartTime: now})

	// Now fill trace-004 up to MaxSpansPerTrace (it already has 1 span), which promotes it past trace-005.
	for i := 1; i < MaxSpansPerTrace; i++ {
		now = now.Add(time.Microsecond)
		ts.AddSpan(&Span{TraceID: "trace-004", SpanID: fmt.Sprintf("fill-%d", i), StartTime: now})
	}
	// Evict traces until trace-004 is at the front (LRU): currently trace-005 is LRU; push trace-005..trace-499?
	// Simpler: use a fresh store for the capped & dedup LRU non-promotion check.
	ts2 := NewTraceStore()
	ts2.nowFn = func() time.Time { return now }
	ts2.AddSpan(&Span{
		TraceID:     "capped",
		SpanID:      "s0",
		ServiceName: "svc",
		StartTime:   now,
		Attributes:  map[string]string{"raw_line": "line-1"},
	})
	for i := 1; i < MaxSpansPerTrace; i++ {
		ts2.AddSpan(&Span{TraceID: "capped", SpanID: fmt.Sprintf("s%d", i), StartTime: now})
	}
	for i := 1; i < MaxTraceStoreSize; i++ {
		now = now.Add(time.Millisecond)
		ts2.AddSpan(&Span{TraceID: fmt.Sprintf("other-%03d", i), SpanID: "s1", StartTime: now})
	}
	// Now "capped" is LRU. Sending a duplicate raw_line or an over-cap span must NOT promote it.
	now = now.Add(time.Millisecond)
	ts2.AddSpan(&Span{
		TraceID:     "capped",
		SpanID:      "s0",
		ServiceName: "svc",
		StartTime:   now,
		Attributes:  map[string]string{"raw_line": "line-1"},
	})
	ts2.AddSpan(&Span{TraceID: "capped", SpanID: "over-cap", StartTime: now})

	now = now.Add(time.Millisecond)
	ts2.AddSpan(&Span{TraceID: "evictor", SpanID: "s1", StartTime: now})

	for _, tr := range ts2.GetTraces() {
		if tr.TraceID == "capped" {
			t.Errorf("expected capped/deduped LRU trace to be evicted without promotion")
		}
	}
}

func TestTraceStoreDurationOverflowGuard(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	ts := NewTraceStore()
	ts.nowFn = func() time.Time { return now }

	// Span 1 in 1600, Span 2 in 2026 (>292 years apart) must not wrap negative.
	ts.AddSpan(&Span{
		TraceID:   "wide-span",
		SpanID:    "s1",
		StartTime: time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC),
		Duration:  10 * time.Millisecond,
	})
	ts.AddSpan(&Span{
		TraceID:   "wide-span",
		SpanID:    "s2",
		StartTime: now,
		Duration:  10 * time.Millisecond,
	})

	traces := ts.GetTraces()
	if len(traces) != 1 {
		t.Fatalf("expected 1 trace, got %d", len(traces))
	}
	if traces[0].Duration != math.MaxInt64 {
		t.Errorf("expected saturated MaxInt64 duration, got %v", traces[0].Duration)
	}

	// Earlier child span preserves later end time.
	ts.AddSpan(&Span{
		TraceID:   "order-span",
		SpanID:    "s1",
		StartTime: now,
		Duration:  100 * time.Millisecond,
	})
	ts.AddSpan(&Span{
		TraceID:   "order-span",
		SpanID:    "s2",
		StartTime: now.Add(-5 * time.Second),
		Duration:  10 * time.Millisecond,
	})
	for _, tr := range ts.GetTraces() {
		if tr.TraceID == "order-span" {
			want := 5*time.Second + 100*time.Millisecond
			if tr.Duration != want {
				t.Errorf("order-span Duration = %v, want %v", tr.Duration, want)
			}
		}
	}
}
