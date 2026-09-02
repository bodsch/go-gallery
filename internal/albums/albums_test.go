package albums

import (
	"reflect"
	"testing"

	"bodsch.me/gallery/internal/config"
)

// TestCanAccessMatrix pins the five rules the doc comment above CanAccess
// numbers, because this function is the whole authorisation decision: it is what
// stands between an anonymous request and somebody's photographs.
//
// Until now it had no test at all, and — worse — no caller: internal/web held a
// second copy of the same rule and used that one. The documented version was
// read by people and run by nothing.
func TestCanAccessMatrix(t *testing.T) {
	tests := []struct {
		name   string
		user   string
		groups []string
		album  Album
		want   bool
	}{
		// Rule 1: no restriction at all → Public alone decides.
		{
			name:  "public album, no restrictions, anonymous",
			album: Album{Public: true},
			want:  true,
		},
		{
			// A non-public album with no rule whatsoever stays shut. Defaulting
			// to open here would publish every album whose config forgot a flag.
			name:  "private album with no rules is closed even to a logged-in user",
			user:  "alice",
			album: Album{Public: false},
			want:  false,
		},

		// Rule 2: any restriction present → a login is required, and this is
		// the part the doc calls out: public: true does not grant entry.
		{
			name:  "public album with require_login, anonymous",
			album: Album{Public: true, RequireLogin: true},
			want:  false,
		},
		{
			name:  "public album with require_login, logged in",
			user:  "alice",
			album: Album{Public: true, RequireLogin: true},
			want:  true,
		},
		{
			name:  "public album with allow_users, anonymous",
			album: Album{Public: true, AllowUsers: []string{"alice"}},
			want:  false,
		},
		{
			name:  "public album with require_groups, anonymous",
			album: Album{Public: true, RequireGroups: []string{"family"}},
			want:  false,
		},

		// Rule 3: allow_users takes precedence over require_groups.
		{
			name:   "in allow_users, without the required group",
			user:   "alice",
			groups: nil,
			album:  Album{AllowUsers: []string{"alice"}, RequireGroups: []string{"family"}},
			want:   true,
		},
		{
			// The trap the precedence creates: a member of the required group is
			// refused when a whitelist exists and does not name them. It is
			// documented, so it is pinned here rather than changed.
			name:   "in the required group, but a whitelist exists without them",
			user:   "bob",
			groups: []string{"family"},
			album:  Album{AllowUsers: []string{"alice"}, RequireGroups: []string{"family"}},
			want:   false,
		},

		// Rule 4: group intersection.
		{
			name:   "one matching group out of several",
			user:   "bob",
			groups: []string{"staff", "family"},
			album:  Album{RequireGroups: []string{"family", "friends"}},
			want:   true,
		},
		{
			name:   "no matching group",
			user:   "bob",
			groups: []string{"staff"},
			album:  Album{RequireGroups: []string{"family"}},
			want:   false,
		},
		{
			name:   "required groups but the user has none",
			user:   "bob",
			groups: nil,
			album:  Album{RequireGroups: []string{"family"}},
			want:   false,
		},

		// Rule 5: require_login alone.
		{
			name:  "require_login only, any user",
			user:  "anyone",
			album: Album{RequireLogin: true},
			want:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanAccess(tc.user, tc.groups, tc.album); got != tc.want {
				t.Errorf("CanAccess(%q, %v, %+v) = %v, want %v",
					tc.user, tc.groups, tc.album, got, tc.want)
			}
		})
	}
}

