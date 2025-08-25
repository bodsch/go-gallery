// Package htpasswd implementiert Basic-File-Auth mit bcrypt.
//
// Lädt eine htpasswd-Datei (Apache-Format, bcrypt empfohlen) und vergleicht Passwörter.
// Kein Gruppenbegriff; Gruppenliste ist immer leer.
// Optionales Whitelisting steuert Zugriff über Album-Konfiguration (allow_users).
package htpasswd
