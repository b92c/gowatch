package docker

import (
	"archive/tar"
	"context"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/jsonstream"
	"github.com/moby/moby/client"
)

type mockImagesClient struct {
	ManagementClient
	imageListFn    func(ctx context.Context, options client.ImageListOptions) (client.ImageListResult, error)
	imagePullFn    func(ctx context.Context, refStr string, options client.ImagePullOptions) (client.ImagePullResponse, error)
	imageRemoveFn  func(ctx context.Context, imageID string, options client.ImageRemoveOptions) (client.ImageRemoveResult, error)
	imageBuildFn   func(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions) (client.ImageBuildResult, error)
	imageHistoryFn func(ctx context.Context, imageID string, historyOpts ...client.ImageHistoryOption) (client.ImageHistoryResult, error)
}

func (m *mockImagesClient) ImageList(ctx context.Context, options client.ImageListOptions) (client.ImageListResult, error) {
	if m.imageListFn != nil {
		return m.imageListFn(ctx, options)
	}
	return client.ImageListResult{}, nil
}

func (m *mockImagesClient) ImagePull(ctx context.Context, refStr string, options client.ImagePullOptions) (client.ImagePullResponse, error) {
	if m.imagePullFn != nil {
		return m.imagePullFn(ctx, refStr, options)
	}
	return &mockImagePullResponse{}, nil
}

func (m *mockImagesClient) ImageRemove(ctx context.Context, imageID string, options client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
	if m.imageRemoveFn != nil {
		return m.imageRemoveFn(ctx, imageID, options)
	}
	return client.ImageRemoveResult{}, nil
}

func (m *mockImagesClient) ImageBuild(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions) (client.ImageBuildResult, error) {
	if m.imageBuildFn != nil {
		return m.imageBuildFn(ctx, buildContext, options)
	}
	return client.ImageBuildResult{Body: io.NopCloser(strings.NewReader(""))}, nil
}

func (m *mockImagesClient) ImageHistory(ctx context.Context, imageID string, historyOpts ...client.ImageHistoryOption) (client.ImageHistoryResult, error) {
	if m.imageHistoryFn != nil {
		return m.imageHistoryFn(ctx, imageID, historyOpts...)
	}
	return client.ImageHistoryResult{}, nil
}

type pullMsgItem struct {
	msg jsonstream.Message
	err error
}

type mockImagePullResponse struct {
	items  []pullMsgItem
	closed bool
}

func (r *mockImagePullResponse) Read(_ []byte) (int, error) {
	return 0, io.EOF
}

func (r *mockImagePullResponse) Close() error {
	r.closed = true
	return nil
}

func (r *mockImagePullResponse) Wait(_ context.Context) error {
	return nil
}

func (r *mockImagePullResponse) JSONMessages(_ context.Context) iter.Seq2[jsonstream.Message, error] {
	return func(yield func(jsonstream.Message, error) bool) {
		for _, item := range r.items {
			if !yield(item.msg, item.err) {
				return
			}
		}
	}
}

