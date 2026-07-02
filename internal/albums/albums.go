package albums

import (
	"sort"
	"strings"

	"bodsch.me/gallery/internal/config"
)

type Album = config.Album

type Repo interface {
	All() []Album
	Get(key string) (Album, bool)
}

type memoryRepo struct {
	byKey map[string]Album
	all   []Album
}

func NewRepo(albums []Album) Repo {
	m := &memoryRepo{byKey: map[string]Album{}}
	m.all = make([]Album, len(albums))
	copy(m.all, albums)
	for _, a := range albums {
		m.byKey[a.Key] = a
	}
	sort.Slice(m.all, func(i, j int) bool {
		return strings.ToLower(m.all[i].Name) < strings.ToLower(m.all[j].Name)
	})
	return m
}

func (m *memoryRepo) All() []Album { return append([]Album(nil), m.all...) }

func (m *memoryRepo) Get(key string) (Album, bool) {
	a, ok := m.byKey[key]
	return a, ok
}

// CanAccess entscheidet, ob ein Nutzer das Album ÖFFNEN darf.
//
// Wichtig: Public steuert NUR die Sichtbarkeit in der Übersicht (siehe CanList),
// nicht den Zutritt. Sobald require_login, allow_users oder require_groups
// gesetzt sind, ist ein passender Login erforderlich – auch bei public: true.
//
// Regeln:
// 1) keine Beschränkung → nur wenn Public
// 2) kein Nutzer → false
// 3) allow_users enthält Nutzer → true (Vorrang)
// 4) require_groups ∩ userGroups ≠ ∅ → true
// 5) nur require_login → true
func CanAccess(user string, userGroups []string, a Album) bool {
	restricted := a.RequireLogin || len(a.AllowUsers) > 0 || len(a.RequireGroups) > 0
	if !restricted {
		return a.Public
	}
	if user == "" {
		return false
	}
	if len(a.AllowUsers) > 0 {
		return containsCI(a.AllowUsers, user)
	}
	if len(a.RequireGroups) > 0 {
		return anyCI(userGroups, a.RequireGroups)
	}
	return true
}

// CanList entscheidet, ob das Album in der Übersicht erscheint: öffentliche
// Alben immer, private nur bei Zugriffsrecht.
func CanList(user string, userGroups []string, a Album) bool {
	if a.Public {
		return true
	}
	return CanAccess(user, userGroups, a)
}

// Hilfsfunktionen (case-insensitive)
func containsCI(xs []string, s string) bool {
	ls := strings.ToLower(s)
	for _, x := range xs {
		if strings.ToLower(x) == ls {
			return true
		}
	}
	return false
}

func anyCI(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(a))
	for _, x := range a {
		set[strings.ToLower(x)] = struct{}{}
	}
	for _, y := range b {
		if _, ok := set[strings.ToLower(y)]; ok {
			return true
		}
	}
	return false
}
