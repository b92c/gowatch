// Package audit provides thread-safe audit logging and runtime self-metrics collection.
package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	bearerAuthPattern  = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+`)
	urlUserinfoPattern = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/@\s:]+):([^/@\s]+)@`)
	kvSecretPattern    = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api_key|apikey|routing_key)\s*=\s*([^\s,;]+)`)
)

// RedactSecrets masks common secret patterns (tokens, passwords, URL userinfo)
// before persisting or returning audit details.
func RedactSecrets(s string) string {
	if s == "" {
		return s
	}
	out := urlUserinfoPattern.ReplaceAllString(s, `${1}${2}:[REDACTED]@`)
	out = bearerAuthPattern.ReplaceAllString(out, `${1} [REDACTED]`)
	out = kvSecretPattern.ReplaceAllString(out, `${1}=[REDACTED]`)
	return out
}

const (
	maxEntries               = 500
	dirPerm                  = 0o700
	filePerm                 = 0o600
	levelInfo                = "INFO"
	levelDebug               = "DEBUG"
	levelError               = "ERROR"
	writeErrorReportInterval = 30 * time.Second
)

// Entry represents a single audit log event.
type Entry struct {
	Timestamp time.Time `json:"timestamp" yaml:"timestamp"`
	Action    string    `json:"action" yaml:"action"`
	Detail    string    `json:"detail" yaml:"detail"`
	Level     string    `json:"level" yaml:"level"`
}

// SelfMetrics holds runtime and collector health metrics for GoWatch.
type SelfMetrics struct {
	UpdatedAt              time.Time     `json:"updated_at" yaml:"updated_at"`
	LastCollectionDuration time.Duration `json:"last_collection_duration" yaml:"last_collection_duration"`
	HeapAllocBytes         uint64        `json:"heap_alloc_bytes" yaml:"heap_alloc_bytes"`
	HeapSysBytes           uint64        `json:"heap_sys_bytes" yaml:"heap_sys_bytes"`
	TotalAllocBytes        uint64        `json:"total_alloc_bytes" yaml:"total_alloc_bytes"`
	CollectionsTotal       uint64        `json:"collections_total" yaml:"collections_total"`
	CollectionErrorsTotal  uint64        `json:"collection_errors_total" yaml:"collection_errors_total"`
	AuditWriteErrorsTotal  uint64        `json:"audit_write_errors_total" yaml:"audit_write_errors_total"`
	NumGC                  uint32        `json:"num_gc" yaml:"num_gc"`
	Goroutines             int           `json:"goroutines" yaml:"goroutines"`
}

// Logger records audit entries in a bounded in-memory ring buffer, optionally persists
// them as JSON lines, and tracks runtime self-metrics.
type Logger struct {
	writeErrorHandler func(error)
	nowFn             func() time.Time
	lastWriteReportAt time.Time
	logFilePath       string
	lastWriteError    string
	entries           []Entry
	selfMetrics       SelfMetrics
	mu                sync.RWMutex
	writeErrorsTotal  uint64
	debugEnabled      bool
}

var (
	globalOnce   sync.Once
	globalLogger *Logger
)

// Global returns the singleton audit Logger instance.
func Global() *Logger {
	globalOnce.Do(func() {
		globalLogger = NewLogger("", false)
	})
	return globalLogger
}

// NewLogger creates a new Logger configured with the given log file path and debug flag.
func NewLogger(logFilePath string, debugEnabled bool) *Logger {
	return &Logger{
		entries:      make([]Entry, 0, maxEntries),
		logFilePath:  strings.TrimSpace(logFilePath),
		debugEnabled: debugEnabled,
		nowFn:        time.Now,
	}
}

// Configure updates the logger's output file path and debug logging flag.
func (l *Logger) Configure(logFilePath string, debugEnabled bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logFilePath = strings.TrimSpace(logFilePath)
	l.debugEnabled = debugEnabled
}

// SetWriteErrorHandler registers a callback invoked (throttled at 30s, outside the lock)
// when persisting an audit entry to the log file fails.
func (l *Logger) SetWriteErrorHandler(fn func(error)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writeErrorHandler = fn
}

// WriteErrorsTotal returns the total number of audit log file write failures.
func (l *Logger) WriteErrorsTotal() uint64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.writeErrorsTotal
}

// LastWriteError returns the most recent redacted audit log write error message.
func (l *Logger) LastWriteError() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.lastWriteError
}

// RecordAction records an INFO audit entry and persists it if a log file is configured.
func (l *Logger) RecordAction(action, detail string) {
	l.mu.Lock()
	handler, writeErr := l.recordLocked(levelInfo, action, detail)
	l.mu.Unlock()

	if handler != nil && writeErr != nil {
		handler(writeErr)
	}
}

// Debug records a DEBUG audit entry when debug logging is enabled.
func (l *Logger) Debug(action, detail string) {
	l.mu.Lock()
	if !l.debugEnabled {
		l.mu.Unlock()
		return
	}
	handler, writeErr := l.recordLocked(levelDebug, action, detail)
	l.mu.Unlock()

	if handler != nil && writeErr != nil {
		handler(writeErr)
	}
}

// RecordCollection records a metrics collection cycle, updating runtime self-metrics
// and logging an ERROR audit entry if err is non-nil.
func (l *Logger) RecordCollection(duration time.Duration, err error) {
	l.mu.Lock()
	now := l.nowUTC()
	l.selfMetrics.CollectionsTotal++
	l.selfMetrics.LastCollectionDuration = duration
	l.selfMetrics.AuditWriteErrorsTotal = l.writeErrorsTotal
	sampleRuntimeMetrics(&l.selfMetrics, now)

	var handler func(error)
	var writeErr error
	if err != nil {
		l.selfMetrics.CollectionErrorsTotal++
		handler, writeErr = l.recordLocked(levelError, "collection", err.Error())
	}
	l.mu.Unlock()

	if handler != nil && writeErr != nil {
		handler(writeErr)
	}
}

// CollectSelfMetrics refreshes runtime memory and goroutine metrics and returns a snapshot.
func (l *Logger) CollectSelfMetrics() SelfMetrics {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.selfMetrics.AuditWriteErrorsTotal = l.writeErrorsTotal
	sampleRuntimeMetrics(&l.selfMetrics, l.nowUTC())
	return l.selfMetrics
}

// Entries returns a cloned slice of the recorded audit entries.
func (l *Logger) Entries() []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return slices.Clone(l.entries)
}

func (l *Logger) nowUTC() time.Time {
	if l.nowFn != nil {
		return l.nowFn().UTC()
	}
	return time.Now().UTC()
}

func (l *Logger) appendEntryLocked(entry Entry) {
	l.entries = append(l.entries, entry)
	if len(l.entries) > maxEntries {
		excess := len(l.entries) - maxEntries
		copy(l.entries, l.entries[excess:])
		l.entries = l.entries[:maxEntries]
	}
}

func (l *Logger) recordLocked(level, action, detail string) (func(error), error) {
	now := l.nowUTC()
	entry := Entry{
		Timestamp: now,
		Action:    action,
		Detail:    RedactSecrets(detail),
		Level:     level,
	}

	l.appendEntryLocked(entry)

	if l.logFilePath != "" {
		if err := appendJSONLine(l.logFilePath, entry); err != nil {
			l.writeErrorsTotal++
			l.lastWriteError = RedactSecrets(err.Error())
			l.selfMetrics.AuditWriteErrorsTotal = l.writeErrorsTotal
			l.appendEntryLocked(Entry{
				Timestamp: now,
				Action:    "audit_write_error",
				Detail:    l.lastWriteError,
				Level:     levelError,
			})
			if l.writeErrorHandler != nil && (l.lastWriteReportAt.IsZero() || now.Sub(l.lastWriteReportAt) >= writeErrorReportInterval) {
				l.lastWriteReportAt = now
				return l.writeErrorHandler, err
			}
		}
	}
	return nil, nil
}

func sampleRuntimeMetrics(sm *SelfMetrics, now time.Time) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	sm.UpdatedAt = now
	sm.HeapAllocBytes = ms.HeapAlloc
	sm.HeapSysBytes = ms.HeapSys
	sm.TotalAllocBytes = ms.TotalAlloc
	sm.NumGC = ms.NumGC
	sm.Goroutines = runtime.NumGoroutine()
}

func appendJSONLine(logFilePath string, entry Entry) error {
	cleanPath := filepath.Clean(logFilePath)
	dir := filepath.Dir(cleanPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, dirPerm); err != nil {
			return err
		}
	}

	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	if info, statErr := os.Lstat(cleanPath); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("audit log path %s must not be a symlink or special file", cleanPath)
		}
	}

	// #nosec G304 -- logFilePath is an operator-configured audit file path.
	f, err := os.OpenFile(cleanPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, filePerm)
	if err != nil {
		return err
	}
	if st, stErr := f.Stat(); stErr == nil && st.Mode().Perm()&0o077 != 0 {
		_ = f.Chmod(filePerm)
	}

	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
