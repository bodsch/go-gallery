package htpasswd

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"bodsch.me/gallery/internal/config"
)

// testPassword is the password every entry in these tests uses.
const testPassword = "secret"

// hashFor produces a real bcrypt hash at the cheapest cost bcrypt allows.
//
// Generated rather than pinned as a literal: a hand-written constant is a
// fixture nobody verified, and the first draft of this file had one that did not
// actually match the password it claimed to — every login test passed for the
// wrong reason until the positive case failed.
func hashFor(t *testing.T, password string) string {
	t.Helper()

	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("generating a bcrypt hash: %v", err)
	}
	return string(h)
}

func writeFile(t *testing.T, lines string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "htpasswd")
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func newAuth(t *testing.T, lines string) *Auth {
	t.Helper()

	a, err := New(config.HTPasswd{Path: writeFile(t, lines)})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return a
}

// TestAuthenticate is the whole of this package's job, and it had no test.
//
// Everything below is a wrong answer somebody gets to keep: a correct password
// refused locks out the owner of the gallery, and a wrong one accepted opens it.
func TestAuthenticate(t *testing.T) {
	a := newAuth(t, "alice:"+hashFor(t, testPassword)+"\n")

	t.Run("the right password", func(t *testing.T) {
		user, groups, err := a.Authenticate("alice", testPassword)
		if err != nil {
			t.Fatalf("Authenticate: %v", err)
		}
		if user != "alice" {
			t.Errorf("user = %q, want alice", user)
		}
		// Documented in the package comment: no group concept here.
		if len(groups) != 0 {
			t.Errorf("groups = %v, want none", groups)
		}
	})

	t.Run("the wrong password", func(t *testing.T) {
		user, _, err := a.Authenticate("alice", "wrong")
		if err != nil {
			t.Fatalf("Authenticate: %v", err)
		}
		if user != "" {
			t.Errorf("user = %q for a wrong password, want empty", user)
		}
	})

	// An empty password must not pass. It is what an empty login form sends.
	t.Run("an empty password", func(t *testing.T) {
		if user, _, _ := a.Authenticate("alice", ""); user != "" {
			t.Errorf("user = %q for an empty password", user)
		}
	})

	t.Run("an unknown user", func(t *testing.T) {
		user, _, err := a.Authenticate("nobody", testPassword)
		// Deliberately not an error: MultiAuth has to be able to try the next
		// provider. An error here would stop LDAP from ever being asked.
		if err != nil {
			t.Errorf("Authenticate for an unknown user = %v, want no error so MultiAuth continues", err)
		}
		if user != "" {
			t.Errorf("user = %q, want empty", user)
		}
	})

	// Usernames are compared exactly here, unlike album permissions. Worth
	// pinning: if it ever became case-insensitive, "Alice" and "alice" would
	// share a password.
	t.Run("the username case matters", func(t *testing.T) {
		if user, _, _ := a.Authenticate("Alice", testPassword); user != "" {
			t.Errorf("user = %q for Alice against an entry for alice", user)
		}
	})
}

// TestLoadIndexSkipsWhatItShould: the file is edited by hand, so comments, blank
// lines and half-written entries are normal. A parser that turns one of those
// into a user with an empty hash would create an account nobody set up.
func TestLoadIndexSkipsWhatItShould(t *testing.T) {
	a := newAuth(t, "# a comment\n"+
		"\n"+
		"   \n"+
		"malformed-no-colon\n"+
		":no-user\n"+
		"empty-hash:\n"+
		"alice:"+hashFor(t, testPassword)+"\n")

	if len(a.users) != 1 {
		t.Errorf("loaded %d users (%v), want only alice", len(a.users), a.users)
	}
	for _, name := range []string{"", "malformed-no-colon", "empty-hash", "no-user"} {
		if _, ok := a.users[name]; ok {
			t.Errorf("a line that is not a user entry produced the account %q", name)
		}
	}
	// And the entry with no hash cannot be logged into with an empty password.
	if user, _, _ := a.Authenticate("empty-hash", ""); user != "" {
		t.Errorf("user = %q for an entry with no hash", user)
	}
}

// TestNewRejectsAMissingFile: starting without the password file has to fail
// loudly. Coming up with an empty user index would leave the gallery running
// with every login refused, which reads like a password problem rather than a
// missing file.
func TestNewRejectsAMissingFile(t *testing.T) {
	if _, err := New(config.HTPasswd{Path: filepath.Join(t.TempDir(), "absent")}); err == nil {
		t.Error("New accepted a path that does not exist")
	}
	if _, err := New(config.HTPasswd{Path: ""}); err == nil {
		t.Error("New accepted an empty path")
	}
}

// TestTheIndexIsReadOnceAtStartup records a limitation rather than a promise,
// because an operator will meet it and the log line does not warn them.
//
// The user index — and go-htpasswd's own parse of the file — are built in New
// and never rebuilt. SIGHUP reloads the configuration and the album list
// (cmd/gallery/main.go) and logs "reload: applied", but the auth provider is not
// among them. So a user removed from the htpasswd file keeps their access, and a
// user added cannot log in, until the process restarts.
//
// If this test starts failing because a reload was implemented, that is good
// news: delete it.
func TestTheIndexIsReadOnceAtStartup(t *testing.T) {
	path := writeFile(t, "alice:"+hashFor(t, testPassword)+"\n")

	a, err := New(config.HTPasswd{Path: path})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if user, _, _ := a.Authenticate("alice", testPassword); user != "alice" {
		t.Fatal("alice cannot log in with the file as written")
	}

	// Revoke: alice is gone from the file.
	if err := os.WriteFile(path, []byte("bob:"+hashFor(t, testPassword)+"\n"), 0o600); err != nil {
		t.Fatalf("rewrite: %v", err)
	}

	user, _, _ := a.Authenticate("alice", testPassword)
	if user == "" {
		t.Skip("the index is now re-read from disk; revocation takes effect and this test is obsolete")
	}
	t.Logf("alice still authenticates after being removed from %s: "+
		"the index is only read in New, and SIGHUP does not rebuild the auth provider", path)
}
