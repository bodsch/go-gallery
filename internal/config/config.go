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
	Addr       string `yaml:"addr"`
	Root       string `yaml:"root"`
	Secret     string `yaml:"secret"`      // HMAC key for cookie
	CookieName string `yaml:"cookie_name"` // default: gal_sess
	Title      string `yaml:"title"`
	LogLevel   string `yaml:"log_level"` // "info" | "debug"
}

type LDAPGroupSearch struct {
	BaseDN   string `yaml:"base_dn"`
	FilterT  string `yaml:"filter_tpl"` // printf-like %s for username
	NameAttr string `yaml:"name_attr"`
}

type LDAP struct {
	Addr            string          `yaml:"addr"` // e.g. ldap://127.0.0.1:389
	StartTLS        bool            `yaml:"starttls"`
	InsecureSkipTLS bool            `yaml:"insecure_skip_verify"`
	UserDNTemplate  string          `yaml:"user_dn_template"` // e.g. uid=%s,ou=people,dc=example,dc=org
	GroupsAttr      string          `yaml:"groups_attr"`      // optional, e.g. memberOf
	GroupSearch     LDAPGroupSearch `yaml:"group_search"`     // optional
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
