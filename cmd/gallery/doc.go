// Package main baut das Binary `gallery`.
//
// Startet den HTTP-Server, optionalen /metrics-Server, lädt YAML-Konfiguration,
// richtet Auth-Backends (htpasswd, LDAP), Thumb-Service (Cache, Janitor, Prewarm)
// und den Web-Handler ein. SIGHUP triggert Reload (Albums + Runtime-Config).
//
// Flags:
//
//	-config string   Pfad zur YAML-Konfiguration (default "config.yaml")
package main
