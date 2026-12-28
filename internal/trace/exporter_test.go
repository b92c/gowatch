package trace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestOTLPReceiverAndExporter(t *testing.T) {
	ts := NewTraceStore()
	receiver := NewOTLPReceiver("127.0.0.1:43189", ts)

	if err := receiver.Start(); err != nil {
		t.Fatalf("failed to start OTLP receiver: %v", err)
	}
	defer func() {
		_ = receiver.Stop(context.Background())
	}()

	testServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer testServer.Close()

	exporter := NewExporter(testServer.URL)
	tr := Trace{
		TraceID: "test-trace-id",
		Spans: []*Span{
			{TraceID: "test-trace-id", SpanID: "span-1", ServiceName: "test-service"},
		},
	}

	err := exporter.ExportTrace(context.Background(), tr)
	if err != nil {
		t.Fatalf("expected export to succeed, got %v", err)
	}
}

func TestExporterFormatsAndSampling(t *testing.T) {
	var payloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		payloads = append(payloads, body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	root := &Span{
		TraceID:       "0123456789abcdef0123456789abcdef",
		SpanID:        "0123456789abcdef",
		ServiceName:   "api",
		OperationName: "GET /health",
		StartTime:     time.Now(),
		Duration:      25 * time.Millisecond,
		StatusCode:    "OK",
	}
	tr := Trace{TraceID: root.TraceID, RootSpan: root, Spans: []*Span{root}}

	if err := NewExporterWithFormat(srv.URL, "otlp").ExportTrace(context.Background(), tr); err != nil {
		t.Fatalf("otlp export: %v", err)
	}
	if err := NewExporterWithFormat(srv.URL, "jaeger").ExportTrace(context.Background(), tr); err != nil {
		t.Fatalf("jaeger export: %v", err)
	}
	if len(payloads) != 2 {
		t.Fatalf("expected 2 payloads, got %d", len(payloads))
	}
	if _, ok := payloads[0]["resourceSpans"]; !ok {
		t.Errorf("otlp payload missing resourceSpans: %+v", payloads[0])
	}
	if _, ok := payloads[1]["spans"]; !ok {
		t.Errorf("jaeger payload missing spans: %+v", payloads[1])
	}

	ts := NewTraceStore()
	ts.SetSampleRate(0)
	ts.AddSpan(root)
	if got := ts.GetTraceCount(); got != 0 {
		t.Errorf("SampleRate=0 should drop spans, got %d traces", got)
	}

	ts.SetSampleRate(1.0)
	ts.AddSpan(root)
	if got := ts.GetTraceCount(); got != 1 {
		t.Errorf("SampleRate=1 should keep spans, got %d traces", got)
	}
}

func TestOTLPReceiverSecurityHardeningAndSpanCap(t *testing.T) {
	ts := NewTraceStore()
	for i := 0; i < MaxSpansPerTrace+50; i++ {
		ts.AddSpan(&Span{TraceID: "cap-trace", SpanID: string(rune('a' + i%26))})
	}
	traces := ts.GetTraces()
	if len(traces) != 1 || len(traces[0].Spans) != MaxSpansPerTrace {
		t.Fatalf("expected spans capped at %d, got %d", MaxSpansPerTrace, len(traces[0].Spans))
	}

	recv := NewOTLPReceiver("127.0.0.1:0", ts)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/v1/traces", nil)
	req.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	recv.handleTraces(w, req)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for text/plain, got %d", w.Code)
	}

	reqHost := httptest.NewRequest(http.MethodPost, "http://evil.example/v1/traces", nil)
	reqHost.Host = "evil.example"
	reqHost.Header.Set("Content-Type", "application/json")
	wHost := httptest.NewRecorder()
	recv.handleTraces(wHost, reqHost)
	if wHost.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host header, got %d", wHost.Code)
	}
}

func postOTLPJSON(t *testing.T, recv *OTLPReceiver, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/v1/traces", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	recv.handleTraces(w, req)
	return w
}

