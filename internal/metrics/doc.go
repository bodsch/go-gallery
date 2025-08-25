// Package metrics bündelt Prometheus-Metriken.
//
// Init() registriert alle Collector. Handler() liefert den /metrics-Handler.
// WrapHTTP(h) zählt HTTP-Requests (method,path,status).
//
// Weitere Setter/Counter:
//   - SetVisibleAlbums, SetActiveSessions
//   - Thumbs: ThumbsCacheHits, ThumbBuilds(result), ThumbsBuilding
//   - Cache : SetCacheInfoDir, SetCacheFiles, SetCacheSizeBytes, CacheEvictions(reason), JanitorRuns
//   - Auth  : RecordAuthBackend(backend,result), RecordLogin(result)
package metrics
