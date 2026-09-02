package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"bodsch.me/gallery/internal/albums"
	"bodsch.me/gallery/internal/auth/htpasswd"
	"bodsch.me/gallery/internal/auth/ldapauth"
	"bodsch.me/gallery/internal/config"
	"bodsch.me/gallery/internal/logx"
	"bodsch.me/gallery/internal/metrics"
	"bodsch.me/gallery/internal/thumbs"
	"bodsch.me/gallery/internal/web"
)

// via -ldflags "-X main.version=1.2.3 -X main.commit=$(git rev-parse --short HEAD) -X main.date=$(date -u +%FT%TZ)"
var (
	version = "dev"
	commit  = ""
	date    = ""
)

var (
	flConfig      = flag.String("config", "config.yaml", "Pfad zur YAML-Konfiguration")
	flVersion     = flag.Bool("version", false, "Programmversion ausgeben und beenden")
	flHelp        = flag.Bool("help", false, "Kurzhilfe anzeigen und beenden")
	flConfigDump  = flag.Bool("config-dump", false, "Beispiel-Konfig auf stdout ausgeben und beenden")
	flConfigCheck = flag.Bool("config-check", false, "Konfiguration laden und validieren, dann beenden (Exit 0 = ok)")
	// vorhandenes -config Flag unverändert weiter nutzen
)

func usage() {
	fmt.Fprintf(os.Stdout, `gallery

Usage:
  gallery -config config.yaml
  gallery -config config.yaml -config-check
  gallery -version
  gallery -config-dump
  gallery -help

Flags:
  -config         Pfad zur YAML-Konfiguration (default "config.yaml")
  -config-check   Konfiguration laden und validieren, dann beenden (Exit 0 = ok)
  -version        Version ausgeben und beenden
  -config-dump    vollständige Beispiel-Konfiguration auf stdout
  -help           Kurzhilfe anzeigen
`)
}

// loadAndValidate reads the configuration from path and validates it. It is the
// single entry point shared by normal startup, the -config-check mode and the
// SIGHUP reload handler so all three enforce identical rules.
//
// Parameters:
//   - path: filesystem path to the YAML configuration.
//
// Returns the loaded configuration and a non-nil error if reading or validation
// fails. Validation errors are wrapped with a "validate:" prefix.
func loadAndValidate(path string) (config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("validate: %w", err)
	}
	return cfg, nil
}