func TestManagerListImages(t *testing.T) {
	localCli := &mockImagesClient{
		imageListFn: func(_ context.Context, _ client.ImageListOptions) (client.ImageListResult, error) {
			return client.ImageListResult{
				Items: []image.Summary{
					{
						ID:         "sha256:bbbbbbbbbbbb111111111111",
						RepoTags:   []string{"zebra:latest"},
						Size:       200,
						Created:    1700000002,
						Containers: 1,
					},
					{
						ID:         "sha256:aaaaaaaaaaaa222222222222",
						RepoTags:   nil,
						Size:       100,
						Created:    1700000001,
						Containers: 0,
					},
					{
						ID:         "sha256:cccccccccccc333333333333",
						RepoTags:   []string{"alpine:3.20"},
						Size:       50,
						Created:    1700000000,
						Containers: 2,
					},
				},
			}, nil
		},
	}
	remoteOK := &mockImagesClient{
		imageListFn: func(_ context.Context, _ client.ImageListOptions) (client.ImageListResult, error) {
			return client.ImageListResult{
				Items: []image.Summary{
					{
						ID:       "sha256:dddddddddddd444444444444",
						RepoTags: []string{"<none>:<none>"},
						Size:     75,
					},
				},
			}, nil
		},
	}
	remoteErr := &mockImagesClient{
		imageListFn: func(_ context.Context, _ client.ImageListOptions) (client.ImageListResult, error) {
			return client.ImageListResult{}, errors.New("connection refused")
		},
	}

	mgr := NewManagerWithHosts(
		localCli,
		func(name string) (ManagementClient, bool) {
			switch name {
			case "prod-1":
				return remoteOK, true
			case "prod-2":
				return remoteErr, true
			default:
				return nil, false
			}
		},
		func() []string { return []string{"prod-2", "prod-1"} },
		ManagerOptions{},
	)

	images, err := mgr.ListImages(context.Background())
	if err == nil || !strings.Contains(err.Error(), "prod-2") {
		t.Fatalf("expected error mentioning prod-2, got %v", err)
	}
	if len(images) != 4 {
		t.Fatalf("expected 4 images, got %d", len(images))
	}

	// Sorted by Host ("local" < "prod-1"), then RepoTag/ID.
	if images[0].Host != "local" || images[0].ShortID != "cccccccccccc" || images[0].Dangling {
		t.Fatalf("unexpected images[0]: %+v", images[0])
	}
	if images[1].Host != "local" || images[1].ShortID != "aaaaaaaaaaaa" || !images[1].Dangling {
		t.Fatalf("unexpected images[1]: %+v", images[1])
	}
	if images[2].Host != "local" || images[2].ShortID != "bbbbbbbbbbbb" || images[2].Dangling {
		t.Fatalf("unexpected images[2]: %+v", images[2])
	}
	if images[3].Host != "prod-1" || !images[3].Dangling {
		t.Fatalf("unexpected images[3]: %+v", images[3])
	}
}

func TestManagerImageLayers(t *testing.T) {
	cli := &mockImagesClient{
		imageHistoryFn: func(_ context.Context, imageID string, _ ...client.ImageHistoryOption) (client.ImageHistoryResult, error) {
			if imageID != "alpine:3.20" {
				t.Fatalf("unexpected imageID %q", imageID)
			}
			return client.ImageHistoryResult{
				Items: []image.HistoryResponseItem{
					{
						ID:        "sha256:111",
						Created:   1700000100,
						CreatedBy: "RUN   /bin/sh\t-c\n  apk add --no-cache curl  ",
						Size:      1024,
						Comment:   "buildkit",
						Tags:      []string{"alpine:3.20"},
					},
				},
			}, nil
		},
	}

	mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})

	if _, err := mgr.ImageLayers(context.Background(), "local", "   "); err == nil {
		t.Fatal("expected error for empty imageID")
	}
	if _, err := mgr.ImageLayers(context.Background(), "missing", "alpine:3.20"); err == nil {
		t.Fatal("expected error for unknown host")
	}

	layers, err := mgr.ImageLayers(context.Background(), "local", "alpine:3.20")
	if err != nil {
		t.Fatalf("ImageLayers failed: %v", err)
	}
	if len(layers) != 1 {
		t.Fatalf("expected 1 layer, got %d", len(layers))
	}
	if layers[0].CreatedBy != "RUN /bin/sh -c apk add --no-cache curl" {
		t.Fatalf("unexpected normalized CreatedBy: %q", layers[0].CreatedBy)
	}
	if !slices.Equal(layers[0].Tags, []string{"alpine:3.20"}) {
		t.Fatalf("unexpected tags: %v", layers[0].Tags)
	}
}

