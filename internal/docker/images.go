package docker

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/moby/moby/api/types/jsonstream"
	"github.com/moby/moby/client"
)

const maxBuildOutputLineBytes = 1 << 20 // 1 MiB

// ImageInfo describes a Docker image on a local or remote host.
type ImageInfo struct {
	Host       string
	ID         string
	ShortID    string
	RepoTags   []string
	Size       int64
	Created    int64
	Containers int64
	Dangling   bool
}

// ImageLayer describes a single history layer of a Docker image.
type ImageLayer struct {
	ID        string
	CreatedBy string
	Comment   string
	Tags      []string
	Created   int64
	Size      int64
}

// ImageBuildRequest configures an image build from a local context directory.
type ImageBuildRequest struct {
	ContextDir string
	Dockerfile string
	Tag        string
	NoCache    bool
}

type buildOutputLine struct {
	ErrorDetail *struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
	Stream string `json:"stream"`
	Error  string `json:"error"`
}

// ListImages lists images across local and configured remote hosts, sorted by
// host and then primary repo tag (or ID for untagged images).
func (m *Manager) ListImages(ctx context.Context) ([]ImageInfo, error) {
	targets := m.allTargets()
	if len(targets) == 0 {
		return nil, nil
	}

	var (
		out  []ImageInfo
		errs []error
	)
	for _, t := range targets {
		res, err := t.client.ImageList(ctx, client.ImageListOptions{})
		if err != nil {
			errs = append(errs, fmt.Errorf("host %q: %w", t.host, err))
			continue
		}
		for _, img := range res.Items {
			dangling := len(img.RepoTags) == 0 || (len(img.RepoTags) == 1 && img.RepoTags[0] == "<none>:<none>")
			out = append(out, ImageInfo{
				Host:       t.host,
				ID:         img.ID,
				ShortID:    shortImageID(img.ID),
				RepoTags:   slices.Clone(img.RepoTags),
				Size:       img.Size,
				Created:    img.Created,
				Containers: img.Containers,
				Dangling:   dangling,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		keyI := imageSortKey(out[i])
		keyJ := imageSortKey(out[j])
		if keyI != keyJ {
			return keyI < keyJ
		}
		return out[i].ID < out[j].ID
	})

	return out, errors.Join(errs...)
}

func shortImageID(id string) string {
	s := strings.TrimPrefix(id, "sha256:")
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func imageSortKey(img ImageInfo) string {
	if len(img.RepoTags) > 0 && img.RepoTags[0] != "" {
		return img.RepoTags[0]
	}
	return img.ID
}

// ImageLayers returns the layer history for the given image on the target host,
// with whitespace normalized in CreatedBy.
func (m *Manager) ImageLayers(ctx context.Context, host, imageID string) ([]ImageLayer, error) {
	id := strings.TrimSpace(imageID)
	if id == "" {
		return nil, errors.New("image ID must not be empty")
	}
	cli, err := m.clientFor(host)
	if err != nil {
		return nil, err
	}

	res, err := cli.ImageHistory(ctx, id)
	if err != nil {
		return nil, err
	}

	layers := make([]ImageLayer, 0, len(res.Items))
	for _, item := range res.Items {
		layers = append(layers, ImageLayer{
			ID:        item.ID,
			Created:   item.Created,
			CreatedBy: strings.Join(strings.Fields(item.CreatedBy), " "),
			Size:      item.Size,
			Comment:   item.Comment,
			Tags:      slices.Clone(item.Tags),
		})
	}
	return layers, nil
}

// PullImage pulls an image reference on the target host, streaming progress
// messages to onProgress if provided.
func (m *Manager) PullImage(ctx context.Context, host, ref string, onProgress func(string)) error {
	cleanRef := strings.TrimSpace(ref)
	target := targetLabel(host, cleanRef)
	if err := m.checkWritable("image_pull", target); err != nil {
		return err
	}
	if err := validateImageRef(cleanRef); err != nil {
		return err
	}

	cli, err := m.clientFor(host)
	if err != nil {
		return err
	}

	resp, err := cli.ImagePull(ctx, cleanRef, client.ImagePullOptions{})
	if err != nil {
		audit.Global().RecordAction("image_pull_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}
	defer func() { _ = resp.Close() }()

	for msg, iterErr := range resp.JSONMessages(ctx) {
		if iterErr != nil {
			audit.Global().RecordAction("image_pull_error", fmt.Sprintf("%s: %v", target, iterErr))
			return iterErr
		}
		if msg.Error != nil {
			audit.Global().RecordAction("image_pull_error", fmt.Sprintf("%s: %v", target, msg.Error))
			return msg.Error
		}
		if onProgress != nil {
			if line := formatPullProgress(msg); line != "" {
				onProgress(line)
			}
		}
	}

	audit.Global().RecordAction("image_pull", target)
	return nil
}

func formatPullProgress(msg jsonstream.Message) string {
	status := strings.TrimSpace(msg.Status)
	if status == "" {
		return strings.TrimSpace(msg.Stream)
	}
	var base string
	if msg.ID != "" {
		base = msg.ID + ": " + status
	} else {
		base = status
	}
	if msg.Progress != nil && msg.Progress.Total > 0 {
		return fmt.Sprintf("%s (%d/%d)", base, msg.Progress.Current, msg.Progress.Total)
	}
	return base
}

func validateImageRef(ref string) error {
	if ref == "" {
		return errors.New("image reference must not be empty")
	}
	for _, r := range ref {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("invalid image reference %q: contains whitespace or control characters", ref)
		}
	}
	return nil
}

// BuildImage builds a Docker image from a local context directory on the
// target host, streaming build output to onProgress if provided.
func (m *Manager) BuildImage(ctx context.Context, host string, req ImageBuildRequest, onProgress func(string)) error {
	tag := strings.TrimSpace(req.Tag)
	targetName := tag
	if targetName == "" {
		targetName = strings.TrimSpace(req.ContextDir)
	}
	target := targetLabel(host, targetName)
	if err := m.checkWritable("image_build", target); err != nil {
		return err
	}

	ctxDir, dockerfile, err := validateBuildRequest(req, tag)
	if err != nil {
		return err
	}

	cli, err := m.clientFor(host)
	if err != nil {
		return err
	}

	tarReader, err := createBuildContextTar(ctx, ctxDir)
	if err != nil {
		audit.Global().RecordAction("image_build_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}
	defer func() { _ = tarReader.Close() }()

	opts := client.ImageBuildOptions{
		Dockerfile: filepath.ToSlash(dockerfile),
		NoCache:    req.NoCache,
		Remove:     true,
	}
	if tag != "" {
		opts.Tags = []string{tag}
	}

	res, err := cli.ImageBuild(ctx, tarReader, opts)
	if err != nil {
		audit.Global().RecordAction("image_build_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}
	defer func() { _ = res.Body.Close() }()

	if err := streamBuildOutput(res.Body, onProgress); err != nil {
		audit.Global().RecordAction("image_build_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}

	audit.Global().RecordAction("image_build", target)
	return nil
}

func validateBuildRequest(req ImageBuildRequest, tag string) (string, string, error) {
	ctxDir := strings.TrimSpace(req.ContextDir)
	if ctxDir == "" {
		return "", "", errors.New("build context directory must not be empty")
	}
	info, err := os.Stat(ctxDir)
	if err != nil {
		return "", "", fmt.Errorf("build context %q: %w", ctxDir, err)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("build context %q is not a directory", ctxDir)
	}

	df := strings.TrimSpace(req.Dockerfile)
	if df == "" {
		df = "Dockerfile"
	}
	if filepath.IsAbs(df) {
		return "", "", fmt.Errorf("dockerfile %q must be a relative path", df)
	}
	cleanDF := filepath.Clean(df)
	if cleanDF == "." || cleanDF == ".." || strings.HasPrefix(cleanDF, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("dockerfile %q must stay within build context", df)
	}

	f, err := os.OpenInRoot(ctxDir, cleanDF)
	if err != nil {
		return "", "", fmt.Errorf("dockerfile %q: %w", cleanDF, err)
	}
	dfInfo, statErr := f.Stat()
	_ = f.Close()
	if statErr != nil {
		return "", "", fmt.Errorf("dockerfile %q: %w", cleanDF, statErr)
	}
	if dfInfo.IsDir() {
		return "", "", fmt.Errorf("dockerfile %q is a directory", cleanDF)
	}

	if tag != "" {
		if err := validateImageRef(tag); err != nil {
			return "", "", err
		}
	}

	return ctxDir, cleanDF, nil
}

func streamBuildOutput(body io.Reader, onProgress func(string)) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), maxBuildOutputLineBytes)
	for scanner.Scan() {
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var line buildOutputLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			return fmt.Errorf("decode build output: %w", err)
		}
		if line.Stream != "" && onProgress != nil {
			if msg := strings.TrimRight(line.Stream, "\r\n"); msg != "" {
				onProgress(msg)
			}
		}
		if line.ErrorDetail != nil && line.ErrorDetail.Message != "" {
			return errors.New(line.ErrorDetail.Message)
		}
		if line.Error != "" {
			return errors.New(line.Error)
		}
	}
	return scanner.Err()
}

type dockerIgnoreRule struct {
	pattern string
	negated bool
}

const (
	maxDockerIgnoreBytes = 1 << 20
	maxBuildContextBytes = 512 << 20
	maxBuildContextFiles = 100000
)

func loadDockerIgnore(root *os.Root) ([]dockerIgnoreRule, bool, error) {
	f, err := root.Open(".dockerignore")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	defer func() { _ = f.Close() }()

	var rules []dockerIgnoreRule
	hasNegation := false
	scanner := bufio.NewScanner(io.LimitReader(f, maxDockerIgnoreBytes))
	scanner.Buffer(make([]byte, 0, 64*1024), maxDockerIgnoreBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		negated := false
		if strings.HasPrefix(line, "!") {
			negated = true
			hasNegation = true
			line = strings.TrimSpace(line[1:])
		}
		line = strings.TrimPrefix(filepath.ToSlash(line), "./")
		line = strings.TrimPrefix(line, "/")
		line = strings.TrimSuffix(line, "/")
		if line == "" {
			continue
		}
		rules = append(rules, dockerIgnoreRule{
			pattern: line,
			negated: negated,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, false, err
	}
	return rules, hasNegation, nil
}

func isIgnoredPath(relSlash string, rules []dockerIgnoreRule) bool {
	if relSlash == "." || relSlash == "" {
		return false
	}
	ignored := false
	for _, rule := range rules {
		if matchDockerIgnorePattern(rule.pattern, relSlash) {
			ignored = !rule.negated
		}
	}
	return ignored
}

func matchDockerIgnorePattern(pattern, relSlash string) bool {
	if relSlash == pattern || strings.HasPrefix(relSlash, pattern+"/") {
		return true
	}
	if strings.Contains(pattern, "**") {
		patParts := strings.Split(pattern, "/")
		pathParts := strings.Split(relSlash, "/")
		if matchSegments(patParts, pathParts) {
			return true
		}
		// Match any ancestor directory against the pattern too.
		for i := 1; i < len(pathParts); i++ {
			if matchSegments(patParts, pathParts[:i]) {
				return true
			}
		}
		return false
	}
	if matched, err := path.Match(pattern, relSlash); err == nil && matched {
		return true
	}
	if !strings.Contains(pattern, "/") {
		for _, seg := range strings.Split(relSlash, "/") {
			if matched, err := path.Match(pattern, seg); err == nil && matched {
				return true
			}
		}
	} else {
		// Check if any ancestor directory matches the multi-segment wildcard pattern.
		parts := strings.Split(relSlash, "/")
		for i := 1; i < len(parts); i++ {
			if matched, err := path.Match(pattern, strings.Join(parts[:i], "/")); err == nil && matched {
				return true
			}
		}
	}
	return false
}

func matchSegments(patParts, pathParts []string) bool {
	if len(patParts) == 0 {
		return len(pathParts) == 0
	}
	if patParts[0] == "**" {
		for len(patParts) > 1 && patParts[1] == "**" {
			patParts = patParts[1:]
		}
		if len(patParts) == 1 {
			return true
		}
		for i := 0; i <= len(pathParts); i++ {
			if matchSegments(patParts[1:], pathParts[i:]) {
				return true
			}
		}
		return false
	}
	if len(pathParts) == 0 {
		return false
	}
	matched, err := path.Match(patParts[0], pathParts[0])
	if err != nil || !matched {
		return false
	}
	return matchSegments(patParts[1:], pathParts[1:])
}

func createBuildContextTar(ctx context.Context, contextDir string) (io.ReadCloser, error) {
	absRoot, err := filepath.Abs(contextDir)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = resolved
	}
	root, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, err
	}

	rules, hasNegation, err := loadDockerIgnore(root)
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("read .dockerignore: %w", err)
	}

	pr, pw := io.Pipe()
	go func() {
		var writeErr error
		defer func() {
			_ = root.Close()
			if writeErr != nil {
				_ = pw.CloseWithError(writeErr)
			} else {
				_ = pw.Close()
			}
		}()

		tw := tar.NewWriter(pw)
		var totalBytes int64
		var fileCount int

		writeErr = filepath.WalkDir(absRoot, func(currPath string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if ctx != nil {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			rel, err := filepath.Rel(absRoot, currPath)
			if err != nil {
				return err
			}
			if rel == "." {
				return nil
			}
			relSlash := filepath.ToSlash(rel)

			if d.Name() == ".git" {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}

			if isIgnoredPath(relSlash, rules) {
				if d.IsDir() && !hasNegation {
					return filepath.SkipDir
				}
				return nil
			}

			fileCount++
			if fileCount > maxBuildContextFiles {
				return fmt.Errorf("build context exceeds %d files", maxBuildContextFiles)
			}

			info, err := root.Lstat(rel)
			if err != nil {
				return err
			}
			mode := info.Mode()

			switch {
			case mode&os.ModeSymlink != 0:
				linkTarget, err := root.Readlink(rel)
				if err != nil {
					return err
				}
				if !symlinkWithinRoot(absRoot, currPath, linkTarget) {
					return nil
				}
				hdr, err := tar.FileInfoHeader(info, linkTarget)
				if err != nil {
					return err
				}
				hdr.Name = relSlash
				return tw.WriteHeader(hdr)
			case mode.IsDir():
				hdr, err := tar.FileInfoHeader(info, "")
				if err != nil {
					return err
				}
				hdr.Name = relSlash + "/"
				return tw.WriteHeader(hdr)
			case mode.IsRegular():
				f, err := root.Open(rel)
				if err != nil {
					return err
				}
				fInfo, err := f.Stat()
				if err != nil {
					_ = f.Close()
					return err
				}
				totalBytes += fInfo.Size()
				if totalBytes > maxBuildContextBytes {
					_ = f.Close()
					return fmt.Errorf("build context exceeds %d bytes", maxBuildContextBytes)
				}
				hdr, err := tar.FileInfoHeader(fInfo, "")
				if err != nil {
					_ = f.Close()
					return err
				}
				hdr.Name = relSlash
				if err := tw.WriteHeader(hdr); err != nil {
					_ = f.Close()
					return err
				}
				_, copyErr := io.CopyN(tw, f, fInfo.Size())
				closeErr := f.Close()
				if copyErr != nil {
					return copyErr
				}
				return closeErr
			default:
				// Skip non-regular files such as FIFOs, sockets, and device nodes.
				return nil
			}
		})
		if closeErr := tw.Close(); writeErr == nil && closeErr != nil {
			writeErr = closeErr
		}
	}()

	return pr, nil
}

func symlinkWithinRoot(absRoot, linkPath, linkTarget string) bool {
	if filepath.IsAbs(linkTarget) {
		return false
	}
	resolved := filepath.Clean(filepath.Join(filepath.Dir(linkPath), linkTarget))
	rel, err := filepath.Rel(absRoot, resolved)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// RemoveImage removes an image by ID or reference on the target host,
// returning deleted and untagged summaries.
func (m *Manager) RemoveImage(ctx context.Context, host, imageID string, force bool) ([]string, error) {
	id := strings.TrimSpace(imageID)
	target := targetLabel(host, id)
	if err := m.checkWritable("image_remove", target); err != nil {
		return nil, err
	}
	if id == "" {
		return nil, errors.New("image ID must not be empty")
	}

	cli, err := m.clientFor(host)
	if err != nil {
		return nil, err
	}

	res, err := cli.ImageRemove(ctx, id, client.ImageRemoveOptions{
		Force:         force,
		PruneChildren: true,
	})
	if err != nil {
		audit.Global().RecordAction("image_remove_error", fmt.Sprintf("%s: %v", target, err))
		return nil, err
	}

	out := make([]string, 0, len(res.Items))
	for _, item := range res.Items {
		if item.Untagged != "" {
			out = append(out, "untagged: "+item.Untagged)
		}
		if item.Deleted != "" {
			out = append(out, "deleted: "+item.Deleted)
		}
	}

	audit.Global().RecordAction("image_remove", target)
	return out, nil
}