func main() {
	flag.Usage = usage
	flag.Parse()

	// --help
	if *flHelp {
		usage()
		os.Exit(0)
	}

	// --version
	if *flVersion {
		v := version
		if commit != "" {
			v += " (" + commit + ")"
		}
		if date != "" {
			v += " " + date
		}
		fmt.Fprintln(os.Stdout, v)
		os.Exit(0)
	}

	// --config-dump
	if *flConfigDump {
		fmt.Fprintln(os.Stdout, config.DefaultConfigYAML())
		os.Exit(0)
	}

	// --config-check: nur laden und validieren, keinen Server starten.
	// Exit 0 = gültig, Exit 1 = ungültig/nicht lesbar. Nützlich für CI und
	// als Vorabprüfung vor einem SIGHUP-Reload.
	if *flConfigCheck {
		if _, err := loadAndValidate(*flConfig); err != nil {
			fmt.Fprintf(os.Stderr, "config check failed (%s): %v\n", *flConfig, err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stdout, "config OK: %s\n", *flConfig)
		os.Exit(0)
	}

	cfg, err := loadAndValidate(*flConfig)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	logx.Init(logx.Config{
		Level:      cfg.Server.LogLevel,
		Format:     cfg.Server.LogFormat,
		TimeLayout: time.RFC3339,
	})
	logMain := logx.Module("main")
	logMain.Debugf("cfg thumbs: dir=%q ttl=%q max=%q every=%q",
		cfg.Thumbs.Cache.Dir, cfg.Thumbs.Cache.TTL, cfg.Thumbs.Cache.MaxSize, cfg.Thumbs.JanitorInterval)

	metrics.Init()
	if cfg.Server.MetricsAddr != "" {
		go func(addr string) {
			mux := http.NewServeMux()
			mux.Handle("/metrics", metrics.Handler())
			logMain.Debugf("metrics serving addr=%s", addr)

			if err := http.ListenAndServe(addr, mux); err != nil {
				logMain.Errorf("metrics server error: %v", err)
			}
		}(cfg.Server.MetricsAddr)
	}

	albumRepo := albums.NewRepo(cfg.Albums)

	cacheDir := cfg.ResolveThumbCacheDir()
	thumbSvc := thumbs.New(cfg.Server.Root, cacheDir, 360, 360)
	ttl, maxB, every := cfg.ThumbTTL(), cfg.ThumbMaxBytes(), cfg.ThumbJanitorEvery()
	thumbSvc.EnableJanitor(ttl, maxB, every)

	// --- Auth-Auswahl: HTpasswd zuerst, dann LDAP; alles „named“ für Logging
	var auths []web.Authenticator
	if cfg.Authentication.HTPasswd.Path != "" {
		ha, err := htpasswd.New(cfg.Authentication.HTPasswd)
		if err != nil {
			logMain.Errorf("htpasswd init: %v", err)
		} else {
			auths = append(auths, web.Named("htpasswd", ha))
			logMain.Debugf("htpasswd enabled path=%s", cfg.Authentication.HTPasswd.Path)
		}
	}
	if cfg.Authentication.LDAP.Addr != "" && cfg.Authentication.LDAP.UserDNTemplate != "" {
		if cfg.Authentication.LDAP.InsecureSkipVerify {
			logMain.Warnf("ldap: insecure_skip_verify enabled — TLS certificates are NOT verified (MITM risk)")
		}
		if strings.HasPrefix(strings.ToLower(cfg.Authentication.LDAP.Addr), "ldap://") && !cfg.Authentication.LDAP.StartTLS {
			logMain.Warnf("ldap: plaintext ldap:// without start_tls — credentials are sent unencrypted")
		}
		la := ldapauth.New(cfg.Authentication.LDAP)
		la.SetDebug(strings.EqualFold(cfg.Server.LogLevel, "debug"))
		auths = append(auths, web.Named("ldap", la))
	}

	var authenticator web.Authenticator
	switch len(auths) {
	case 0:
		authenticator = web.NoAuth{}
	case 1:
		authenticator = auths[0]
	default:
		authenticator = web.NewMultiAuth(auths...)
	}

	// --- Webserver
	handler := web.NewServer(cfg, authenticator, albumRepo, thumbSvc)
	handler = metrics.WrapHTTP(handler)

	srv := &http.Server{
		Addr:              cfg.Server.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// SIGHUP Reload
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGHUP)
		for range ch {
			newCfg, err := loadAndValidate(*flConfig)
			if err != nil {
				logMain.Errorf("reload: %v", err)
				continue
			}
			web.ApplyRuntimeConfig(newCfg)
			web.ReplaceAlbums(albums.NewRepo(newCfg.Albums))
			// Named rather than "applied": the auth providers are built once in
			// this function and are not among what a reload rebuilds. An
			// operator who removes a user from the htpasswd file and sends
			// SIGHUP reads "applied" and believes the access is gone; it is not,
			// until the process restarts.
			logMain.Infof("reload: applied config and albums (auth providers need a restart)")
		}
	}()

	// Prewarm
	if cfg.Thumbs.Prewarm.Enabled {
		var dirs []string
		for _, a := range cfg.Albums {
			dirs = append(dirs, filepath.Join(cfg.Server.Root, a.Dir))
		}
		thumbSvc.PrewarmDirs(dirs, cfg.Thumbs.Prewarm.PerAlbum, cfg.Thumbs.Prewarm.Total, cfg.Thumbs.Prewarm.Recursive, cfg.PrewarmDelay())
	}

	logMain.Infof("gallery serving root=%s cache=%s addr=%s", cfg.Server.Root, cacheDir, cfg.Server.Addr)
	log.Fatal(srv.ListenAndServe())
}
