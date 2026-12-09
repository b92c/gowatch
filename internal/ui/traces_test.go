package ui

import (
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/trace"
)

// Span IDs are whatever the sender put in the trace. When two spans share an
// ID and one names that ID as its parent, the span is its own child: the tree
// must still be drawn, with every span on it once.
func TestRenderTracesTextWithRepeatedSpanIDs(t *testing.T) {
	now := time.Now()
	root := &trace.Span{TraceID: "t", SpanID: "a", ServiceName: "api", OperationName: "root-op", StartTime: now}
	loop := &trace.Span{TraceID: "t", SpanID: "a", ParentSpanID: "a", ServiceName: "api", OperationName: "loop-op", StartTime: now}
	child := &trace.Span{TraceID: "t", SpanID: "b", ParentSpanID: "a", ServiceName: "db", OperationName: "child-op", StartTime: now}
	tr := trace.Trace{TraceID: "t", Spans: []*trace.Span{root, loop, child}, RootSpan: root, StartTime: now}

	// Should the tree ever recurse without end again, fail on a small stack
	// instead of filling the default 1 GB one (and memory with it).
	defer debug.SetMaxStack(debug.SetMaxStack(1 << 20))

	done := make(chan string, 1)
	go func() { done <- renderTracesText(darkTheme(), []trace.Trace{tr}, nil) }()

	var out string
	select {
	case out = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("renderTracesText did not return")
	}
	for _, op := range []string{"root-op", "loop-op", "child-op"} {
		if got := strings.Count(out, op); got != 1 {
			t.Errorf("%q is rendered %d times, want once", op, got)
		}
	}
}
