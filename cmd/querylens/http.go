package main

import (
	"net/http"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Quinos2003/querylens/internal/adapters/inbound/httpguard"
	"github.com/Quinos2003/querylens/internal/config"
)

const maxBodyBytes = 1 << 20

// newHTTPServer mounts the MCP endpoint at /mcp and an unauthenticated /healthz.
// config.Load guarantees keys are set whenever the address is reachable from outside the host.
func newHTTPServer(cfg config.Config, server *sdk.Server) *http.Server {
	var mcpHandler http.Handler = sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	if keys := httpguard.NewKeys(cfg.APIKeys); !keys.Empty() {
		perKey := httpguard.NewLimiter(cfg.RateLimitPerMin, cfg.RateLimitBurst)
		perIP := httpguard.NewLimiter(cfg.RateLimitPerMin, cfg.RateLimitBurst)
		mcpHandler = httpguard.RateLimit(perKey, func(r *http.Request) string { return httpguard.KeyID(r.Context()) }, mcpHandler)
		mcpHandler = httpguard.RequireKey(keys, mcpHandler)
		// Limiting by IP before the key check also slows down key guessing.
		mcpHandler = httpguard.RateLimit(perIP, func(r *http.Request) string { return httpguard.RateKey(httpguard.ClientIP(r, proxyTrust(cfg))) }, mcpHandler)
	}
	mux := http.NewServeMux()
	mux.Handle("/mcp", httpguard.LimitBody(maxBodyBytes, mcpHandler))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Generation on a slow local model can take over a minute.
		WriteTimeout: 3 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}
}

func proxyTrust(cfg config.Config) httpguard.ProxyTrust {
	return httpguard.ProxyTrust{Enabled: cfg.TrustProxy, Header: cfg.ClientIPHeader, Hops: cfg.TrustedHops}
}
