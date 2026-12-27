package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/pprof"
	"strconv"
	"time"
)

// serve runs handler on addr and the profiling endpoints on a loopback port
// until ctx is done. Port 0 picks a free one; the chosen addresses go to out.
func serve(ctx context.Context, out io.Writer, addr string, debugPort int, handler http.Handler) error {
	var config net.ListenConfig
	public, err := config.Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	debug, err := config.Listen(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(debugPort)))
	if err != nil {
		return errors.Join(err, public.Close())
	}

	publicServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	// No write timeout: a CPU profile takes as long as the caller asks for.
	debugServer := &http.Server{Handler: debugHandler(), ReadHeaderTimeout: 5 * time.Second}

	failed := make(chan error, 2)
	go func() { failed <- publicServer.Serve(public) }()
	go func() { failed <- debugServer.Serve(debug) }()
	if _, err := fmt.Fprintf(out, "listening addr=%s debug=%s\n", public.Addr(), debug.Addr()); err != nil {
		return errors.Join(err, publicServer.Close(), debugServer.Close())
	}

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-failed:
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(serveErr, publicServer.Shutdown(stop), debugServer.Shutdown(stop))
}

func debugHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}
