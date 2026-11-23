// Command shim emulates the parts of the Prowlarr API that ReadMeABook uses
// and answers them from NZBHydra2. See DESIGN.md.
//
// Usage:
//
//	shim              run the server (configured by environment variables)
//	shim healthcheck  exit 0 if the local server answers /ping (for Docker HEALTHCHECK)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/api"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/config"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/download"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/linkcodec"
	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/server"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "shim:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))

	// One shared client: keeps a couple of idle connections to Hydra, no global
	// timeout (callers pass deadlines through their contexts).
	httpClient := &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		ForceAttemptHTTP2:     true,
	}}

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           newHandler(cfg, httpClient, logger),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	logger.Info("listening", "addr", cfg.Listen, "hydra", cfg.HydraURL.Redacted(), "indexer", cfg.IndexerName)

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// newHandler wires every component into the root handler. The end-to-end
// test uses it with a fake Hydra.
func newHandler(cfg config.Config, httpClient *http.Client, logger *slog.Logger) http.Handler {
	codec := linkcodec.New(linkcodec.DeriveKey(cfg.APIKey), cfg.HydraURL)
	hydraClient := hydra.New(hydra.Options{
		BaseURL:    cfg.HydraURL,
		APIKey:     cfg.HydraAPIKey,
		Indexers:   cfg.HydraIndexers,
		HTTPClient: httpClient,
	})
	apiHandler := api.New(api.Options{
		Hydra:         hydraClient,
		Links:         codec,
		IndexerName:   cfg.IndexerName,
		PublicURL:     cfg.PublicURL,
		SearchTimeout: cfg.SearchTimeout,
		RSSCategories: cfg.RSSCategories,
		Logger:        logger.With("component", "api"),
	})
	downloadHandler := download.New(download.Options{
		Links:       codec,
		HydraAPIKey: cfg.HydraAPIKey,
		HTTPClient:  httpClient,
		Timeout:     cfg.DownloadTimeout,
		Logger:      logger.With("component", "download"),
	})
	return server.New(server.Deps{
		APIKey:   cfg.APIKey,
		API:      apiHandler,
		Download: downloadHandler,
		Logger:   logger.With("component", "http"),
	})
}

// healthcheck asks the local server for /ping. It needs no configuration
// besides SHIM_LISTEN, so it works in a FROM-scratch image without curl.
func healthcheck() int {
	listen := os.Getenv("SHIM_LISTEN")
	if listen == "" {
		listen = config.DefaultListen
	}
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck: bad SHIM_LISTEN:", err)
		return 1
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/ping")
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.StatusCode)
		return 1
	}
	return 0
}
