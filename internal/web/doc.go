// Package web enthält den HTTP-Stack der Galerie.
//
// Hauptkomponenten:
//   - Server        : zentraler Handler (Index, Album, Login, Logout, Files, Thumbs, Health, Ready, Debug)
//   - Templates     : layout.html, index.html, album.html, album_items.html, login.html
//   - Sessions      : HMAC-signiertes Cookie mit Ablauf/Idle/Renew-Optionen
//   - CSRF          : Double-Submit-Cookie im Login-Formular
//   - Auth          : beliebiger Authenticator (NoAuth, htpasswd, LDAP oder MultiAuth)
//   - Security      : Middleware für Security-Header (CSP, nosniff, frame-ancestors, …)
//   - Rate-Limit    : einfacher Backoff pro IP+User im Login
//   - Metrics       : Counter/Gauges für Requests, Login-Ergebnisse, Sichtbare Alben
//   - Lazy-Loading  : ?fragment=1 liefert nur Item-HTML + X-Next-URL
//
// Sichtbarkeitsregeln pro Album:
//   Public=true → sichtbar für alle
//   sonst: require_login || require_groups || allow_users → nur mit Session/Passender Gruppe/Whitelist
//
// Pagination:
//   GET /album/<key>?page=N&per=P   mit Serverseitigem Vorbereiten der Thumbs (Schedule)
package web
