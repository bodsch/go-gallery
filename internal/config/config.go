// Package config lädt und validiert die YAML-Konfiguration und stellt
// bequeme Getter für Durations und Bytegrößen bereit.
//
// Hauptbereiche (YAML):
//
//	server        : Basisbetrieb (Addr, Root, Logging, Titel, PerPage, Secret, Cookie, Metrics)
//	thumbnails    : Cache (dir/ttl/max_size), Janitor-Intervall, Prewarm
//	session       : MaxAge, IdleTimeout, RenewBefore, RollingIdle
//	authentication: htpasswd{path}, ldap{addr, user_dn_template, group_search{...}, ...}
//	albums[]      : key, name, dir, public, require_login, require_groups[], allow_users[]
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

// Config ist die Wurzelstruktur der YAML-Datei.
type Config struct {
	Server         Server         `yaml:"server"`
	Authentication Authentication `yaml:"authentication"`
	Albums         []Album        `yaml:"albums"`
	Thumbs         Thumbs         `yaml:"thumbnails"` // Thumbnail-/Cache-Konfiguration
	Session        Session        `yaml:"session"`    // Session-Optionen
}

// Server enthält globale Servereinstellungen.
type Server struct {
	Addr string `yaml:"addr"` // HTTP Listen-Adresse, z.B. ":8080"
	Root string `yaml:"root"` // Absoluter Bilder-Root

	// Secret ist der HMAC-Schlüssel der Session-Cookies. Der Wert kann inline
	// hier stehen oder – bevorzugt – extern via SecretFile bzw. den Env-Variablen
	// GALLERY_SECRET / GALLERY_SECRET_FILE bereitgestellt werden (siehe
	// resolveSecrets für die Auflösungsreihenfolge).
	Secret     string `yaml:"secret"`      // HMAC-Secret (Klartext, optional)
	SecretFile string `yaml:"secret_file"` // Pfad zu einer Datei mit dem Secret

	CookieName  string `yaml:"cookie_name"`  // Name des Session-Cookies
	Title       string `yaml:"title"`        // Seitentitel
	LogLevel    string `yaml:"log_level"`    // "info" | "debug" | "warn" | "error"
	LogFormat   string `yaml:"log_format"`   // "text" | "json"
	PerPage     int    `yaml:"per_page"`     // Default pro Seite [1..200]
	MetricsAddr string `yaml:"metrics_addr"` // z.B. "127.0.0.1:9099"; leer = deaktiviert
	BasePath    string `yaml:"base_path"`    // "/gallery" oder ""

	// TrustProxyHeaders erlaubt das Auswerten von X-Forwarded-For zur
	// Client-IP-Ermittlung (Rate-Limit). Nur aktivieren, wenn der Dienst
	// hinter einem vertrauenswürdigen Reverse-Proxy läuft, der den Header
	// selbst setzt/überschreibt. Standard: false (Header ist sonst fälschbar).
	TrustProxyHeaders bool `yaml:"trust_proxy_headers"`

	// Historisch; wird von ResolveThumbCacheDir() übersteuert. Beibehalten für Backward-Compat.
	ThumbCacheDir string `yaml:"thumb_cache_dir"`
}

// Authentication konfiguriert die Backends.
type Authentication struct {
	LDAP     LDAP     `yaml:"ldap"`
	HTPasswd HTPasswd `yaml:"htpasswd"`
}

