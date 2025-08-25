package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server         Server         `yaml:"server"`
	Authentication Authentication `yaml:"authentication"`
	Albums         []Album        `yaml:"albums"`
	Thumbs         Thumbs         `yaml:"thumbnails"` // NEU
	Session        Session        `yaml:"session"`    // NEU: Session-Optionen
}

type Server struct {
	Addr          string `yaml:"addr"`
	Root          string `yaml:"root"`
	Secret        string `yaml:"secret"`
	CookieName    string `yaml:"cookie_name"`
	Title         string `yaml:"title"`
	LogLevel      string `yaml:"log_level"`  // "info" | "debug" | "warn" | "error"
	LogFormat     string `yaml:"log_format"` // "text" | "json"
	PerPage       int    `yaml:"per_page"`
	MetricsAddr   string `yaml:"metrics_addr"`    // z.B. ":9090"; leer = deaktiviert
	ThumbCacheDir string `yaml:"thumb_cache_dir"` // NEU: zentrales Cache-Verzeichnis
}

type Authentication struct {
	LDAP     LDAP     `yaml:"ldap"`
	HTPasswd HTPasswd `yaml:"htpasswd"`
}

type LDAP struct {
	Addr               string          `yaml:"addr"` //
	StartTLS           bool            `yaml:"start_tls"`
	StartTLSAlt        bool            `yaml:"starttls"`
	Timeout            string          `yaml:"timeout"`
	Debug              bool            `yaml:"debug"`
	InsecureSkipVerify bool            `yaml:"insecure_skip_verify"`
	SkipVerifyAlt      bool            `yaml:"skip_verify"`
	UserDNTemplate     string          `yaml:"user_dn_template"` // z.B. "uid=%s,ou=users,dc=example,dc=org"
	GroupsAttr         string          `yaml:"groups_attr"`      //
	GroupSearch        LDAPGroupSearch `yaml:"group_search"`     //
	BindDN             string          `yaml:"bind_dn"`          //
	BindPassword       string          `yaml:"bind_password"`    //
	/*
		TODO
		// Auth/Query-Filter und Attribute
		UserFilter    string   `yaml:"user_filter"`     // optional, z.B. "(uid=%s)"
		UsernameAttr  string   `yaml:"username_attr"`   // default "uid"
		MemberOfAttr  string   `yaml:"memberof_attr"`   // default "memberOf"
		GroupBaseDN   string   `yaml:"group_base_dn"`   // optional
		GroupFilter   string   `yaml:"group_filter"`    // z.B. "(&(objectClass=posixGroup)(|(memberUid=%[1]s)(uniqueMember=%[2]s)))"
		GroupAttr     string   `yaml:"group_attr"`      // default "cn"
		RequireGroups []string `yaml:"require_groups"`  // optional

		// TLS/Verbindung
		StartTLS           bool   `yaml:"start_tls"`             // bevorzugtes Flag
		StartTLSAlt        bool   `yaml:"starttls"`              // Alias
		InsecureSkipVerify bool   `yaml:"insecure_skip_verify"`  // bevorzugtes Flag
		SkipVerifyAlt      bool   `yaml:"skip_verify"`           // Alias
		Timeout            string `yaml:"timeout"`               // "5s"

		// Sonstiges
		Debug bool `yaml:"debug"`
	*/
}

type LDAPGroupSearch struct {
	BaseDN   string `yaml:"base_dn"`
	FilterT  string `yaml:"filter_tpl"`
	NameAttr string `yaml:"name_attr"`
}

type HTPasswd struct {
	Path string `yaml:"path"`
}

type Album struct {
	Key           string   `yaml:"key"`
	Name          string   `yaml:"name"`
	Dir           string   `yaml:"dir"`
	Public        bool     `yaml:"public"`
	RequireLogin  bool     `yaml:"require_login"`
	RequireGroups []string `yaml:"require_groups"`
	AllowUsers    []string `yaml:"allow_users"`
}

type Thumbs struct {
	Cache           ThumbCache `yaml:"cache"`
	JanitorInterval string     `yaml:"janitor_interval"` // "15m"
	Prewarm         Prewarm    `yaml:"prewarm"`
}