// TestCanAccessComparesNamesCaseInsensitively is the promise on the helper
// functions ("Hilfsfunktionen (case-insensitive)"), and the one the running code
// did not keep.
//
// LDAP is where it shows: a directory returns group names in whatever case it
// stores them, so "require_groups: [admins]" against a group called "Admins"
// found no intersection under an exact comparison. Access was refused to a user
// who was in the group, with a configuration that matched the documentation.
//
// The direction matters: this widens what matches. Two accounts differing only
// in case — "alice" and "Alice" in the same htpasswd file — are now the same
// principal to an album's whitelist. That is a configuration to avoid anyway,
// and it is the trade the documented rule already made.
func TestCanAccessComparesNamesCaseInsensitively(t *testing.T) {
	t.Run("allow_users", func(t *testing.T) {
		album := Album{AllowUsers: []string{"Alice"}}
		if !CanAccess("alice", nil, album) {
			t.Error(`CanAccess("alice") = false for allow_users ["Alice"]`)
		}
		if !CanAccess("ALICE", nil, album) {
			t.Error(`CanAccess("ALICE") = false for allow_users ["Alice"]`)
		}
	})

	t.Run("require_groups", func(t *testing.T) {
		album := Album{RequireGroups: []string{"admins"}}
		if !CanAccess("bob", []string{"Admins"}, album) {
			t.Error(`CanAccess with group "Admins" = false for require_groups ["admins"]`)
		}
	})

	// Case-insensitive must not become "matches anything": a different name is
	// still a different name.
	t.Run("a different name is still refused", func(t *testing.T) {
		if CanAccess("alicia", nil, Album{AllowUsers: []string{"Alice"}}) {
			t.Error(`CanAccess("alicia") = true for allow_users ["Alice"]`)
		}
		if CanAccess("bob", []string{"users"}, Album{RequireGroups: []string{"admins"}}) {
			t.Error(`CanAccess with group "users" = true for require_groups ["admins"]`)
		}
	})
}

// TestCanListShowsPublicAlbumsItWillNotOpen is the distinction the two functions
// exist to make: a public album with require_login appears in the overview and
// still asks for a login when opened. Collapsing the two would either hide the
// album from everyone or let anyone in.
func TestCanListShowsPublicAlbumsItWillNotOpen(t *testing.T) {
	gated := Album{Public: true, RequireLogin: true}

	if !CanList("", nil, gated) {
		t.Error("CanList = false for a public album; it would vanish from the overview")
	}
	if CanAccess("", nil, gated) {
		t.Error("CanAccess = true for a gated album; anonymous visitors would get in")
	}
}

// A private album is listed only to someone who could open it, or the overview
// would leak the names of albums the visitor cannot see.
func TestCanListHidesPrivateAlbums(t *testing.T) {
	private := Album{Public: false, AllowUsers: []string{"alice"}}

	if CanList("", nil, private) {
		t.Error("CanList = true for an anonymous visitor; the album name would leak")
	}
	if CanList("bob", nil, private) {
		t.Error("CanList = true for a user not on the whitelist")
	}
	if !CanList("alice", nil, private) {
		t.Error("CanList = false for the user the album is for")
	}
}

// TestRepoAllReturnsACopy: All hands out the shared slice's contents, and a
// caller that sorts or filters the result in place would otherwise reorder the
// repository for every later request.
func TestRepoAllReturnsACopy(t *testing.T) {
	repo := NewRepo([]Album{
		{Key: "b", Name: "Beta"},
		{Key: "a", Name: "alpha"},
	})

	first := repo.All()
	if len(first) != 2 {
		t.Fatalf("All() returned %d albums, want 2", len(first))
	}
	first[0] = Album{Key: "clobbered", Name: "clobbered"}

	second := repo.All()
	if second[0].Key == "clobbered" {
		t.Error("All() handed out the repository's own slice; one caller's edit is visible to the next")
	}
}

// Sorting is case-insensitive by name, so an album called "alpha" is not filed
// after "Beta" just because of its capital letter.
func TestRepoSortsByNameCaseInsensitively(t *testing.T) {
	repo := NewRepo([]Album{
		{Key: "b", Name: "Beta"},
		{Key: "a", Name: "alpha"},
		{Key: "c", Name: "Gamma"},
	})

	var got []string
	for _, a := range repo.All() {
		got = append(got, a.Name)
	}
	want := []string{"alpha", "Beta", "Gamma"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("All() order = %v, want %v", got, want)
	}
}

func TestRepoGet(t *testing.T) {
	repo := NewRepo([]Album{{Key: "holiday", Name: "Holiday"}})

	if a, ok := repo.Get("holiday"); !ok || a.Name != "Holiday" {
		t.Errorf("Get(holiday) = %+v, %v", a, ok)
	}
	// Keys come from the URL path, so a miss has to be a clean miss rather than
	// a zero album that later code treats as real.
	if a, ok := repo.Get("does-not-exist"); ok {
		t.Errorf("Get(does-not-exist) = %+v, true", a)
	}
	if _, ok := repo.Get(""); ok {
		t.Error("Get(empty key) = true")
	}
}

// Album is config.Album; if that alias ever breaks, every caller silently starts
// converting between two types.
func TestAlbumIsConfigAlbum(t *testing.T) {
	var a Album = config.Album{Key: "k"}
	if a.Key != "k" {
		t.Error("Album is no longer an alias for config.Album")
	}
}
