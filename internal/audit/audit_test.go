package audit

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRecordActionAndEntriesClone(t *testing.T) {
	t.Parallel()

	l := NewLogger("", false)
	l.RecordAction("container.restart", "restarted web-1")
	l.RecordAction("ui.filter", "level=error")

	entries := l.Entries()
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[0].Level != "INFO" || entries[0].Action != "container.restart" || entries[0].Detail != "restarted web-1" {
		t.Fatalf("unexpected first entry: %+v", entries[0])
	}
	if entries[0].Timestamp.IsZero() {
		t.Fatal("expected non-zero timestamp")
	}

	// Mutating returned slice must not affect internal state.
	entries[0].Action = "mutated"
	again := l.Entries()
	if again[0].Action != "container.restart" {
		t.Fatalf("expected internal entry to remain unchanged, got %q", again[0].Action)
	}
}

func TestDebugGating(t *testing.T) {
	t.Parallel()

	l := NewLogger("", false)
	l.Debug("trace.step", "ignored when disabled")
	if got := len(l.Entries()); got != 0 {
		t.Fatalf("expected 0 entries when debug is disabled, got %d", got)
	}

	l.Configure("", true)
	l.Debug("trace.step", "recorded when enabled")
	entries := l.Entries()
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry when debug is enabled, got %d", len(entries))
	}
	if entries[0].Level != "DEBUG" || entries[0].Action != "trace.step" {
		t.Fatalf("unexpected debug entry: %+v", entries[0])
	}
}

func TestFilePersistenceAndPermissions(t *testing.T) {
	t.Parallel()

	logPath := filepath.Join(t.TempDir(), "nested", "audit", "events.jsonl")
	l := NewLogger(logPath, false)
	l.RecordAction("config.reload", "reloaded settings")
	l.RecordAction("panel.switch", "logs")

	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat audit log file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected file mode 0600, got %#o", perm)
	}

	dirInfo, err := os.Stat(filepath.Dir(logPath))
	if err != nil {
		t.Fatalf("stat audit log dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("expected dir mode 0700, got %#o", perm)
	}

	f, err := os.Open(logPath)
	if err != nil {
		t.Fatalf("open audit log file: %v", err)
	}
	defer func() {
		_ = f.Close()
	}()

	var decoded []Entry
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var entry Entry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			t.Fatalf("unmarshal json line: %v", err)
		}
		decoded = append(decoded, entry)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan audit log file: %v", err)
	}

	if len(decoded) != 2 {
		t.Fatalf("expected 2 persisted lines, got %d", len(decoded))
	}
	if decoded[0].Action != "config.reload" || decoded[1].Action != "panel.switch" {
		t.Fatalf("unexpected persisted entries: %+v", decoded)
	}
}

func TestRingBufferTrimming(t *testing.T) {
	t.Parallel()

	l := NewLogger("", false)
	total := maxEntries + 75
	for i := range total {
		l.RecordAction("bulk", fmt.Sprintf("event-%d", i))
	}

	entries := l.Entries()
	if len(entries) != maxEntries {
		t.Fatalf("expected %d entries after trimming, got %d", maxEntries, len(entries))
	}
	if entries[0].Detail != "event-75" {
		t.Fatalf("expected oldest retained entry to be event-75, got %q", entries[0].Detail)
	}
	if entries[len(entries)-1].Detail != fmt.Sprintf("event-%d", total-1) {
		t.Fatalf("expected newest entry to be event-%d, got %q", total-1, entries[len(entries)-1].Detail)
	}
}

func TestRecordCollectionAndCollectSelfMetrics(t *testing.T) {
	t.Parallel()

	l := NewLogger("", false)
	l.RecordCollection(12*time.Millisecond, nil)
	l.RecordCollection(25*time.Millisecond, errors.New("docker daemon timeout"))

	sm := l.CollectSelfMetrics()
	if sm.CollectionsTotal != 2 {
		t.Fatalf("expected CollectionsTotal=2, got %d", sm.CollectionsTotal)
	}
	if sm.CollectionErrorsTotal != 1 {
		t.Fatalf("expected CollectionErrorsTotal=1, got %d", sm.CollectionErrorsTotal)
	}
	if sm.LastCollectionDuration != 25*time.Millisecond {
		t.Fatalf("expected LastCollectionDuration=25ms, got %v", sm.LastCollectionDuration)
	}
	if sm.UpdatedAt.IsZero() {
		t.Fatal("expected non-zero UpdatedAt")
	}
	if sm.Goroutines <= 0 {
		t.Fatalf("expected positive Goroutines count, got %d", sm.Goroutines)
	}
	if sm.HeapSysBytes == 0 {
		t.Fatal("expected non-zero HeapSysBytes")
	}

	entries := l.Entries()
	if len(entries) != 1 {
		t.Fatalf("expected 1 error audit entry, got %d", len(entries))
	}
	if entries[0].Level != "ERROR" || entries[0].Detail != "docker daemon timeout" {
		t.Fatalf("unexpected error audit entry: %+v", entries[0])
	}
}

func TestGlobalAndConcurrentAccess(t *testing.T) {
	t.Parallel()

	if Global() == nil || Global() != Global() {
		t.Fatal("expected Global() to return a non-nil singleton")
	}

	logPath := filepath.Join(t.TempDir(), "concurrent.jsonl")
	l := NewLogger(logPath, true)

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 20 {
				l.RecordAction("worker.action", fmt.Sprintf("g%d-%d", id, i))
				l.Debug("worker.debug", fmt.Sprintf("g%d-%d", id, i))
				if i%5 == 0 {
					l.RecordCollection(time.Millisecond, errors.New("boom"))
				} else {
					l.RecordCollection(time.Millisecond, nil)
				}
				_ = l.CollectSelfMetrics()
				_ = l.Entries()
			}
		}(g)
	}
	wg.Wait()

	sm := l.CollectSelfMetrics()
	if sm.CollectionsTotal != 160 {
		t.Fatalf("expected 160 collections, got %d", sm.CollectionsTotal)
	}
	if sm.CollectionErrorsTotal != 32 {
		t.Fatalf("expected 32 collection errors, got %d", sm.CollectionErrorsTotal)
	}
}

func TestLoggerRedactsSecretsAndRejectsSymlinkLogFile(t *testing.T) {
	l := NewLogger("", false)
	l.RecordAction("auth_test", "https://user:supersecret@example.com/api Bearer tok123 token=abc999")
	entries := l.Entries()
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	d := entries[0].Detail
	if strings.Contains(d, "supersecret") || strings.Contains(d, "tok123") || strings.Contains(d, "abc999") {
		t.Fatalf("secret was not redacted: %q", d)
	}

	dir := t.TempDir()
	target := filepath.Join(dir, "real.log")
	link := filepath.Join(dir, "audit.log")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := appendJSONLine(link, Entry{Action: "test"}); err == nil {
		t.Fatal("expected appendJSONLine to reject symlink log file")
	}
}
