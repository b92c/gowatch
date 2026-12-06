package docker

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/moby/moby/client"
	"golang.org/x/term"
)

// OpenInteractiveShell attaches an interactive TTY shell session to the target
// container, streaming stdin and stdout until the session exits or ctx is canceled.
func (m *Manager) OpenInteractiveShell(ctx context.Context, host, containerID, shell string, stdin *os.File, stdout io.Writer) error {
	target := targetLabel(host, containerID)
	if err := m.checkWritable("container_shell", target); err != nil {
		return err
	}

	if strings.TrimSpace(shell) == "" {
		shell = m.DefaultShell()
	}

	cli, err := m.clientFor(host)
	if err != nil {
		return err
	}

	var (
		consoleSize client.ConsoleSize
		fd          int
		isTTY       bool
	)
	if stdin != nil {
		fd = int(stdin.Fd())
		if term.IsTerminal(fd) {
			isTTY = true
			if w, h, sizeErr := term.GetSize(fd); sizeErr == nil && w > 0 && h > 0 {
				consoleSize = client.ConsoleSize{
					Width:  uint(w),
					Height: uint(h),
				}
			}
		}
	}

	attachCtx, cancelAttach := context.WithTimeout(ctx, m.opts.ExecTimeout)
	created, attached, err := createAndAttachShell(attachCtx, cli, containerID, shell, consoleSize)
	if err != nil && shell != defaultShellPath {
		created, attached, err = createAndAttachShell(attachCtx, cli, containerID, defaultShellPath, consoleSize)
	}
	cancelAttach()
	if err != nil {
		audit.Global().RecordAction("container_shell_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}

	if isTTY {
		if state, rawErr := term.MakeRaw(fd); rawErr == nil {
			defer func() { _ = term.Restore(fd, state) }()
		}
	}

	stopResize := watchResize(ctx, cli, created.ID, stdin)
	defer stopResize()

	if stdin != nil {
		go func() {
			_, _ = io.Copy(attached.Conn, stdin)
			_ = attached.CloseWrite()
		}()
	}

	outDone := make(chan error, 1)
	go func() {
		dst := stdout
		if dst == nil {
			dst = io.Discard
		}
		_, copyErr := io.Copy(dst, attached.Reader)
		outDone <- copyErr
	}()

	var copyErr error
	select {
	case copyErr = <-outDone:
	case <-ctx.Done():
		attached.Close()
		<-outDone
		copyErr = ctx.Err()
	}

	attached.Close()
	if copyErr != nil {
		audit.Global().RecordAction("container_shell_error", fmt.Sprintf("%s: %v", target, copyErr))
		return copyErr
	}

	audit.Global().RecordAction("container_shell", target)
	return nil
}

func createAndAttachShell(ctx context.Context, cli ManagementClient, containerID, shell string, size client.ConsoleSize) (client.ExecCreateResult, client.ExecAttachResult, error) {
	created, err := cli.ExecCreate(ctx, containerID, client.ExecCreateOptions{
		TTY:          true,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Cmd:          []string{shell},
		ConsoleSize:  size,
	})
	if err != nil {
		return client.ExecCreateResult{}, client.ExecAttachResult{}, fmt.Errorf("exec create: %w", err)
	}

	attached, err := cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: true})
	if err != nil {
		return client.ExecCreateResult{}, client.ExecAttachResult{}, fmt.Errorf("exec attach: %w", err)
	}
	return created, attached, nil
}
