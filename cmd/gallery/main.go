package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"example.com/gallery/internal/albums"
	"example.com/gallery/internal/auth/ldapauth"
	"example.com/gallery/internal/config"
	"example.com/gallery/internal/logx"
	"example.com/gallery/internal/metrics"
	"example.com/gallery/internal/thumbs"
	"example.com/gallery/internal/web"
)

func main() {
	cfgPath := flag.String("config", "config.yaml", "path to config file")
	flag.Parse()

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		log.Fatalf("config validate: %v", err)
	}

	logx.Init(logx.Config{
		Level:      cfg.Server.LogLevel,
		Format:     cfg.Server.LogFormat,
		TimeLayout: time.RFC3339,
	})

	metrics.Init()
	if cfg.Server.MetricsAddr != "" {
		go func(addr string) {
			mux := http.NewServeMux()
			mux.Handle("/metrics", metrics.Handler())
			log.Printf("metrics serving addr=%s", addr)
			if err := http.ListenAndServe(addr, mux); err != nil {
				log.Printf("metrics server error: %v", err)
			}
		}(cfg.Server.MetricsAddr)
	}

	albumRepo := albums.NewRepo(cfg.Albums)

	cacheDir := cfg.ResolveThumbCacheDir()
	thumbSvc := thumbs.New(cfg.Server.Root, cacheDir, 360, 360)

	ttl := cfg.ThumbTTL()
	maxB := cfg.ThumbMaxBytes()
	every := cfg.ThumbJanitorEvery()

	if ttl > 0 || maxB > 0 {
		thumbSvc.EnableJanitor(ttl, maxB, every)
	}

	var authenticator web.Authenticator
	if cfg.LDAP.Addr != "" && cfg.LDAP.UserDNTemplate != "" {
		la := ldapauth.New(cfg.LDAP)
		la.SetDebug(strings.EqualFold(cfg.Server.LogLevel, "debug"))
		authenticator = la
	} else {
		authenticator = web.NoAuth{}
	}

	handler := web.NewServer(cfg, authenticator, albumRepo, thumbSvc)
	handler = metrics.WrapHTTP(handler)

	srv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// SIGHUP → Config neu laden und anwenden
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGHUP)
		for range ch {
			newCfg, err := config.Load(*cfgPath)
			if err != nil {
				log.Printf("reload: read: %v", err)
				continue
			}
			if err := newCfg.Validate(); err != nil {
				log.Printf("reload: validate: %v", err)
				continue
			}

			// Runtime anwenden
			web.ApplyRuntimeConfig(newCfg)
			// Alben ersetzen
			web.ReplaceAlbums(albums.NewRepo(newCfg.Albums))

			log.Printf("reload: applied")
		}
	}()

	log.Printf("gallery serving root=%s addr=%s", cfg.Server.Root, cfg.Server.Addr)
	log.Fatal(srv.ListenAndServe())
}
