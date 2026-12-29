package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeLogsDaemon serves a Docker API with one container that has written
// total log lines, "<name> line 1" being the oldest.
func fakeLogsDaemon(t *testing.T, name, id, state string, total int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			// Like the real daemon, stopped containers need all=1.
			if state != "running" && r.URL.Query().Get("all") != "1" {
				_, _ = io.WriteString(w, `[]`)
				return
			}
			_, _ = fmt.Fprintf(w, `[{"Id":%q,"Names":["/%s"],"State":%q}]`, id, name, state)
		case strings.HasSuffix(r.URL.Path, "/containers/"+id+"/json"):
			_, _ = fmt.Fprintf(w, `{"Id":%q,"Config":{"Tty":false}}`, id)
		case strings.HasSuffix(r.URL.Path, "/containers/"+id+"/logs"):
			tail, err := strconv.Atoi(r.URL.Query().Get("tail"))
			if err != nil {
				http.Error(w, `{"message":"the test expects a bounded tail"}`, http.StatusBadRequest)
				return
			}
			for i := max(total-tail, 0) + 1; i <= total; i++ {
				line := fmt.Sprintf("%s line %d\n", name, i)
				header := make([]byte, 8)
				header[0] = 1
				binary.BigEndian.PutUint32(header[4:], uint32(len(line))) // #nosec G115 -- short test line
				_, _ = w.Write(append(header, line...))
			}
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Api-Version", "1.52")
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	return "tcp://" + strings.TrimPrefix(srv.URL, "http://")
}

// startMCPStdio runs the real "gowatch mcp" command with its stdin and stdout
// replaced by pipes and returns a client connected to it.
func startMCPStdio(t *testing.T, args ...string) *sdkmcp.ClientSession {
	t.Helper()
	serverIn, clientOut, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	clientIn, serverOut, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = serverIn, serverOut

	var stderr bytes.Buffer
	exit := make(chan int, 1)
	go func() { exit <- run(append([]string{"mcp"}, args...), io.Discard, &stderr) }()

	t.Cleanup(func() {
		_ = clientOut.Close() // EOF on stdin ends the server
		select {
		case code := <-exit:
			if code != 0 {
				t.Errorf("gowatch mcp exited with %d: %s", code, stderr.String())
			}
			os.Stdin, os.Stdout = oldIn, oldOut
		case <-time.After(10 * time.Second):
			t.Error("gowatch mcp did not stop when its stdin was closed")
		}
		for _, f := range []*os.File{serverIn, serverOut, clientIn} {
			_ = f.Close()
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).
		Connect(ctx, &sdkmcp.IOTransport{Reader: clientIn, Writer: clientOut}, nil)
	if err != nil {
		t.Fatalf("client Connect() error = %v", err)
	}
	return session
}

func TestRunMCPServesLiveContainerLogs(t *testing.T) {
	const localID, remoteID = "aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb"
	local := fakeLogsDaemon(t, "web", localID, "running", 300)
	remote := fakeLogsDaemon(t, "job", remoteID, "exited", 300)

	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("DOCKER_HOST", local)
	t.Setenv("DOCKER_API_VERSION", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")
	cfgPath := filepath.Join(home, "gowatch.test.yaml")
	cfg := fmt.Sprintf("hosts:\n  - name: far\n    address: %s\n", remote)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	session := startMCPStdio(t, "--config", cfgPath)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, tt := range []struct {
		args map[string]any
		name string
		want string
	}{
		{name: "running container on the local host", args: map[string]any{"container_id": localID, "tail": 120}, want: "web"},
		{name: "stopped container on a remote host", args: map[string]any{"host": "far", "container_id": remoteID, "tail": 120}, want: "job"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{Name: "get_container_logs", Arguments: tt.args})
			if err != nil {
				t.Fatalf("CallTool() error = %v", err)
			}
			text, ok := res.Content[0].(*sdkmcp.TextContent)
			if !ok || res.IsError {
				t.Fatalf("get_container_logs failed: %+v", res.Content[0])
			}
			var out struct {
				Lines []string `json:"lines"`
			}
			if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Lines) != 120 {
				t.Fatalf("got %d lines, want the 120 that were asked for", len(out.Lines))
			}
			if first, last := out.Lines[0], out.Lines[119]; first != tt.want+" line 181" || last != tt.want+" line 300" {
				t.Errorf("got lines %q to %q, want the newest 120 of %q", first, last, tt.want)
			}
		})
	}

	// Live logs come with the default read-only server: no mutation tool.
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %q is exposed without mutations being allowed", tool.Name)
		}
	}
}