func TestOTLPReceiverFieldLimitsAndAtomicRejection(t *testing.T) {
	oversizedTraceID := strings.Repeat("t", MaxTraceIDLength+1)
	oversizedSpanID := strings.Repeat("s", MaxSpanIDLength+1)
	oversizedParentID := strings.Repeat("p", MaxSpanIDLength+1)

	cases := []struct {
		name  string
		spans string
	}{
		{
			name: "oversized traceId after valid span",
			spans: fmt.Sprintf(
				`{"traceId":"valid-trace-1","spanId":"s1","name":"ok","startTimeUnixNano":"1000","endTimeUnixNano":"2000"},`+
					`{"traceId":%q,"spanId":"s2","name":"bad","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}`,
				oversizedTraceID,
			),
		},
		{
			name: "oversized spanId after valid span",
			spans: fmt.Sprintf(
				`{"traceId":"valid-trace-1","spanId":"s1","name":"ok","startTimeUnixNano":"1000","endTimeUnixNano":"2000"},`+
					`{"traceId":"valid-trace-2","spanId":%q,"name":"bad","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}`,
				oversizedSpanID,
			),
		},
		{
			name: "oversized parentSpanId after valid span",
			spans: fmt.Sprintf(
				`{"traceId":"valid-trace-1","spanId":"s1","name":"ok","startTimeUnixNano":"1000","endTimeUnixNano":"2000"},`+
					`{"traceId":"valid-trace-2","spanId":"s2","parentSpanId":%q,"name":"bad","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}`,
				oversizedParentID,
			),
		},
		{
			name: "control char in traceId",
			spans: `{"traceId":"valid-trace-1","spanId":"s1","name":"ok","startTimeUnixNano":"1000","endTimeUnixNano":"2000"},` +
				`{"traceId":"bad\ntrace","spanId":"s2","name":"bad","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}`,
		},
		{
			name: "control char in spanId",
			spans: `{"traceId":"valid-trace-1","spanId":"s1","name":"ok","startTimeUnixNano":"1000","endTimeUnixNano":"2000"},` +
				`{"traceId":"valid-trace-2","spanId":"bad\u001bspan","name":"bad","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}`,
		},
		{
			name: "control char in parentSpanId",
			spans: `{"traceId":"valid-trace-1","spanId":"s1","name":"ok","startTimeUnixNano":"1000","endTimeUnixNano":"2000"},` +
				`{"traceId":"valid-trace-2","spanId":"s2","parentSpanId":"bad\u0000parent","name":"bad","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := NewTraceStore()
			recv := NewOTLPReceiver("127.0.0.1:0", ts)
			payload := fmt.Sprintf(`{"resourceSpans":[{"scopeSpans":[{"spans":[%s]}]}]}`, tc.spans)
			w := postOTLPJSON(t, recv, []byte(payload))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 Bad Request, got %d (%s)", w.Code, w.Body.String())
			}
			if got := ts.GetTraceCount(); got != 0 {
				t.Fatalf("expected atomic rejection with 0 stored traces, got %d", got)
			}
		})
	}

	t.Run("exceeds MaxSpansPerRequest atomically", func(t *testing.T) {
		ts := NewTraceStore()
		recv := NewOTLPReceiver("127.0.0.1:0", ts)

		var b strings.Builder
		b.WriteString(`{"resourceSpans":[{"scopeSpans":[{"spans":[`)
		for i := 0; i < MaxSpansPerRequest+1; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"traceId":"t-%d","spanId":"s1","name":"op","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}`, i)
		}
		b.WriteString(`]}]}]}`)

		w := postOTLPJSON(t, recv, []byte(b.String()))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 Bad Request for >MaxSpansPerRequest, got %d", w.Code)
		}
		if got := ts.GetTraceCount(); got != 0 {
			t.Fatalf("expected 0 traces on rejected batch, got %d", got)
		}
	})

	t.Run("skips empty traceId while ingesting valid spans", func(t *testing.T) {
		ts := NewTraceStore()
		recv := NewOTLPReceiver("127.0.0.1:0", ts)
		payload := `{"resourceSpans":[{"scopeSpans":[{"spans":[` +
			`{"traceId":"","spanId":"s0","name":"skip","startTimeUnixNano":"1000","endTimeUnixNano":"2000"},` +
			`{"traceId":"valid-trace","spanId":"s1","name":"keep","startTimeUnixNano":"1000","endTimeUnixNano":"2000"}` +
			`]}]}]}`
		w := postOTLPJSON(t, recv, []byte(payload))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d", w.Code)
		}
		if got := ts.GetTraceCount(); got != 1 {
			t.Fatalf("expected 1 stored trace, got %d", got)
		}
	})
}

func TestOTLPReceiverTruncatesFieldsUTF8Safely(t *testing.T) {
	ts := NewTraceStore()
	recv := NewOTLPReceiver("127.0.0.1:0", ts)

	longSvc := strings.Repeat("é", MaxServiceNameLength)
	longOp := strings.Repeat("😀", MaxOperationNameLength)
	longStatus := strings.Repeat("é", MaxStatusCodeLength)

	body, err := json.Marshal(map[string]any{
		"resourceSpans": []map[string]any{{
			"resource": map[string]any{
				"attributes": []map[string]any{{
					"key":   "service.name",
					"value": map[string]string{"stringValue": longSvc},
				}},
			},
			"scopeSpans": []map[string]any{{
				"spans": []map[string]any{{
					"traceId":           "utf8-trace",
					"spanId":            "span-1",
					"name":              longOp,
					"startTimeUnixNano": "1000000",
					"endTimeUnixNano":   "2000000",
					"status":            map[string]string{"code": longStatus},
				}},
			}},
		}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	w := postOTLPJSON(t, recv, body)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%s)", w.Code, w.Body.String())
	}

	traces := ts.GetTraces()
	if len(traces) != 1 || len(traces[0].Spans) != 1 {
		t.Fatalf("expected 1 trace with 1 span, got %+v", traces)
	}
	s := traces[0].Spans[0]
	if len(s.ServiceName) == 0 || len(s.ServiceName) > MaxServiceNameLength || !utf8.ValidString(s.ServiceName) {
		t.Errorf("ServiceName invalid: len=%d, valid=%v", len(s.ServiceName), utf8.ValidString(s.ServiceName))
	}
	if len(s.OperationName) == 0 || len(s.OperationName) > MaxOperationNameLength || !utf8.ValidString(s.OperationName) {
		t.Errorf("OperationName invalid: len=%d, valid=%v", len(s.OperationName), utf8.ValidString(s.OperationName))
	}
	if len(s.StatusCode) == 0 || len(s.StatusCode) > MaxStatusCodeLength || !utf8.ValidString(s.StatusCode) {
		t.Errorf("StatusCode invalid: len=%d, valid=%v", len(s.StatusCode), utf8.ValidString(s.StatusCode))
	}
}

func TestOTLPReceiverTimestampAndDurationClamping(t *testing.T) {
	ts := NewTraceStore()
	recv := NewOTLPReceiver("127.0.0.1:0", ts)

	before := time.Now().Add(-time.Second)
	payload := fmt.Sprintf(`{"resourceSpans":[{"scopeSpans":[{"spans":[
		{"traceId":"zero-start","spanId":"s1","name":"op","startTimeUnixNano":"0","endTimeUnixNano":"9999999999999999"},
		{"traceId":"neg-start","spanId":"s1","name":"op","startTimeUnixNano":"-100","endTimeUnixNano":"1000"},
		{"traceId":"max-dur","spanId":"s1","name":"op","startTimeUnixNano":"1","endTimeUnixNano":"%d"},
		{"traceId":"rev-dur","spanId":"s1","name":"op","startTimeUnixNano":"5000","endTimeUnixNano":"1000"}
	]}]}]}`, math.MaxInt64)

	w := postOTLPJSON(t, recv, []byte(payload))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%s)", w.Code, w.Body.String())
	}
	after := time.Now().Add(time.Second)

	byID := make(map[string]Trace)
	for _, tr := range ts.GetTraces() {
		byID[tr.TraceID] = tr
	}
	if len(byID) != 4 {
		t.Fatalf("expected 4 traces, got %d", len(byID))
	}

	for _, id := range []string{"zero-start", "neg-start"} {
		tr := byID[id]
		if tr.Duration != 0 {
			t.Errorf("%s Duration = %v, want 0", id, tr.Duration)
		}
		if tr.StartTime.Before(before) || tr.StartTime.After(after) {
			t.Errorf("%s StartTime = %v, expected server time between %v and %v", id, tr.StartTime, before, after)
		}
	}

	if got := byID["max-dur"].Duration; got != time.Duration(math.MaxInt64-1) {
		t.Errorf("max-dur Duration = %v, want %v", got, time.Duration(math.MaxInt64-1))
	}
	if got := byID["rev-dur"].Duration; got != 0 {
		t.Errorf("rev-dur Duration = %v, want 0", got)
	}
}
