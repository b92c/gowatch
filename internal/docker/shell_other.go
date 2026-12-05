//go:build !unix

package docker

import (
	"context"
	"os"
)

func watchResize(_ context.Context, _ ManagementClient, _ string, _ *os.File) func() {
	return func() {}
}