type ThumbCache struct {
	Dir     string `yaml:"dir"`      // zentraler Cachepfad
	TTL     string `yaml:"ttl"`      // "30d" | "720h"
	MaxSize string `yaml:"max_size"` // "10GiB" | "500MB"
}

type Prewarm struct {
	Enabled   bool   `yaml:"enabled"`
	PerAlbum  int    `yaml:"per_album"` // 0 → Default 24
	Total     int    `yaml:"total"`     // 0 → kein Limit
	Recursive bool   `yaml:"recursive"`
	Delay     string `yaml:"delay"` // z.B. "3s"
}

type Session struct {
	MaxAge      string `yaml:"max_age"`      // z.B. "24h"
	IdleTimeout string `yaml:"idle_timeout"` // z.B. "30m"
	RenewBefore string `yaml:"renew_before"` // z.B. "5m"
	RollingIdle bool   `yaml:"rolling_idle"` // default true
}

/* -------------------------------------------------------------------------- */

func Load(path string) (Config, error) {
	var cfg Config
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("yaml decode: %w", err)
	}
	cfg.normalize()
	return cfg, nil
}

func (c *Config) Validate() error {
	if c.Server.Addr == "" {
		c.Server.Addr = ":8080"
	}
	if c.Server.Title == "" {
		c.Server.Title = "Galerie"
	}
	if c.Server.CookieName == "" {
		c.Server.CookieName = "gal_sess"
	}
	if c.Server.LogLevel == "" {
		c.Server.LogLevel = "info"
	}
	if c.Server.LogFormat == "" {
		c.Server.LogFormat = "text"
	}
	if c.Server.PerPage <= 0 {
		c.Server.PerPage = 24
	}
	if c.Server.PerPage > 200 {
		c.Server.PerPage = 200
	}

	if c.Server.Root == "" {
		return errors.New("server.root required")
	}
	if !filepath.IsAbs(c.Server.Root) {
		abs, err := filepath.Abs(c.Server.Root)
		if err != nil {
			return fmt.Errorf("server.root abs: %w", err)
		}
		c.Server.Root = abs
	}
	if c.Server.Secret == "" {
		return errors.New("server.secret required")
	}

	seen := map[string]struct{}{}
	for i, al := range c.Albums {
		if al.Key == "" || al.Dir == "" || al.Name == "" {
			return fmt.Errorf("albums[%d]: key, name, dir required", i)
		}
		if _, dup := seen[al.Key]; dup {
			return fmt.Errorf("albums[%d]: duplicate key %q", i, al.Key)
		}
		seen[al.Key] = struct{}{}
		for j := range al.RequireGroups {
			c.Albums[i].RequireGroups[j] = strings.TrimSpace(al.RequireGroups[j])
		}
	}
	return nil
}

func (c *Config) normalize() {
	if strings.TrimSpace(c.Thumbs.JanitorInterval) == "" {
		c.Thumbs.JanitorInterval = "15m"
	}
	if !fieldSet(c.Session.RollingIdle) {
		c.Session.RollingIdle = true
	}
	if !c.Authentication.LDAP.StartTLS && c.Authentication.LDAP.StartTLSAlt {
		c.Authentication.LDAP.StartTLS = true
	}
	if !c.Authentication.LDAP.InsecureSkipVerify && c.Authentication.LDAP.SkipVerifyAlt {
		c.Authentication.LDAP.InsecureSkipVerify = true
	}
	// if c.Authentication.LDAP.UsernameAttr == "" {
	// 	c.Authentication.LDAP.UsernameAttr = "uid"
	// }
	// if c.Authentication.LDAP.MemberOfAttr == "" {
	// 	c.Authentication.LDAP.MemberOfAttr = "memberOf"
	// }
	// if c.Authentication.LDAP.GroupAttr == "" {
	// 	c.Authentication.LDAP.GroupAttr = "cn"
	// }
	if strings.TrimSpace(c.Authentication.LDAP.Timeout) == "" {
		c.Authentication.LDAP.Timeout = "5s"
	}
	if !c.Authentication.LDAP.StartTLS && c.Authentication.LDAP.StartTLSAlt {
		c.Authentication.LDAP.StartTLS = true
	}
	if !c.Authentication.LDAP.InsecureSkipVerify && c.Authentication.LDAP.SkipVerifyAlt {
		c.Authentication.LDAP.InsecureSkipVerify = true
	}
}

