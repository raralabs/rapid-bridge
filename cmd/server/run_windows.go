//go:build windows

package server

import (
	"context"
	"os"
	"os/signal"

	"golang.org/x/sys/windows/svc"
)

// ServiceName is the Windows service name the installer registers.
const ServiceName = "RapidBridge"

// runServer runs serve under the Windows Service Control Manager when started
// as a service, and until Ctrl+C otherwise.
func runServer(serve func(ctx context.Context, ready func()) error) error {
	isService, err := svc.IsWindowsService()
	if err != nil {
		return err
	}
	if !isService {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return serve(ctx, func() {})
	}
	h := &serviceHandler{serve: serve}
	if err := svc.Run(ServiceName, h); err != nil {
		return err
	}
	return h.err
}

type serviceHandler struct {
	serve func(ctx context.Context, ready func()) error
	err   error
}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- h.serve(ctx, func() { close(ready) }) }()

	// Report Running only once the port is open. If the server fails first
	// (e.g. the port is taken), the service never reaches Running, so
	// "net start" and the installer see the failure straight away.
	running := false
	for {
		select {
		case <-ready:
			ready = nil
			running = true
			status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
		case err := <-done:
			// The server stopped on its own. A non-zero exit code lets the
			// service's recovery settings restart it.
			h.err = err
			if err != nil {
				return false, 1
			}
			return false, 0
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				if !running {
					// Still starting: Stop is not accepted yet.
					continue
				}
				status <- svc.Status{State: svc.StopPending}
				cancel()
				h.err = <-done
				return false, 0
			}
		}
	}
}
