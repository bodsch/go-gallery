package web

// Backends liefern bei ungültigen Logins ( "", nil, nil ).
// Nur Systemfehler sind errors. Reihenfolge = Priorität.
type MultiAuth struct {
	list []Authenticator
}

func NewMultiAuth(list ...Authenticator) MultiAuth {
	return MultiAuth{list: append([]Authenticator(nil), list...)}
}

func (m MultiAuth) Authenticate(username, password string) (string, []string, error) {
	var hardErr error
	for _, a := range m.list {
		u, groups, err := a.Authenticate(username, password)
		if err != nil {
			hardErr = err // merken, aber weiterprobieren
			continue
		}
		if u != "" {
			return u, groups, nil
		}
	}
	return "", nil, hardErr // kann nil sein → nur „kein Treffer“
}
