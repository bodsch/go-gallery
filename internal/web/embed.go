package web

import (
	"embed"
	"io/fs"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static/*
var staticFS embed.FS

// StaticFS zeigt direkt auf das Verzeichnis "static/" im Embedded-FS.
var StaticFS fs.FS

func init() {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	StaticFS = sub
}
