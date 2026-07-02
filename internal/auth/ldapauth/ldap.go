package ldapauth

import (
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"

	"bodsch.me/gallery/internal/config"
	"bodsch.me/gallery/internal/logx"
	"bodsch.me/gallery/internal/metrics"
)

type LDAPAuth struct {
	cfg config.LDAP
	dbg bool
}

func New(cfg config.LDAP) *LDAPAuth  { return &LDAPAuth{cfg: cfg} }
func (l *LDAPAuth) SetDebug(on bool) { l.dbg = on }

func (l *LDAPAuth) Authenticate(username, password string) (string, []string, error) {
	log := logx.Module("ldap")

	// Defense-in-depth: Der Username wird via fmt.Sprintf in das UserDNTemplate
	// (einen DN) eingesetzt. DN-Metazeichen könnten den DN manipulieren
	// (LDAP-DN-Injection) — anders als die Filter, die mit ldap.EscapeFilter
	// abgesichert sind. Auffällige Namen werden als "kein Treffer" behandelt.
	if !validLoginName(username) {
		if l.dbg {
			log.Debugf("reject username with invalid characters user=%q", username)
		}
		return "", nil, nil
	}

	d := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := ldap.DialURL(l.cfg.Addr, ldap.DialWithDialer(d))
	if err != nil {
		return "", nil, fmt.Errorf("ldap dial %q: %w", l.cfg.Addr, err)
	}
	defer conn.Close()
	conn.SetTimeout(3 * time.Second)

	if l.cfg.StartTLS {
		tlsCfg := &tls.Config{InsecureSkipVerify: l.cfg.InsecureSkipVerify} //nolint:gosec
		if err := conn.StartTLS(tlsCfg); err != nil {
			return "", nil, fmt.Errorf("starttls: %w", err)
		}
	}

	// 1) User-Bind
	userDN := fmt.Sprintf(l.cfg.UserDNTemplate, username)
	if l.dbg {
		log.Debugf("trying user bind dn=%q", userDN)
	}
	if err := conn.Bind(userDN, password); err != nil {
		metrics.LDAPBinds.WithLabelValues("error").Inc()
		if l.dbg {
			log.Debugf("direct bind failed dn=%q err=%v", userDN, err)
		}
		foundDN, ferr := l.findUserDN(conn, username)
		if ferr != nil {
			return "", nil, fmt.Errorf("bind user: %w (user search failed: %v)", err, ferr)
		}
		if l.dbg {
			log.Debugf("trying user bind with found dn=%q", foundDN)
		}
		if berr := conn.Bind(foundDN, password); berr != nil {
			return "", nil, fmt.Errorf("bind user(foundDN): %w", berr)
		}
		userDN = foundDN
	} else {
		metrics.LDAPBinds.WithLabelValues("ok").Inc()
		if l.dbg {
			log.Debugf("user bind ok dn=%q", userDN)
		}
	}

	// 2) Gruppen sammeln
	var groups []string

	// 2a) memberOf direkt am User
	if l.cfg.GroupsAttr != "" {
		req := ldap.NewSearchRequest(
			userDN,
			ldap.ScopeBaseObject, ldap.NeverDerefAliases,
			0, 3, false,
			"(objectClass=*)",
			[]string{l.cfg.GroupsAttr},
			nil,
		)
		res, err := conn.Search(req)
		if err == nil && len(res.Entries) == 1 {
			for _, v := range res.Entries[0].GetAttributeValues(l.cfg.GroupsAttr) {
				if cn := extractCN(v); cn != "" {
					groups = append(groups, cn)
				}
			}
		} else if l.dbg {
			n := 0
			if res != nil {
				n = len(res.Entries)
			}
			log.Debugf("groups_attr search err=%v entries=%d", err, n)
		}
	}

	// 2b) Gruppensuche optional (%s=username, %dn=userDN)
	if l.cfg.GroupSearch.BaseDN != "" && l.cfg.GroupSearch.FilterT != "" && l.cfg.GroupSearch.NameAttr != "" {
		filter := expandFilter(l.cfg.GroupSearch.FilterT, username, userDN)
		if l.dbg {
			log.Debugf("group_search base=%q filter=%q attr=%q", l.cfg.GroupSearch.BaseDN, filter, l.cfg.GroupSearch.NameAttr)
		}

		// optionaler Service-Bind
		if l.cfg.BindDN != "" {
			if l.dbg {
				log.Debugf("trying service bind dn=%q", l.cfg.BindDN)
			}
			if err := conn.Bind(l.cfg.BindDN, l.cfg.BindPassword); err != nil {
				if l.dbg {
					log.Debugf("service bind failed dn=%q err=%v", l.cfg.BindDN, err)
				}
				return "", nil, fmt.Errorf("bind service: %w", err)
			}
			if l.dbg {
				log.Debugf("service bind ok dn=%q", l.cfg.BindDN)
			}
		}

		req := ldap.NewSearchRequest(
			l.cfg.GroupSearch.BaseDN,
			ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
			0, 5, false,
			filter,
			[]string{l.cfg.GroupSearch.NameAttr},
			nil,
		)
		res, err := conn.Search(req)
		if err == nil {
			for _, e := range res.Entries {
				if name := e.GetAttributeValue(l.cfg.GroupSearch.NameAttr); name != "" {
					groups = append(groups, name)
				}
			}
			if l.dbg {
				log.Debugf("groups found=%v", groups)
			}
		} else if l.dbg {
			log.Debugf("group search error: %v", err)
		}
	}

	groups = uniq(groups)
	return username, groups, nil
}

