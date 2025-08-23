package ldapauth

import (
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"

	"example.com/gallery/internal/config"
)

type LDAPAuth struct {
	cfg config.LDAP
}

func New(cfg config.LDAP) *LDAPAuth {
	return &LDAPAuth{cfg: cfg}
}

func (l *LDAPAuth) Authenticate(username, password string) (string, []string, error) {

	d := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := ldap.DialURL(l.cfg.Addr, ldap.DialWithDialer(d))
	if err != nil {
		return "", nil, err
	}

	if err != nil {
		return "", nil, err
	}
	defer conn.Close()

	if l.cfg.StartTLS {
		tlsCfg := &tls.Config{InsecureSkipVerify: l.cfg.InsecureSkipTLS} //nolint:gosec
		if err := conn.StartTLS(tlsCfg); err != nil {
			return "", nil, err
		}
	}

	userDN := fmt.Sprintf(l.cfg.UserDNTemplate, username)
	if err := conn.Bind(userDN, password); err != nil {
		return "", nil, err
	}

	var groups []string
	// direct attr on user
	if l.cfg.GroupsAttr != "" {
		req := ldap.NewSearchRequest(userDN, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 0, 3, false, "(objectClass=*)", []string{l.cfg.GroupsAttr}, nil)
		res, err := conn.Search(req)
		if err == nil && len(res.Entries) == 1 {
			for _, v := range res.Entries[0].GetAttributeValues(l.cfg.GroupsAttr) {
				if cn := extractCN(v); cn != "" {
					groups = append(groups, cn)
				}
			}
		}
	}
	// group search
	if l.cfg.GroupSearch.BaseDN != "" && l.cfg.GroupSearch.FilterT != "" && l.cfg.GroupSearch.NameAttr != "" {
		filter := fmt.Sprintf(l.cfg.GroupSearch.FilterT, username)
		req := ldap.NewSearchRequest(l.cfg.GroupSearch.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 5, false, filter, []string{l.cfg.GroupSearch.NameAttr}, nil)
		res, err := conn.Search(req)
		if err == nil {
			for _, e := range res.Entries {
				if name := e.GetAttributeValue(l.cfg.GroupSearch.NameAttr); name != "" {
					groups = append(groups, name)
				}
			}
		}
	}
	groups = uniq(groups)
	return username, groups, nil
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