// LDAP definiert Verbindungs- und Suchparameter.
type LDAP struct {
	Addr               string          `yaml:"addr"`                 // ldap:// oder ldaps://
	StartTLS           bool            `yaml:"start_tls"`            // StartTLS erzwingen
	StartTLSAlt        bool            `yaml:"starttls"`             // Alias
	Timeout            string          `yaml:"timeout"`              // "5s"
	Debug              bool            `yaml:"debug"`                // Verbose Logging
	InsecureSkipVerify bool            `yaml:"insecure_skip_verify"` // TLS Verify skip
	SkipVerifyAlt      bool            `yaml:"skip_verify"`          // Alias
	UserDNTemplate     string          `yaml:"user_dn_template"`     // z.B. "cn=%s,ou=users,dc=example,dc=org"
	GroupsAttr         string          `yaml:"groups_attr"`          // optional, aktuell nicht verwendet
	GroupSearch        LDAPGroupSearch `yaml:"group_search"`         // Gruppenauflösung
	BindDN             string          `yaml:"bind_dn"`              // optionaler Service-Bind
	BindPassword       string          `yaml:"bind_password"`        // Passwort zum Service-Bind (Klartext, optional)
	BindPasswordFile   string          `yaml:"bind_password_file"`   // Pfad zu einer Datei mit dem Bind-Passwort

	// Das Bind-Passwort kann auch über die Env-Variablen
	// GALLERY_LDAP_BIND_PASSWORD / GALLERY_LDAP_BIND_PASSWORD_FILE gesetzt
	// werden (siehe resolveSecrets für die Auflösungsreihenfolge).
	// Weitere Felder können bei Bedarf ergänzt werden, s. TODO im Code.
}

// LDAPGroupSearch konfiguriert die Gruppensuche.
type LDAPGroupSearch struct {
	BaseDN   string `yaml:"base_dn"`    // z.B. "dc=example,dc=org"
	FilterT  string `yaml:"filter_tpl"` // z.B. "(&(objectClass=posixGroup)(|(memberUid=%s)(uniqueMember=%s)))"
	NameAttr string `yaml:"name_attr"`  // Attribut für Gruppennamen, z.B. "cn"
}

// HTPasswd konfiguriert die Pfadquelle für bcrypt-htpasswd.
type HTPasswd struct {
	Path string `yaml:"path"`
}

// Album beschreibt ein einzelnes Album und dessen Zugriffsregeln.
type Album struct {
	Key           string   `yaml:"key"`            // Slug/Schlüssel (URL)
	Name          string   `yaml:"name"`           // Anzeigename
	Dir           string   `yaml:"dir"`            // Relativ zu server.root
	Public        bool     `yaml:"public"`         // Sichtbar ohne Login
	RequireLogin  bool     `yaml:"require_login"`  // Login nötig
	RequireGroups []string `yaml:"require_groups"` // Zugelassen, falls Gruppenschnittmenge
	AllowUsers    []string `yaml:"allow_users"`    // Whitelist einzelner User
}

// Thumbs fasst Cache-Einstellungen, Janitor und Prewarm zusammen.
type Thumbs struct {
	Cache           ThumbCache `yaml:"cache"`
	JanitorInterval string     `yaml:"janitor_interval"` // "15m"
	Prewarm         Prewarm    `yaml:"prewarm"`
}

// ThumbCache steuert den zentralen Dateicache.
type ThumbCache struct {
	Dir     string `yaml:"dir"`      // Cache-Verzeichnis
	TTL     string `yaml:"ttl"`      // "30d" | "720h" | ""=aus
	MaxSize string `yaml:"max_size"` // "10GiB" | "500MB" | "0"=unbegrenzt
}

// Prewarm definiert das optionale Vorwärmen von Thumbnails beim Start.
type Prewarm struct {
	Enabled   bool   `yaml:"enabled"`   // aktivieren
	PerAlbum  int    `yaml:"per_album"` // 0 → Default 24
	Total     int    `yaml:"total"`     // 0 → kein globales Limit
	Recursive bool   `yaml:"recursive"` // Unterordner
	Delay     string `yaml:"delay"`     // Pause zwischen Alben, z.B. "3s"
}

// Session steuert Lebensdauer und Erneuerung des Session-Cookies.
type Session struct {
	MaxAge      string `yaml:"max_age"`      // "24h"
	IdleTimeout string `yaml:"idle_timeout"` // "30m"
	RenewBefore string `yaml:"renew_before"` // "5m"

	// RollingIdle verlängert das Idle-Timeout bei jedem Request. Der Zeiger
	// unterscheidet "nicht gesetzt" (nil → Default true) von einem expliziten
	// "rolling_idle: false". Zugriff erfolgt über SessionRolling().
	RollingIdle *bool `yaml:"rolling_idle"`
}

/* -------------------------------------------------------------------------- */

