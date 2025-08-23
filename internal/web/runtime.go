package web

import (
	"example.com/gallery/internal/albums"
	"example.com/gallery/internal/config"
)

// Instance liefert die aktuell laufende Server-Instanz.
// Kann nil sein, wenn NewServer noch nicht aufgerufen wurde.
func Instance() *Server { return instance }

// ApplyRuntimeConfig setzt leichte Felder zur Laufzeit.
// Aufrufbar aus main beim SIGHUP.
func ApplyRuntimeConfig(cfg config.Config) {
	s := instance
	if s == nil {
		return
	}
	// Titel live
	s.cfg.Server.Title = cfg.Server.Title

	// Per-Page Default live (Bounds check)
	if cfg.Server.PerPage > 0 && cfg.Server.PerPage <= 200 {
		s.cfg.Server.PerPage = cfg.Server.PerPage
	}

	// Weitere leichte Felder können hier ergänzt werden.
}

// ReplaceAlbums tauscht das Album-Repo atomar aus.
func ReplaceAlbums(repo albums.Repo) {
	s := instance
	if s == nil {
		return
	}
	s.alb = repo
}
