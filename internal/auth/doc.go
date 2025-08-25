// Package auth definiert gemeinsame Auth-Konzepte.
//
// Interfaces/Typen:
//   - type Authenticator interface { Authenticate(user, pass) (user string, groups []string, err error) }
//   - NoAuth                 : akzeptiert nie, liefert leeren User
//   - Named(backend, impl)   : dekoriert Backend-Name + Metriken
//   - NewMultiAuth(list...)  : probiert mehrere Backends in Reihenfolge; erster "Match" gewinnt
//
// Metriken:
//   - auth_backend_total{backend,result}  // ok|nomatch|error
package auth