// Load lädt und decodiert die YAML-Datei von path, setzt Defaults/Normalisierung.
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
	// Secrets werden nach dem Decode aufgelöst, damit ein SIGHUP-Reload eine
	// rotierte Secret-Datei erneut einliest.
	if err := cfg.resolveSecrets(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Environment variable names for externalized secrets. Values provided via the
// environment take precedence over inline YAML fields; see resolveSecrets.
const (
	envSecret               = "GALLERY_SECRET"
	envSecretFile           = "GALLERY_SECRET_FILE"
	envLDAPBindPassword     = "GALLERY_LDAP_BIND_PASSWORD"
	envLDAPBindPasswordFile = "GALLERY_LDAP_BIND_PASSWORD_FILE"
)

// resolveSecrets externalizes sensitive values so they need not be stored in the
// YAML file. For each secret the resolution order (highest precedence first) is:
//
//  1. <ENV>_FILE  – read the secret from the file named by the env var
//  2. <ENV>       – use the env var value verbatim
//  3. *_file      – read the secret from the file named in the YAML config
//  4. inline YAML – the plaintext value (kept for backward compatibility)
//
// An explicitly configured file or env source that cannot be read is a hard
// error; the resolver never silently falls back to a weaker source. Empty env
// values are treated as "not set".
//
// Returns an error if a referenced secret file cannot be read.
func (c *Config) resolveSecrets() error {
	secret, err := resolveSecretValue(
		"server.secret", c.Server.Secret, c.Server.SecretFile, envSecret, envSecretFile)
	if err != nil {
		return err
	}
	c.Server.Secret = secret

	bindPw, err := resolveSecretValue(
		"authentication.ldap.bind_password", c.Authentication.LDAP.BindPassword,
		c.Authentication.LDAP.BindPasswordFile, envLDAPBindPassword, envLDAPBindPasswordFile)
	if err != nil {
		return err
	}
	c.Authentication.LDAP.BindPassword = bindPw
	return nil
}

// resolveSecretValue applies the precedence chain documented in resolveSecrets
// to a single secret.
//
// Parameters:
//   - name:    field name used in error messages (e.g. "server.secret").
//   - inline:  plaintext value from the YAML file (may be empty).
//   - fileRef: path from the YAML *_file field (may be empty).
//   - envName: name of the env var holding the value verbatim.
//   - envFile: name of the env var holding a path to the value.
//
// Returns the resolved secret (possibly empty; required-ness is enforced by
// Validate) or an error if a referenced file cannot be read.
func resolveSecretValue(name, inline, fileRef, envName, envFile string) (string, error) {
	if p := strings.TrimSpace(os.Getenv(envFile)); p != "" {
		v, err := readSecretFile(p)
		if err != nil {
			return "", fmt.Errorf("%s: read %s=%q: %w", name, envFile, p, err)
		}
		return v, nil
	}
	if v := os.Getenv(envName); v != "" {
		return v, nil
	}
	if p := strings.TrimSpace(fileRef); p != "" {
		v, err := readSecretFile(p)
		if err != nil {
			return "", fmt.Errorf("%s: read secret file %q: %w", name, p, err)
		}
		return v, nil
	}
	return inline, nil
}

// readSecretFile reads a secret from disk and strips a single trailing newline
// (as produced by most editors and `echo`), preserving any other whitespace
// that may be significant to the secret.
//
// Parameters:
//   - path: absolute or relative path to the secret file.
//
// Returns the file contents without a trailing CR/LF, or an error.
func readSecretFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// Validate prüft Pflichtfelder, setzt weitere Defaults und normalisiert Pfade.
// Gibt einen Fehler zurück, wenn essentielle Felder fehlen/ungültig sind.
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
	switch c.Server.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("server.log_level %q invalid (allowed: debug|info|warn|error)", c.Server.LogLevel)
	}
	if c.Server.LogFormat == "" {
		c.Server.LogFormat = "text"
	}
	switch c.Server.LogFormat {
	case "text", "json":
	default:
		return fmt.Errorf("server.log_format %q invalid (allowed: text|json)", c.Server.LogFormat)
	}
	if c.Server.PerPage <= 0 {
		c.Server.PerPage = 24
	}
	if c.Server.PerPage > 200 {
		c.Server.PerPage = 200
	}

	// Zeit- und Größenangaben sind Strings mit eigenem Parser. Ein Tippfehler
	// (z.B. ttl: "12x") würde sonst still zu 0 ("aus"/"unbegrenzt") aufgelöst.
	// Hier werden sie einmal streng geprüft, damit fehlerhafte Werte – auch beim
	// SIGHUP-Reload – hart abgelehnt statt stillschweigend akzeptiert werden.
	if err := c.validateDurationsAndSizes(); err != nil {
		return err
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
	// Das Secret ist der HMAC-Schlüssel der Session-Cookies. Ein zu kurzer
	// Wert schwächt die Signatur erheblich.
	if len(c.Server.Secret) < 16 {
		return errors.New("server.secret too short: at least 16 bytes required (32+ recommended)")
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
		// dir ist relativ zu server.root und wird zur Laufzeit via
		// filepath.Join(root, dir) aufgelöst. Absolute Pfade oder ".."-Segmente
		// würden aus dem Bilder-Root ausbrechen (Path-Traversal) und müssen daher
		// abgelehnt werden.
		if err := validateAlbumDir(c.Server.Root, al.Dir); err != nil {
			return fmt.Errorf("albums[%d]: %w", i, err)
		}
		for j := range al.RequireGroups {
			c.Albums[i].RequireGroups[j] = strings.TrimSpace(al.RequireGroups[j])
		}
	}
	return nil
}

