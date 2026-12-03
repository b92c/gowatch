// Package audit provides thread-safe audit logging and runtime self-metrics collection.
package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxEntries = 500
	dirPerm    = 0o700
	filePerm   = 0o600
	levelInfo  = "INFO"
	levelDebug = "DEBUG"
	levelError = "ERROR"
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
	NumGC                  uint32        `json:"num_gc" yaml:"num_gc"`
	Goroutines             int           `json:"goroutines" yaml:"goroutines"`
}

// Logger records audit entries in a bounded in-memory ring buffer, optionally persists
// them as JSON lines, and tracks runtime self-metrics.
type Logger struct {
	logFilePath  string
	entries      []Entry
	selfMetrics  SelfMetrics
	mu           sync.RWMutex
	debugEnabled bool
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
	}
}

// Configure updates the logger's output file path and debug logging flag.
func (l *Logger) Configure(logFilePath string, debugEnabled bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.logFilePath = strings.TrimSpace(logFilePath)
	l.debugEnabled = debugEnabled
}

// RecordAction records an INFO audit entry and persists it if a log file is configured.
func (l *Logger) RecordAction(action, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recordLocked(levelInfo, action, detail)
}

// Debug records a DEBUG audit entry when debug logging is enabled.
func (l *Logger) Debug(action, detail string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.debugEnabled {
		return
	}
	l.recordLocked(levelDebug, action, detail)
}

// RecordCollection records a metrics collection cycle, updating runtime self-metrics
// and logging an ERROR audit entry if err is non-nil.
func (l *Logger) RecordCollection(duration time.Duration, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now().UTC()
	l.selfMetrics.CollectionsTotal++
	l.selfMetrics.LastCollectionDuration = duration
	sampleRuntimeMetrics(&l.selfMetrics, now)

	if err != nil {
		l.selfMetrics.CollectionErrorsTotal++
		l.recordLocked(levelError, "collection", err.Error())
	}
}

// CollectSelfMetrics refreshes runtime memory and goroutine metrics and returns a snapshot.
func (l *Logger) CollectSelfMetrics() SelfMetrics {
	l.mu.Lock()
	defer l.mu.Unlock()

	sampleRuntimeMetrics(&l.selfMetrics, time.Now().UTC())
	return l.selfMetrics
}

// Entries returns a cloned slice of the recorded audit entries.
func (l *Logger) Entries() []Entry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return slices.Clone(l.entries)
}

func (l *Logger) recordLocked(level, action, detail string) {
	entry := Entry{
		Timestamp: time.Now().UTC(),
		Action:    action,
		Detail:    detail,
		Level:     level,
	}

	l.entries = append(l.entries, entry)
	if len(l.entries) > maxEntries {
		excess := len(l.entries) - maxEntries
		copy(l.entries, l.entries[excess:])
		l.entries = l.entries[:maxEntries]
	}

	if l.logFilePath != "" {
		if err := appendJSONLine(l.logFilePath, entry); err != nil {
			_ = err
		}
	}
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

	// #nosec G304 -- logFilePath is an operator-configured audit file path.
	f, err := os.OpenFile(cleanPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, filePerm)
	if err != nil {
		return err
	}

	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
