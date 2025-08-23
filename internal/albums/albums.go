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
	sort.Slice(m.all, func(i, j int) bool { return strings.ToLower(m.all[i].Name) < strings.ToLower(m.all[j].Name) })
	return m
}

func (m *memoryRepo) All() []Album { return append([]Album(nil), m.all...) }

func (m *memoryRepo) Get(key string) (Album, bool) {
	a, ok := m.byKey[key]
	return a, ok
}

// CanSee applies album ACLs.
func CanSee(user string, groups []string, a Album) bool {
	if a.Public {
		return true
	}
	if a.RequireLogin && user != "" {
		return true
	}
	if len(a.RequireGroups) == 0 {
		return user != ""
	}
	for _, need := range a.RequireGroups {
		for _, g := range groups {
			if strings.EqualFold(g, need) {
				return true
			}
		}
	}
	return false
}
