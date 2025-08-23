package web

import (
	"example.com/gallery/internal/albums"
	"example.com/gallery/internal/config"
)

// Instance liefert die aktuell laufende Server-Instanz.
func Instance() *Server { return instance }

// ApplyRuntimeConfig: leichte Felder live setzen.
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

// ReplaceAlbums: Album-Repo atomar austauschen.
func ReplaceAlbums(repo albums.Repo) {
	s := instance
	if s == nil {
		return
	}
	// passt in unser albumStore, da albums.Repo die gleichen Methoden hat
	s.alb = repo
}
