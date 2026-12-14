package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/server"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func main() {
	home, _ := os.UserHomeDir()
	defaultDB := filepath.Join(home, ".clowder-v2", "clowder.db")

	addr := flag.String("addr", "127.0.0.1:3030", "HTTP listen address")
	dataPath := flag.String("data", defaultDB, "SQLite database path")
	flag.Parse()

	st, err := store.Open(*dataPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if n, err := st.MarkInterruptedStreamingMessages(ctx); err != nil {
		log.Printf("warn: mark interrupted messages: %v", err)
	} else if n > 0 {
		log.Printf("recovered %d interrupted streaming message(s) from previous run", n)
	}

	detected := runtime.DetectLocalHarnesses(ctx)
	var installedIDs []string
	for _, h := range detected {
		if h.Installed {
			installedIDs = append(installedIDs, h.ID)
		}
	}
	if err := st.SeedAgentsForAdapters(ctx, installedIDs); err != nil {
		log.Fatalf("seed default agents: %v", err)
	}

	// Ensure current working directory is available as an initial project when projects list is empty.
	if projs, err := st.ListProjects(ctx); err == nil && len(projs) == 0 {
		if wd, err := os.Getwd(); err == nil {
			_, _ = st.EnsureProject(ctx, "", wd)
		}
	}

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg, engine.NewOpenAICompatDecider())
	srv := server.New(st, eng, reg)

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Clowder AI v2 listening on http://%s (db: %s)", *addr, *dataPath)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Println("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	eng.Wait()
}
