//go:build unix

package docker

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/moby/moby/client"
	"golang.org/x/term"
)

func watchResize(ctx context.Context, cli ManagementClient, execID string, stdin *os.File) func() {
	if stdin == nil {
		return func() {}
	}
	fd := int(stdin.Fd())
	if !term.IsTerminal(fd) {
		return func() {}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGWINCH)

	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-sigCh:
				w, h, err := term.GetSize(fd)
				if err == nil && w > 0 && h > 0 {
					rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
					_, _ = cli.ExecResize(rCtx, execID, client.ExecResizeOptions{
						Width:  uint(w),
						Height: uint(h),
					})
					cancel()
				}
			}
		}
	}()

	return func() {
		signal.Stop(sigCh)
		close(done)
	}
}