func fieldSet(b bool) bool { return b }

// ---- Thumbs Helpers (neu, mit Fallback auf alte Felder) ----

func (c *Config) ResolveThumbCacheDir() string {
	if c.Thumbs.Cache.Dir != "" {
		return c.Thumbs.Cache.Dir
	}
	// Default: $XDG_CACHE_HOME/gallery/thumbs oder ~/.cache/gallery/thumbs
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		home := os.Getenv("HOME")
		if home == "" {
			return filepath.Join(os.TempDir(), "gallery", "thumbs")
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "gallery", "thumbs")
}

func (c *Config) ThumbTTL() time.Duration {
	d, _ := parseHumanDuration(c.Thumbs.Cache.TTL)
	return d // 0 => deaktiviert
}

func (c *Config) ThumbMaxBytes() int64 {
	n, _ := parseByteSize(c.Thumbs.Cache.MaxSize)
	return n // 0 => deaktiviert
}

func (c *Config) ThumbJanitorEvery() time.Duration {
	s := strings.TrimSpace(c.Thumbs.JanitorInterval)
	if s == "" {
		return 15 * time.Minute
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 15 * time.Minute
	}
	return d
}

func (c *Config) PrewarmDelay() time.Duration {
	if strings.TrimSpace(c.Thumbs.Prewarm.Delay) == "" {
		return 0
	}
	d, err := time.ParseDuration(c.Thumbs.Prewarm.Delay)
	if err != nil {
		return 0
	}
	return d
}

// ---------- Session Helpers ----------

func (c *Config) SessionMaxAge() time.Duration {
	if d, err := parseHumanDuration(c.Session.MaxAge); err == nil {
		return d
	}
	return 0 // 0 → Manager-Default
}

func (c *Config) SessionIdle() time.Duration {
	if d, err := parseHumanDuration(c.Session.IdleTimeout); err == nil {
		return d
	}
	return 0
}

func (c *Config) SessionRenew() time.Duration {
	if d, err := parseHumanDuration(c.Session.RenewBefore); err == nil {
		return d
	}
	return 0
}

func (c *Config) SessionRolling() bool { return c.Session.RollingIdle }

// ---- Parsing ----

func parseHumanDuration(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	l := len(s)
	unit := s[l-1]
	switch unit {
	case 'd', 'w':
		num := strings.TrimSpace(s[:l-1])
		f, err := strconv.ParseFloat(num, 64)
		if err != nil {
			return 0, err
		}
		if unit == 'd' {
			return time.Duration(f * float64(24*time.Hour)), nil
		}
		return time.Duration(f * float64(7*24*time.Hour)), nil
	}
	return time.ParseDuration(s)
}

func parseByteSize(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, nil
	}
	type unit struct {
		suf string
		mul int64
	}
	u := []unit{
		{"kib", 1024}, {"ki", 1024}, {"kb", 1000}, {"k", 1000},
		{"mib", 1024 * 1024}, {"mi", 1024 * 1024}, {"mb", 1000 * 1000}, {"m", 1000 * 1000},
		{"gib", 1024 * 1024 * 1024}, {"gi", 1024 * 1024 * 1024}, {"gb", 1000 * 1000 * 1000}, {"g", 1000 * 1000 * 1000},
	}
	ls := strings.ToLower(strings.TrimSpace(s))
	for _, x := range u {
		if strings.HasSuffix(ls, x.suf) {
			num := strings.TrimSpace(strings.TrimSuffix(ls, x.suf))
			f, err := strconv.ParseFloat(num, 64)
			if err != nil {
				return 0, err
			}
			return int64(f * float64(x.mul)), nil
		}
	}
	return 0, fmt.Errorf("invalid byte size: %q", s)
}