// validateDurationsAndSizes prüft alle String-basierten Zeit- und Größenfelder
// mit demselben Parser, den auch die jeweiligen Getter verwenden. Leere Werte
// sind zulässig (bedeuten "aus"/Default); nur nicht-leere, unparsbare Werte
// führen zu einem Fehler.
func (c *Config) validateDurationsAndSizes() error {
	// human=true erlaubt zusätzlich die Suffixe 'd' und 'w' (parseHumanDuration).
	durations := []struct {
		name  string
		val   string
		human bool
	}{
		{"thumbnails.cache.ttl", c.Thumbs.Cache.TTL, true},
		{"thumbnails.janitor_interval", c.Thumbs.JanitorInterval, false},
		{"thumbnails.prewarm.delay", c.Thumbs.Prewarm.Delay, false},
		{"session.max_age", c.Session.MaxAge, true},
		{"session.idle_timeout", c.Session.IdleTimeout, true},
		{"session.renew_before", c.Session.RenewBefore, true},
		{"authentication.ldap.timeout", c.Authentication.LDAP.Timeout, false},
	}
	for _, d := range durations {
		if strings.TrimSpace(d.val) == "" {
			continue
		}
		var err error
		if d.human {
			_, err = parseHumanDuration(d.val)
		} else {
			_, err = time.ParseDuration(d.val)
		}
		if err != nil {
			return fmt.Errorf("%s: invalid duration %q: %w", d.name, d.val, err)
		}
	}

	if s := strings.TrimSpace(c.Thumbs.Cache.MaxSize); s != "" {
		if _, err := parseByteSize(s); err != nil {
			return fmt.Errorf("thumbnails.cache.max_size: invalid size %q: %w", s, err)
		}
	}
	return nil
}