// validLoginName weist Login-Namen mit DN-/Filter-Metazeichen oder
// Steuerzeichen ab und verhindert so LDAP-Injection über den Username.
// Zulässig bleiben u.a. Buchstaben, Ziffern, Leerzeichen, '.', '_', '-', '@'.
func validLoginName(s string) bool {
	if s == "" || len(s) > 256 {
		return false
	}
	// DN-Sonderzeichen (RFC 4514) und Filter-Metazeichen (RFC 4515).
	if strings.ContainsAny(s, `,+"\<>;=*()/`) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f { // Steuerzeichen inkl. NUL/CR/LF
			return false
		}
	}
	return true
}

func expandFilter(tpl, username, userDN string) string {
	u := ldap.EscapeFilter(username)
	dn := ldap.EscapeFilter(userDN)
	out := strings.ReplaceAll(tpl, "%dn", dn)
	out = strings.ReplaceAll(out, "%s", u)
	return out
}

func (l *LDAPAuth) findUserDN(conn *ldap.Conn, username string) (string, error) {
	base := guessBaseFromTemplate(l.cfg.UserDNTemplate)
	if base == "" {
		base = l.cfg.GroupSearch.BaseDN
	}
	if base == "" {
		return "", fmt.Errorf("no base DN to search for user")
	}
	filter := fmt.Sprintf("(uid=%s)", ldap.EscapeFilter(username))
	if l.dbg {
		logx.Module("ldap").Debugf("user_search base=%q filter=%q", base, filter)
	}
	req := ldap.NewSearchRequest(
		base,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		1, 5, false,
		filter,
		[]string{"dn"},
		nil,
	)
	res, err := conn.Search(req)
	if err != nil {
		return "", fmt.Errorf("user_search: %w", err)
	}
	if len(res.Entries) == 0 {
		return "", fmt.Errorf("user_search: no entries")
	}
	return res.Entries[0].DN, nil
}

func guessBaseFromTemplate(tpl string) string {
	parts := strings.Split(tpl, ",")
	var dcs []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(strings.ToLower(p), "dc=") {
			dcs = append(dcs, p)
		}
	}
	if len(dcs) >= 1 {
		return strings.Join(dcs, ",")
	}
	return ""
}

func extractCN(dn string) string {
	for _, p := range strings.Split(dn, ",") {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(strings.ToLower(p), "cn=") {
			return strings.TrimPrefix(p, "cn=")
		}
	}
	return ""
}

func uniq(in []string) []string {
	m := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := m[s]; !ok {
			m[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
