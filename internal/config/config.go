package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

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

type LDAPGroupSearch struct {
	BaseDN   string `yaml:"base_dn"`
	FilterT  string `yaml:"filter_tpl"`
	NameAttr string `yaml:"name_attr"`
}

type LDAP struct {
	Addr            string          `yaml:"addr"`
	StartTLS        bool            `yaml:"starttls"`
	InsecureSkipTLS bool            `yaml:"insecure_skip_verify"`
	UserDNTemplate  string          `yaml:"user_dn_template"`
	GroupsAttr      string          `yaml:"groups_attr"`
	GroupSearch     LDAPGroupSearch `yaml:"group_search"`
	BindDN          string          `yaml:"bind_dn"`
	BindPassword    string          `yaml:"bind_password"`
}

type Album struct {
	Key           string   `yaml:"key"`
	Name          string   `yaml:"name"`
	Dir           string   `yaml:"dir"`
	Public        bool     `yaml:"public"`
	RequireLogin  bool     `yaml:"require_login"`
	RequireGroups []string `yaml:"require_groups"`
}

type Config struct {
	Server Server  `yaml:"server"`
	LDAP   LDAP    `yaml:"ldap"`
	Albums []Album `yaml:"albums"`
}

func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return Config{}, err
	}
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

func (c *Config) ResolveThumbCacheDir() string {
	if c.Server.ThumbCacheDir != "" {
		return c.Server.ThumbCacheDir
	}
	// Default: $XDG_CACHE_HOME/gallery/thumbs oder ~/.cache/gallery/thumbs
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		base = filepath.Join(os.Getenv("HOME"), ".cache")
	}
	return filepath.Join(base, "gallery", "thumbs")
}
