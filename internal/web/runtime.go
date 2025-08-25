// Runtime-Hooks: Zugriff auf Instanz und leichte Live-Updates.
package web

import (
	"example.com/gallery/internal/albums"
	"example.com/gallery/internal/config"
)

// Instance gibt die laufende Serverinstanz zurück (für Reload/Updates).
func Instance() *Server { return instance }

// ApplyRuntimeConfig übernimmt harmlose Serverfelder (Titel, PerPage) live.
func ApplyRuntimeConfig(cfg config.Config) {
	s := instance
	if s == nil {
		return
	}
	s.cfg.Server.Title = cfg.Server.Title
	if cfg.Server.PerPage > 0 && cfg.Server.PerPage <= 200 {
		s.cfg.Server.PerPage = cfg.Server.PerPage
	}
}

// ReplaceAlbums ersetzt das Album-Repository atomar.
func ReplaceAlbums(repo albums.Repo) {
	s := instance
	if s == nil {
		return
	}
	s.alb = repo
}
