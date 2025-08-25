package albums

import (
	"sort"
	"strings"

	"example.com/gallery/internal/config"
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

// Sichtbarkeit/Zugriff einheitlich.
// Regeln:
// 1) Public → true
// 2) Kein Nutzer → false
// 3) allow_users enthält Nutzer → true
// 4) require_groups ∩ userGroups ≠ ∅ → true
// 5) require_login ohne Gruppen → true
// sonst false
func CanSee(user string, userGroups []string, a Album) bool {
	if a.Public {
		return true
	}
	if user == "" {
		return false
	}
	if len(a.AllowUsers) > 0 && containsCI(a.AllowUsers, user) {
		return true
	}
	if len(a.RequireGroups) > 0 && anyCI(userGroups, a.RequireGroups) {
		return true
	}
	if a.RequireLogin && len(a.RequireGroups) == 0 {
		return true
	}
	return false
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
