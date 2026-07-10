// Package main baut das Binary `gallery`.
//
// Startet den HTTP-Server, optionalen /metrics-Server, lädt YAML-Konfiguration,
// richtet Auth-Backends (htpasswd, LDAP), Thumb-Service (Cache, Janitor, Prewarm)
// und den Web-Handler ein. SIGHUP triggert Reload (Albums + Runtime-Config).
//
// Flags:
//
//	-config string   Pfad zur YAML-Konfiguration (default "config.yaml")
//	-config-check    Konfiguration laden und validieren, dann beenden (Exit 0 = ok)
//	-config-dump     vollständige Beispiel-Konfiguration auf stdout ausgeben
//	-version         Programmversion ausgeben und beenden
//	-help            Kurzhilfe anzeigen und beenden
package main
