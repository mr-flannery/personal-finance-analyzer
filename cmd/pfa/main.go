package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pfa/internal/auth"
	"pfa/internal/config"
	"pfa/internal/db"
	"pfa/internal/ingest"
	"pfa/internal/llm"
	"pfa/internal/receipt"
	"pfa/internal/server"
	"pfa/internal/store"
)

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	cfg := config.Load()
	ctx := context.Background()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer pool.Close()

	st := store.New(pool)
	llmClient := llm.New(cfg.OpenRouterAPIKey, cfg.Model)
	ingestSvc := ingest.New(llmClient, st, "Dennis")
	authSvc := auth.New(st, cfg.IsProduction())

	switch cmd {
	case "serve":
		if err := auth.CreateSeedUser(ctx, st, cfg.AdminUsername, cfg.AdminPassword); err != nil {
			log.Fatalf("seed user: %v", err)
		}
		runServe(cfg, st, ingestSvc, authSvc)
	case "ingest":
		runIngest(ctx, cfg, ingestSvc, os.Args[2:])
	default:
		fmt.Printf("usage: pfa [serve|ingest <dir-or-files...>]\n")
		os.Exit(2)
	}
}

func runServe(cfg config.Config, st *store.Store, ingestSvc *ingest.Service, authSvc *auth.Service) {
	srv, err := server.New(st, ingestSvc, authSvc, cfg.ImageDir)
	if err != nil {
		log.Fatalf("server: %v", err)
	}
	addr := ":" + cfg.Port
	log.Printf("listening on http://localhost%s", addr)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func runIngest(ctx context.Context, cfg config.Config, ingestSvc *ingest.Service, args []string) {
	if cfg.OpenRouterAPIKey == "" {
		log.Fatal("OPENROUTER_API_KEY not set")
	}
	paths := collectImages(args, cfg.ImageDir)
	if len(paths) == 0 {
		log.Fatal("no images found to ingest")
	}
	for _, p := range paths {
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		id, r, err := ingestSvc.IngestImage(c, p)
		cancel()
		if err != nil {
			var dup ingest.ErrDuplicate
			if errors.As(err, &dup) {
				log.Printf("DUPLICATE %s -> #%d (skipped)", p, dup.ExistingID)
				continue
			}
			log.Printf("FAIL %s: %v", p, err)
			continue
		}
		sum := receipt.ItemsSumCents(r)
		status := "ok"
		if !receipt.Reconciles(r, 1) {
			status = fmt.Sprintf("MISMATCH (items=%d total=%d)", sum, r.TotalCents)
		}
		log.Printf("#%d %-22s items=%d total=%d %s", id, r.Store, len(r.Items), r.TotalCents, status)
	}
}

func collectImages(args []string, defaultDir string) []string {
	if len(args) == 0 {
		args = []string{defaultDir}
	}
	var out []string
	for _, a := range args {
		info, err := os.Stat(a)
		if err != nil {
			log.Printf("skip %s: %v", a, err)
			continue
		}
		if info.IsDir() {
			entries, _ := os.ReadDir(a)
			for _, e := range entries {
				if isImage(e.Name()) {
					out = append(out, filepath.Join(a, e.Name()))
				}
			}
		} else if isImage(a) {
			out = append(out, a)
		}
	}
	return out
}

func isImage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".heic":
		return true
	}
	return false
}
