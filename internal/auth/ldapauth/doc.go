// Package ldapauth implementiert LDAP-Authentifizierung.
//
// Ablauf:
//  1. Direkter User-Bind mit user_dn_template (schnellster Pfad).
//  2. Optionaler Service-Bind + User-Search, falls (1) fehlschlägt.
//  3. Optional: Group-Search für Gruppenauflösung (filter_tpl mit %s-Platzhaltern für uid und DN).
//
// Debug-Logging kann per SetDebug(true) aktiviert werden. Metriken erfassen Bind-Ergebnisse.
package ldapauth
