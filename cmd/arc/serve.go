package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Yalton/arc/internal/mcp"
	"github.com/Yalton/arc/internal/server"
)

func runServe(out *output, args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(out.stderr)
	listen := fs.String("listen", "127.0.0.1:8742", "address to listen on (e.g. 127.0.0.1:8742 or 0.0.0.0:8910)")
	dbPath := fs.String("db", defaultDBPath(), "SQLite database path")
	token := fs.String("token", "", "legacy bearer token (treated as admin token if --admin-token unset) (default from ARC_SERVER_TOKEN)")
	adminToken := fs.String("admin-token", "", "admin bearer token for rule toggles, thresholds, baselines, and approvals (default from ARC_ADMIN_TOKEN)")
	agentToken := fs.String("agent-token", "", "read/report-only agent bearer token (403 on mutations) (default from ARC_AGENT_TOKEN)")
	signingSecret := fs.String("signing-secret", "", "HMAC-SHA256 signing secret for exported policy bundles (default from ARC_SIGNING_SECRET)")
	stdio := fs.Bool("stdio", false, "run MCP server over stdio instead of HTTP")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	// Secrets are read after parsing, never as flag defaults, so --help
	// cannot print them (arc-bfn).
	for _, s := range []struct {
		val *string
		env string
	}{{token, "ARC_SERVER_TOKEN"}, {adminToken, "ARC_ADMIN_TOKEN"}, {agentToken, "ARC_AGENT_TOKEN"}, {signingSecret, "ARC_SIGNING_SECRET"}} {
		if *s.val == "" {
			*s.val = os.Getenv(s.env)
		}
	}

	store, err := server.OpenStore(*dbPath)
	if err != nil {
		return out.fail(exitUsage, "serve: "+err.Error())
	}
	defer store.Close()

	mcpHandler := mcp.NewHandler(store, arcVersion())
	if *stdio {
		if err := mcpHandler.ServeStdio(os.Stdin, out.stdout); err != nil {
			return out.fail(exitUsage, "serve --stdio: "+err.Error())
		}
		return exitOK
	}

	srv := server.New(server.Config{
		Store:         store,
		MCPHandler:    mcpHandler,
		Token:         *token,
		AdminToken:    *adminToken,
		AgentToken:    *agentToken,
		SigningSecret: *signingSecret,
		Version:       arcVersion(),
	})

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	fmt.Fprintf(out.stderr, "arc serve listening on http://%s (db: %s, mcp: /mcp)\n", *listen, *dbPath)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return out.fail(exitUsage, "serve: "+err.Error())
	}
	return exitOK
}

func defaultDBPath() string {
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "arc", "arc.db")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "share", "arc", "arc.db")
	}
	return filepath.Join(".arch", "arc.db")
}
