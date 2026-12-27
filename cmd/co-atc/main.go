// Command co-atc receives aircraft and air traffic control radio with
// directly attached SDRs and serves it to the local network.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yegors/co-atc/internal/core"
	"github.com/yegors/co-atc/internal/server"
	"github.com/yegors/co-atc/web"
)

func main() {
	listen := flag.String("listen", ":8000", "address to serve on")
	secure := flag.String("listen-tls", ":8443", "address for HTTPS with a self-made certificate, needed for microphones; empty = off")
	data := flag.String("data", "data", "directory for the database")
	debug := flag.Bool("debug", false, "log more")
	flag.Parse()
	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	if err := run(*listen, *secure, *data, log); err != nil {
		log.Error("co-atc stopped", "error", err)
		os.Exit(1)
	}
}

func run(listen, secure, data string, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(data, 0o755); err != nil {
		return err
	}
	// Bind first: a second copy must fail before it touches a radio.
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	app, err := core.Open(data, log)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: server.New(app, web.Files, log), ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	if err := app.Start(ctx); err != nil {
		return err
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	if secure != "" {
		if cert, err := certificate(data); err != nil {
			log.Warn("HTTPS is off", "error", err)
		} else if tl, err := tls.Listen("tcp", secure, &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}}); err != nil {
			log.Warn("HTTPS is off", "error", err)
		} else {
			go func() { _ = srv.Serve(tl) }()
		}
	}
	log.Info("co-atc ready", "listen", listen)

	select {
	case <-ctx.Done():
	case err = <-failed:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	stop()
	end, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(end)
	app.Close() // switches the radios off and saves history
	return err
}
