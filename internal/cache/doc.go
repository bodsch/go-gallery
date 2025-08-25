// Package cache kapselt den Dateicache für Thumbnails.
//
// Verantwortlich für:
//   - Verzeichnis-Info/Statistiken (Dateien, Größe) → Metrics
//   - TTL-Expiry sowie LRU-ähnliche Bereinigung (Heuristik über mtime/size)
//   - Janitor-Loop in konfigurierbaren Intervallen
//
// Der eigentliche Thumbnail-Build liegt in package thumbs. Dieses Paket
// konzentriert die Dateisystem-Operationen und Metriken rund um den Cache.
package cache
