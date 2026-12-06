package filter

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/b92c/gowatch/pkg/metrics"
)

const maxFilterStateBytes = 1 << 20

type persistedFilterState struct {
	LabelFilters map[string]string `json:"labels,omitempty"`
	SearchText   string            `json:"search,omitempty"`
	StatusFilter []string          `json:"status,omitempty"`
	MinLogLevel  metrics.LogLevel  `json:"min_log_level,omitempty"`
}

// SaveFilterState writes the active filter state to path with mode 0600.
func SaveFilterState(path string, state FilterState) error {
	cleanPath := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o700); err != nil {
		return err
	}
	payload := persistedFilterState{
		SearchText:   state.SearchText,
		StatusFilter: state.StatusFilter,
		LabelFilters: state.LabelFilters,
		MinLogLevel:  state.MinLogLevel,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := filepath.Dir(cleanPath)
	tmp, err := os.CreateTemp(dir, "filter_state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, cleanPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// LoadFilterState reads a previously saved filter state from path.
// If the file does not exist, it returns an empty FilterState and nil error.
func LoadFilterState(path string) (FilterState, error) {
	cleanPath := filepath.Clean(path)
	info, err := os.Lstat(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewFilterState(), nil
		}
		return FilterState{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return FilterState{}, fmt.Errorf("filter state %s must be a regular file", cleanPath)
	}
	f, err := os.Open(cleanPath) // #nosec G304 -- path is the user's own config directory
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewFilterState(), nil
		}
		return FilterState{}, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxFilterStateBytes+1))
	_ = f.Close()
	if readErr != nil {
		return FilterState{}, readErr
	}
	if len(data) > maxFilterStateBytes {
		return FilterState{}, fmt.Errorf("filter state %s exceeds %d bytes", cleanPath, maxFilterStateBytes)
	}
	var payload persistedFilterState
	if err := json.Unmarshal(data, &payload); err != nil {
		return FilterState{}, err
	}
	fs := NewFilterState()
	fs.SetSearch(payload.SearchText)
	fs.SetStatusFilter(payload.StatusFilter)
	fs.SetLabelFilters(payload.LabelFilters)
	fs.SetMinLogLevel(payload.MinLogLevel)
	return fs, nil
}
