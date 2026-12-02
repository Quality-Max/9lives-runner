//go:build !windows

package goals

import (
	"context"
	"net"
	"path/filepath"

	"github.com/Quality-Max/9lives-runner/internal/reclaim"
)

func listenGoalTransport(ctx context.Context) (net.Listener, string, func(), error) {
	scratch, err := reclaim.New(ctx, reclaim.GoalSocket)
	if err != nil {
		return nil, "", nil, err
	}
	// Unix sockets can have short OS limits; macOS's temp directory is long.
	socket := filepath.Join(scratch.Path, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		scratch.Close()
		return nil, "", nil, err
	}
	return listener, socket, scratch.Close, nil
}