// validateAlbumDir stellt sicher, dass dir relativ ist und der aufgelöste Pfad
// unterhalb von root bleibt. root wird als bereits absolut vorausgesetzt.
//
// Parameters:
//   - root: absoluter Bilder-Root (server.root).
//   - dir:  album-relativer Verzeichnisname aus der Konfiguration.
//
// Returns:
//   - error, falls dir absolut ist oder aus root ausbricht; sonst nil.
func validateAlbumDir(root, dir string) error {
	if filepath.IsAbs(dir) {
		return fmt.Errorf("dir %q must be relative to server.root", dir)
	}
	full := filepath.Join(root, dir)
	rel, err := filepath.Rel(root, full)
	if err != nil {
		return fmt.Errorf("dir %q could not be resolved against server.root: %w", dir, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("dir %q escapes server.root", dir)
	}
	return nil
}

// normalize setzt fehlende Felder und migriert Alias-Optionen.
func (c *Config) normalize() {
	if strings.TrimSpace(c.Thumbs.JanitorInterval) == "" {
		c.Thumbs.JanitorInterval = "15m"
	}

	// Log-Optionen case-insensitiv normalisieren, damit "INFO"/"JSON" akzeptiert
	// werden und die spätere Whitelist-Prüfung deterministisch arbeitet.
	c.Server.LogLevel = strings.ToLower(strings.TrimSpace(c.Server.LogLevel))
	c.Server.LogFormat = strings.ToLower(strings.TrimSpace(c.Server.LogFormat))

	// Alias-Optionen zusammenführen: Ein gesetzter Alias aktiviert die
	// kanonische Option, überschreibt eine bereits gesetzte aber nie.
	if c.Authentication.LDAP.StartTLSAlt {
		c.Authentication.LDAP.StartTLS = true
	}
	if c.Authentication.LDAP.SkipVerifyAlt {
		c.Authentication.LDAP.InsecureSkipVerify = true
	}
	if strings.TrimSpace(c.Authentication.LDAP.Timeout) == "" {
		c.Authentication.LDAP.Timeout = "5s"
	}

	bp := strings.TrimSpace(c.Server.BasePath)
	if bp == "/" {
		bp = ""
	}
	if bp != "" && !strings.HasPrefix(bp, "/") {
		bp = "/" + bp
	}
	c.Server.BasePath = strings.TrimRight(bp, "/")
}

// ResolveThumbCacheDir bestimmt das effektive Cache-Verzeichnis.
// Reihenfolge: thumbnails.cache.dir → $XDG_CACHE_HOME/gallery/thumbs → ~/.cache/gallery/thumbs → $TMP/gallery/thumbs.
func (c *Config) ResolveThumbCacheDir() string {
	if c.Thumbs.Cache.Dir != "" {
		return c.Thumbs.Cache.Dir
	}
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

// ThumbTTL parst thumbnails.cache.ttl als Dauer. 0 deaktiviert TTL.
func (c *Config) ThumbTTL() time.Duration {
	d, _ := parseHumanDuration(c.Thumbs.Cache.TTL)
	return d
}

// ThumbMaxBytes parst thumbnails.cache.max_size als Bytes. 0 = unbegrenzt.
func (c *Config) ThumbMaxBytes() int64 {
	n, _ := parseByteSize(c.Thumbs.Cache.MaxSize)
	return n
}

// ThumbJanitorEvery parst thumbnails.janitor_interval. Default 15m.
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

// PrewarmDelay parst thumbnails.prewarm.delay. Ungültig/leer → 0.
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

/* ----------------------------- Session Helpers ---------------------------- */

// SessionMaxAge parst session.max_age. 0 → Manager-Default.
func (c *Config) SessionMaxAge() time.Duration {
	if d, err := parseHumanDuration(c.Session.MaxAge); err == nil {
		return d
	}
	return 0
}

// SessionIdle parst session.idle_timeout. 0 → aus.
func (c *Config) SessionIdle() time.Duration {
	if d, err := parseHumanDuration(c.Session.IdleTimeout); err == nil {
		return d
	}
	return 0
}

// SessionRenew parst session.renew_before. 0 → aus.
func (c *Config) SessionRenew() time.Duration {
	if d, err := parseHumanDuration(c.Session.RenewBefore); err == nil {
		return d
	}
	return 0
}

// SessionRolling gibt session.rolling_idle zurück. Ist die Option nicht
// gesetzt (nil), gilt der Default true.
func (c *Config) SessionRolling() bool {
	if c.Session.RollingIdle == nil {
		return true
	}
	return *c.Session.RollingIdle
}

/* --------------------------------- Parser --------------------------------- */

// parseHumanDuration erweitert time.ParseDuration um Suffixe 'd' und 'w'.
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

// parseByteSize versteht SI/IEC-Suffixe, z.B. "10GiB", "500MB", "64k".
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
