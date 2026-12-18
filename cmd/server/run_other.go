//go:build !windows

package server

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// runServer runs serve until Ctrl+C or SIGTERM.
func runServer(serve func(ctx context.Context, ready func()) error) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, func() {})
}