func TestManagerPullImage(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		resp := &mockImagePullResponse{
			items: []pullMsgItem{
				{msg: jsonstream.Message{Status: "Pulling from library/alpine", ID: "3.20"}},
				{msg: jsonstream.Message{
					ID:       "abc123",
					Status:   "Downloading",
					Progress: &jsonstream.Progress{Current: 50, Total: 100},
				}},
				{msg: jsonstream.Message{Status: "Status: Downloaded newer image for alpine:3.20"}},
			},
		}
		var pulledRef string
		cli := &mockImagesClient{
			imagePullFn: func(_ context.Context, refStr string, _ client.ImagePullOptions) (client.ImagePullResponse, error) {
				pulledRef = refStr
				return resp, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})

		var progress []string
		err := mgr.PullImage(context.Background(), "local", " alpine:3.20 ", func(s string) {
			progress = append(progress, s)
		})
		if err != nil {
			t.Fatalf("PullImage failed: %v", err)
		}
		if pulledRef != "alpine:3.20" {
			t.Fatalf("expected trimmed ref, got %q", pulledRef)
		}
		if !resp.closed {
			t.Fatal("expected pull response to be closed")
		}
		wantProgress := []string{
			"3.20: Pulling from library/alpine",
			"abc123: Downloading (50/100)",
			"Status: Downloaded newer image for alpine:3.20",
		}
		if !slices.Equal(progress, wantProgress) {
			t.Fatalf("unexpected progress: got %v, want %v", progress, wantProgress)
		}
	})

	t.Run("read only", func(t *testing.T) {
		called := false
		cli := &mockImagesClient{
			imagePullFn: func(_ context.Context, _ string, _ client.ImagePullOptions) (client.ImagePullResponse, error) {
				called = true
				return nil, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{ReadOnly: true})
		err := mgr.PullImage(context.Background(), "local", "alpine:3.20", nil)
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("expected ErrReadOnly, got %v", err)
		}
		if called {
			t.Fatal("expected ImagePull not to be called in read-only mode")
		}
	})

	t.Run("invalid ref", func(t *testing.T) {
		mgr := NewManagerWithHosts(&mockImagesClient{}, nil, nil, ManagerOptions{})
		for _, bad := range []string{"", "   ", "alpine latest", "alpine\n3.20"} {
			if err := mgr.PullImage(context.Background(), "local", bad, nil); err == nil {
				t.Fatalf("expected error for invalid ref %q", bad)
			}
		}
	})

	t.Run("stream error message", func(t *testing.T) {
		resp := &mockImagePullResponse{
			items: []pullMsgItem{
				{msg: jsonstream.Message{Status: "Pulling"}},
				{msg: jsonstream.Message{Error: &jsonstream.Error{Code: 404, Message: "manifest unknown"}}},
			},
		}
		cli := &mockImagesClient{
			imagePullFn: func(_ context.Context, _ string, _ client.ImagePullOptions) (client.ImagePullResponse, error) {
				return resp, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		err := mgr.PullImage(context.Background(), "local", "nonexistent:tag", nil)
		if err == nil || !strings.Contains(err.Error(), "manifest unknown") {
			t.Fatalf("expected manifest unknown error, got %v", err)
		}
		if !resp.closed {
			t.Fatal("expected response to be closed on error")
		}
	})

	t.Run("iterator error", func(t *testing.T) {
		resp := &mockImagePullResponse{
			items: []pullMsgItem{
				{err: errors.New("unexpected EOF")},
			},
		}
		cli := &mockImagesClient{
			imagePullFn: func(_ context.Context, _ string, _ client.ImagePullOptions) (client.ImagePullResponse, error) {
				return resp, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		err := mgr.PullImage(context.Background(), "local", "alpine:3.20", nil)
		if err == nil || !strings.Contains(err.Error(), "unexpected EOF") {
			t.Fatalf("expected unexpected EOF error, got %v", err)
		}
	})
}

func TestManagerBuildImage(t *testing.T) {
	t.Run("success with dockerignore and filtering", func(t *testing.T) {
		ctxDir := t.TempDir()
		outsideDir := t.TempDir()
		outsideFile := filepath.Join(outsideDir, "secret.txt")
		if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}

		mustWrite := func(rel, content string) {
			t.Helper()
			full := filepath.Join(ctxDir, rel)
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		mustWrite("Dockerfile", "FROM alpine:3.20\nCOPY app.txt /app.txt\n")
		mustWrite("app.txt", "hello")
		mustWrite("debug.log", "ignored log")
		mustWrite("ignored_dir/data.txt", "ignored dir")
		mustWrite(".git/HEAD", "ref: refs/heads/main\n")
		mustWrite(".dockerignore", "\n# comment\n*.log\nignored_dir/\n")

		// Valid relative symlink inside context.
		if err := os.Symlink("app.txt", filepath.Join(ctxDir, "app.link")); err != nil {
			t.Fatal(err)
		}
		// Escaping symlink pointing outside contextDir; must be skipped.
		if err := os.Symlink(outsideFile, filepath.Join(ctxDir, "escape.link")); err != nil {
			t.Fatal(err)
		}
		relEscape, err := filepath.Rel(ctxDir, outsideFile)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(relEscape, filepath.Join(ctxDir, "rel_escape.link")); err != nil {
			t.Fatal(err)
		}

		var gotOpts client.ImageBuildOptions
		tarEntries := make(map[string]tar.Header)
		cli := &mockImagesClient{
			imageBuildFn: func(_ context.Context, buildContext io.Reader, options client.ImageBuildOptions) (client.ImageBuildResult, error) {
				gotOpts = options
				tr := tar.NewReader(buildContext)
				for {
					hdr, err := tr.Next()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						t.Fatalf("read build context tar: %v", err)
					}
					tarEntries[hdr.Name] = *hdr
					if hdr.Typeflag == tar.TypeReg {
						if _, err := io.Copy(io.Discard, tr); err != nil {
							t.Fatal(err)
						}
					}
				}
				ndjson := "{\"stream\":\"Step 1/2 : FROM alpine:3.20\\n\"}\n{\"stream\":\"Successfully built 123456\\n\"}\n"
				return client.ImageBuildResult{Body: io.NopCloser(strings.NewReader(ndjson))}, nil
			},
		}

		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		var progress []string
		err = mgr.BuildImage(context.Background(), "local", ImageBuildRequest{
			ContextDir: ctxDir,
			Tag:        "myapp:v1",
			NoCache:    true,
		}, func(s string) {
			progress = append(progress, s)
		})
		if err != nil {
			t.Fatalf("BuildImage failed: %v", err)
		}

		if gotOpts.Dockerfile != "Dockerfile" || !gotOpts.NoCache || !gotOpts.Remove {
			t.Fatalf("unexpected build options: %+v", gotOpts)
		}
		if !slices.Equal(gotOpts.Tags, []string{"myapp:v1"}) {
			t.Fatalf("unexpected tags: %v", gotOpts.Tags)
		}
		if _, ok := tarEntries["Dockerfile"]; !ok {
			t.Fatal("expected Dockerfile in tar")
		}
		if _, ok := tarEntries["app.txt"]; !ok {
			t.Fatal("expected app.txt in tar")
		}
		if hdr, ok := tarEntries["app.link"]; !ok || hdr.Typeflag != tar.TypeSymlink {
			t.Fatalf("expected internal symlink app.link in tar, got %+v (ok=%v)", hdr, ok)
		}
		for _, forbidden := range []string{".git", ".git/HEAD", "debug.log", "ignored_dir", "ignored_dir/data.txt", "escape.link", "rel_escape.link"} {
			if _, ok := tarEntries[forbidden]; ok {
				t.Fatalf("expected %q to be excluded from tar", forbidden)
			}
		}
		wantProgress := []string{
			"Step 1/2 : FROM alpine:3.20",
			"Successfully built 123456",
		}
		if !slices.Equal(progress, wantProgress) {
			t.Fatalf("unexpected progress: got %v, want %v", progress, wantProgress)
		}
	})

	t.Run("path traversal and validation", func(t *testing.T) {
		ctxDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(ctxDir, "Dockerfile"), []byte("FROM scratch\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(ctxDir, "subdir"), 0o750); err != nil {
			t.Fatal(err)
		}

		mgr := NewManagerWithHosts(&mockImagesClient{}, nil, nil, ManagerOptions{})

		cases := []ImageBuildRequest{
			{ContextDir: ""},
			{ContextDir: filepath.Join(ctxDir, "missing")},
			{ContextDir: filepath.Join(ctxDir, "Dockerfile")},
			{ContextDir: ctxDir, Dockerfile: "../Dockerfile"},
			{ContextDir: ctxDir, Dockerfile: "subdir/../../Dockerfile"},
			{ContextDir: ctxDir, Dockerfile: "/etc/passwd"},
			{ContextDir: ctxDir, Dockerfile: "."},
			{ContextDir: ctxDir, Dockerfile: "subdir"},
			{ContextDir: ctxDir, Dockerfile: "Dockerfile.missing"},
			{ContextDir: ctxDir, Tag: "bad tag"},
		}
		for _, req := range cases {
			if err := mgr.BuildImage(context.Background(), "local", req, nil); err == nil {
				t.Fatalf("expected validation error for %+v", req)
			}
		}
	})

	t.Run("build stream errorDetail and error", func(t *testing.T) {
		ctxDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(ctxDir, "Dockerfile"), []byte("FROM scratch\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		for _, payload := range []string{
			`{"errorDetail":{"message":"COPY failed: file not found"},"error":"COPY failed"}` + "\n",
			`{"error":"executor failed running [/bin/sh -c exit 1]"}` + "\n",
		} {
			cli := &mockImagesClient{
				imageBuildFn: func(_ context.Context, buildContext io.Reader, _ client.ImageBuildOptions) (client.ImageBuildResult, error) {
					_, _ = io.Copy(io.Discard, buildContext)
					return client.ImageBuildResult{Body: io.NopCloser(strings.NewReader(payload))}, nil
				},
			}
			mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
			err := mgr.BuildImage(context.Background(), "local", ImageBuildRequest{ContextDir: ctxDir}, nil)
			if err == nil {
				t.Fatalf("expected error for build payload %q", payload)
			}
		}
	})

	t.Run("read only", func(t *testing.T) {
		ctxDir := t.TempDir()
		mgr := NewManagerWithHosts(&mockImagesClient{}, nil, nil, ManagerOptions{ReadOnly: true})
		err := mgr.BuildImage(context.Background(), "local", ImageBuildRequest{ContextDir: ctxDir}, nil)
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("expected ErrReadOnly, got %v", err)
		}
	})
}

func TestManagerRemoveImage(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		var gotOpts client.ImageRemoveOptions
		cli := &mockImagesClient{
			imageRemoveFn: func(_ context.Context, imageID string, options client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
				if imageID != "myapp:v1" {
					t.Fatalf("unexpected imageID %q", imageID)
				}
				gotOpts = options
				return client.ImageRemoveResult{
					Items: []image.DeleteResponse{
						{Untagged: "myapp:v1"},
						{Deleted: "sha256:123456"},
					},
				}, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		summaries, err := mgr.RemoveImage(context.Background(), "local", " myapp:v1 ", true)
		if err != nil {
			t.Fatalf("RemoveImage failed: %v", err)
		}
		if !gotOpts.Force || !gotOpts.PruneChildren {
			t.Fatalf("unexpected remove options: %+v", gotOpts)
		}
		want := []string{"untagged: myapp:v1", "deleted: sha256:123456"}
		if !slices.Equal(summaries, want) {
			t.Fatalf("unexpected summaries: got %v, want %v", summaries, want)
		}
	})

	t.Run("validation and read only", func(t *testing.T) {
		mgr := NewManagerWithHosts(&mockImagesClient{}, nil, nil, ManagerOptions{})
		if _, err := mgr.RemoveImage(context.Background(), "local", "  ", false); err == nil {
			t.Fatal("expected error for empty imageID")
		}

		roMgr := NewManagerWithHosts(&mockImagesClient{}, nil, nil, ManagerOptions{ReadOnly: true})
		if _, err := roMgr.RemoveImage(context.Background(), "local", "alpine:3.20", false); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("expected ErrReadOnly, got %v", err)
		}
	})

	t.Run("client error", func(t *testing.T) {
		cli := &mockImagesClient{
			imageRemoveFn: func(_ context.Context, _ string, _ client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
				return client.ImageRemoveResult{}, errors.New("image is referenced in multiple repositories")
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		if _, err := mgr.RemoveImage(context.Background(), "local", "alpine:3.20", false); err == nil {
			t.Fatal("expected error from ImageRemove")
		}
	})
}

func TestBuildContextTarReadError(t *testing.T) {
	if _, err := createBuildContextTar(context.Background(), filepath.Join(t.TempDir(), "does-not-exist")); err == nil {
		t.Fatal("expected error for non-existent context dir")
	}
}

func TestDockerIgnoreDoublestarAndWildcardDirWithNegation(t *testing.T) {
	rules := []dockerIgnoreRule{
		{pattern: "**/.env"},
		{pattern: "**/*.pem"},
		{pattern: "secret*"},
		{pattern: "!keep.txt", negated: true},
	}
	if !isIgnoredPath("sub/dir/.env", rules) {
		t.Error("expected **/.env to ignore sub/dir/.env")
	}
	if !isIgnoredPath("certs/prod/server.pem", rules) {
		t.Error("expected **/*.pem to ignore certs/prod/server.pem")
	}
	if !isIgnoredPath("secrets/api.key", rules) {
		t.Error("expected wildcard dir secret* to ignore secrets/api.key even when negation exists")
	}
	if isIgnoredPath("keep.txt", rules) {
		t.Error("expected negated !keep.txt not to be ignored")
	}
}
