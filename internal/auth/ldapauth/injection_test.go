package ldapauth

import "testing"

func TestValidLoginName(t *testing.T) {
	valid := []string{"alice", "bob.smith", "u_1", "a-b", "john@example.org", "Müller"}
	for _, s := range valid {
		if !validLoginName(s) {
			t.Errorf("validLoginName(%q) = false, want true", s)
		}
	}

	// DN-/Filter-Metazeichen und Steuerzeichen muessen abgelehnt werden.
	invalid := []string{
		"",
		"admin,dc=evil,dc=org", // DN-Injection
		"cn=x+cn=y",            // '+'
		"a*b",                  // Filter-Wildcard
		"a(b)",                 // Filter-Metazeichen
		"a\\b",                 // Backslash
		"a/b",
		"a\x00b", // NUL
		"a\r\nb", // CRLF
		`a"b`,
	}
	for _, s := range invalid {
		if validLoginName(s) {
			t.Errorf("validLoginName(%q) = true, want false", s)
		}
	}
}
