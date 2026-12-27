// Command co-atc receives aircraft and air traffic control radio with
// directly attached SDRs and serves it to the local network.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yegors/co-atc/internal/radio"
	"github.com/yegors/co-atc/internal/server"
	"github.com/yegors/co-atc/internal/store"
	"github.com/yegors/co-atc/web"
)

func main() {
	listen := flag.String("listen", ":8000", "address to serve on")
	data := flag.String("data", "data", "directory for the database")
	debug := flag.Bool("debug", false, "log more")
	flag.Parse()
	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	if err := run(*listen, *data, log); err != nil {
		log.Error("co-atc stopped", "error", err)
		os.Exit(1)
	}
}

func run(listen, data string, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(data, 0o755); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(data, "co-atc.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	// Bind first: a second copy must fail before it touches a radio.
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	m := radio.NewManager(st, log)
	srv := &http.Server{Handler: server.New(m, web.Files, log), ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	if err := m.Start(ctx); err != nil {
		return err
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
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
	m.Wait() // radios are switched off cleanly
	return err
}
