// Package albums verwaltet die Album-Liste aus der Config.
//
// Typen/Funktionen:
//   - type Album          : Metadaten + Zugriffskontrollfelder
//   - NewRepo(list)       : einfacher In-Memory-Store
//   - (Repo) All(), Get(key)
//
// Zugriff wird im Web-Layer über Felder des Album geprüft:
//
//	Public | RequireLogin | RequireGroups | AllowUsers.
package albums
