package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// writeConfig writes content to a temporary config file and returns its path.
// The file lives in t.TempDir() and is cleaned up automatically.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// baseConfig returns a minimal, valid YAML config using root as server.root.
// Individual tests override single fields by string replacement or by appending.
func baseConfig(root string) string {
	return fmt.Sprintf(`
server:
  addr: ":8088"
  root: %q
  secret: "0123456789abcdef0123"
  log_level: "info"
  log_format: "json"
  per_page: 20

thumbnails:
  cache:
    ttl: "12h"
    max_size: "1MiB"
  janitor_interval: "15m"
  prewarm:
    enabled: true
    delay: "10s"

session:
  max_age: "12h"
  idle_timeout: "45m"
  renew_before: "10m"

albums:
  - key: "pub"
    name: "Public"
    dir: "pub"
    public: true
`, root)
}

// TestDefaultConfigYAML_Valid guards that the bundled example configuration
// (emitted by -config-dump) always parses and validates. It catches typos
// introduced when editing defaults.go.
func TestDefaultConfigYAML_Valid(t *testing.T) {
	path := writeConfig(t, DefaultConfigYAML())

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(DefaultConfigYAML): %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate(DefaultConfigYAML): %v", err)
	}
}

func TestLoadAndValidate_Valid(t *testing.T) {
	root := t.TempDir()
	path := writeConfig(t, baseConfig(root))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: unexpected error: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: unexpected error: %v", err)
	}
	if cfg.Server.Root != root {
		t.Errorf("root = %q, want %q", cfg.Server.Root, root)
	}
	if cfg.ThumbTTL() == 0 {
		t.Errorf("ThumbTTL = 0, want > 0")
	}
	if cfg.ThumbMaxBytes() != 1024*1024 {
		t.Errorf("ThumbMaxBytes = %d, want %d", cfg.ThumbMaxBytes(), 1024*1024)
	}
}

// TestRollingIdle_Default guards that an unset rolling_idle defaults to true.
func TestRollingIdle_Default(t *testing.T) {
	root := t.TempDir()
	path := writeConfig(t, baseConfig(root))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.SessionRolling() {
		t.Errorf("SessionRolling() = false, want true (default when unset)")
	}
}

// rollingIdleConfig returns a valid config with an explicit rolling_idle value.
func rollingIdleConfig(root string, rolling bool) string {
	return fmt.Sprintf(`
server: {root: %q, secret: "0123456789abcdef0123"}
session: {idle_timeout: "45m", rolling_idle: %t}
albums: [{key: "p", name: "P", dir: "p", public: true}]
`, root, rolling)
}

// TestRollingIdle_ExplicitFalse is a regression test: previously normalize()
// forced rolling_idle back to true, so "rolling_idle: false" was impossible.
func TestRollingIdle_ExplicitFalse(t *testing.T) {
	root := t.TempDir()
	path := writeConfig(t, rollingIdleConfig(root, false))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SessionRolling() {
		t.Errorf("SessionRolling() = true, want false (explicitly set)")
	}
}

func TestRollingIdle_ExplicitTrue(t *testing.T) {
	root := t.TempDir()
	path := writeConfig(t, rollingIdleConfig(root, true))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.SessionRolling() {
		t.Errorf("SessionRolling() = false, want true (explicitly set)")
	}
}

// TestValidate_InvalidDurationsAndSizes ensures typos in string-based duration
// and size fields are rejected instead of being silently parsed to 0. Each case
// injects exactly one invalid value into an otherwise valid config.
func TestValidate_InvalidDurationsAndSizes(t *testing.T) {
	cases := []struct {
		name    string
		content string // %q placeholder for server.root
	}{
		{
			name: "ttl",
			content: `
server: {root: %q, secret: "0123456789abcdef0123"}
thumbnails:
  cache: {ttl: "12x", max_size: "1MiB"}
albums: [{key: "p", name: "P", dir: "p", public: true}]`,
		},
		{
			name: "max_size",
			content: `
server: {root: %q, secret: "0123456789abcdef0123"}
thumbnails:
  cache: {ttl: "12h", max_size: "10GBB"}
albums: [{key: "p", name: "P", dir: "p", public: true}]`,
		},
		{
			name: "janitor_interval",
			content: `
server: {root: %q, secret: "0123456789abcdef0123"}
thumbnails: {janitor_interval: "nope"}
albums: [{key: "p", name: "P", dir: "p", public: true}]`,
		},
		{
			name: "session_max_age",
			content: `
server: {root: %q, secret: "0123456789abcdef0123"}
session: {max_age: "abc"}
albums: [{key: "p", name: "P", dir: "p", public: true}]`,
		},
		{
			name: "session_idle",
			content: `
server: {root: %q, secret: "0123456789abcdef0123"}
session: {idle_timeout: "5min"}
albums: [{key: "p", name: "P", dir: "p", public: true}]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := writeConfig(t, fmt.Sprintf(tc.content, root))

			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load: unexpected error: %v", err)
			}
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate: expected error for invalid %s, got nil", tc.name)
			}
		})
	}
}

func TestValidate_InvalidLogLevel(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
  log_level: "verbose"
albums:
  - {key: "p", name: "P", dir: "p", public: true}
`, root)
	path := writeConfig(t, content)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate: expected error for invalid log_level, got nil")
	}
}

func TestValidate_InvalidLogFormat(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
  log_format: "xml"
albums:
  - {key: "p", name: "P", dir: "p", public: true}
`, root)
	path := writeConfig(t, content)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate: expected error for invalid log_format, got nil")
	}
}

// TestValidate_LogLevelCaseInsensitive verifies uppercase values are accepted
// and normalized to lowercase.
func TestValidate_LogLevelCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
  log_level: "INFO"
  log_format: "JSON"
albums:
  - {key: "p", name: "P", dir: "p", public: true}
`, root)
	path := writeConfig(t, content)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: unexpected error: %v", err)
	}
	if cfg.Server.LogLevel != "info" {
		t.Errorf("log_level = %q, want normalized %q", cfg.Server.LogLevel, "info")
	}
	if cfg.Server.LogFormat != "json" {
		t.Errorf("log_format = %q, want normalized %q", cfg.Server.LogFormat, "json")
	}
}

// TestValidate_AlbumDirTraversal rejects album dirs that escape server.root.
func TestValidate_AlbumDirTraversal(t *testing.T) {
	cases := []struct {
		name string
		dir  string
	}{
		{"parent", "../etc"},
		{"deep_parent", "a/../../etc"},
		{"absolute", "/etc/passwd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
albums:
  - key: "bad"
    name: "Bad"
    dir: %q
    public: true
`, root, tc.dir)
			path := writeConfig(t, content)

			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate: expected traversal error for dir %q, got nil", tc.dir)
			}
		})
	}
}

// TestValidate_AlbumDirNested accepts legitimate nested relative dirs.
func TestValidate_AlbumDirNested(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
albums:
  - key: "n"
    name: "Nested"
    dir: "sub/dir"
    public: true
`, root)
	path := writeConfig(t, content)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: unexpected error for nested dir: %v", err)
	}
}

// TestLoad_UnknownField ensures KnownFields(true) rejects typos in keys.
func TestLoad_UnknownField(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
  bogus_field: true
`, root)
	path := writeConfig(t, content)

	if _, err := Load(path); err == nil {
		t.Fatal("Load: expected error for unknown field, got nil")
	}
}

// TestLDAPAliasMerge verifies alias options activate their canonical counterpart.
func TestLDAPAliasMerge(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
authentication:
  ldap:
    addr: "ldap://127.0.0.1:389"
    starttls: true
    skip_verify: true
    user_dn_template: "uid=%%s,ou=people,dc=example,dc=org"
albums:
  - {key: "p", name: "P", dir: "p", public: true}
`, root)
	path := writeConfig(t, content)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Authentication.LDAP.StartTLS {
		t.Error("StartTLS = false, want true (merged from starttls alias)")
	}
	if !cfg.Authentication.LDAP.InsecureSkipVerify {
		t.Error("InsecureSkipVerify = false, want true (merged from skip_verify alias)")
	}
}

// secretlessConfig returns a valid config that carries NO inline secret, so the
// value must come from an external source. Optional extra lines (e.g. secret_file)
// are appended under the server block.
func secretlessConfig(root string, serverExtra string) string {
	return fmt.Sprintf(`
server:
  root: %q
%s
albums:
  - {key: "p", name: "P", dir: "p", public: true}
`, root, serverExtra)
}

func TestResolveSecret_FromEnv(t *testing.T) {
	root := t.TempDir()
	t.Setenv(envSecret, "env-secret-0123456789")
	path := writeConfig(t, secretlessConfig(root, ""))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if cfg.Server.Secret != "env-secret-0123456789" {
		t.Errorf("secret = %q, want value from %s", cfg.Server.Secret, envSecret)
	}
}

func TestResolveSecret_FromEnvFile(t *testing.T) {
	root := t.TempDir()
	secretPath := filepath.Join(t.TempDir(), "secret")
	// Trailing newline must be stripped.
	if err := os.WriteFile(secretPath, []byte("file-secret-0123456789\n"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	t.Setenv(envSecretFile, secretPath)
	path := writeConfig(t, secretlessConfig(root, ""))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Secret != "file-secret-0123456789" {
		t.Errorf("secret = %q, want file contents without trailing newline", cfg.Server.Secret)
	}
}

func TestResolveSecret_FromConfigFile(t *testing.T) {
	root := t.TempDir()
	secretPath := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretPath, []byte("cfgfile-secret-0123456789"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	path := writeConfig(t, secretlessConfig(root, fmt.Sprintf("  secret_file: %q", secretPath)))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Secret != "cfgfile-secret-0123456789" {
		t.Errorf("secret = %q, want value from secret_file", cfg.Server.Secret)
	}
}

// TestResolveSecret_Precedence verifies env > config-file > inline.
func TestResolveSecret_Precedence(t *testing.T) {
	root := t.TempDir()
	secretPath := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretPath, []byte("from-config-file-0123456789"), 0o600); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	t.Setenv(envSecret, "from-env-0123456789")

	content := fmt.Sprintf(`
server:
  root: %q
  secret: "inline-secret-0123456789"
  secret_file: %q
albums:
  - {key: "p", name: "P", dir: "p", public: true}
`, root, secretPath)
	path := writeConfig(t, content)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Secret != "from-env-0123456789" {
		t.Errorf("secret = %q, want env to win over config-file and inline", cfg.Server.Secret)
	}
}

// TestResolveSecret_EmptyEnvIgnored ensures an empty env var falls through to
// the inline value instead of clobbering it.
func TestResolveSecret_EmptyEnvIgnored(t *testing.T) {
	root := t.TempDir()
	t.Setenv(envSecret, "")
	path := writeConfig(t, secretlessConfig(root, `  secret: "inline-secret-0123456789"`))

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Secret != "inline-secret-0123456789" {
		t.Errorf("secret = %q, want inline value (empty env ignored)", cfg.Server.Secret)
	}
}

// TestResolveSecret_MissingFile_Error ensures an explicit but unreadable file
// source is a hard error rather than a silent fallback.
func TestResolveSecret_MissingFile_Error(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	path := writeConfig(t, secretlessConfig(root, fmt.Sprintf("  secret_file: %q", missing)))

	if _, err := Load(path); err == nil {
		t.Fatal("Load: expected error for missing secret_file, got nil")
	}
}

func TestResolveBindPassword_FromEnv(t *testing.T) {
	root := t.TempDir()
	t.Setenv(envLDAPBindPassword, "ldap-bind-pw")
	content := fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
authentication:
  ldap:
    addr: "ldap://127.0.0.1:389"
    user_dn_template: "uid=%%s,ou=people,dc=example,dc=org"
    bind_dn: "cn=service,dc=example,dc=org"
albums:
  - {key: "p", name: "P", dir: "p", public: true}
`, root)
	path := writeConfig(t, content)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Authentication.LDAP.BindPassword != "ldap-bind-pw" {
		t.Errorf("bind_password = %q, want value from %s", cfg.Authentication.LDAP.BindPassword, envLDAPBindPassword)
	}
}

func TestValidate_RequiredFields(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name    string
		content string
	}{
		{
			name: "missing_root",
			content: `
server:
  secret: "0123456789abcdef0123"
`,
		},
		{
			name: "missing_secret",
			content: fmt.Sprintf(`
server:
  root: %q
`, root),
		},
		{
			name: "short_secret",
			content: fmt.Sprintf(`
server:
  root: %q
  secret: "tooshort"
`, root),
		},
		{
			name: "duplicate_album_key",
			content: fmt.Sprintf(`
server:
  root: %q
  secret: "0123456789abcdef0123"
albums:
  - {key: "dup", name: "A", dir: "a", public: true}
  - {key: "dup", name: "B", dir: "b", public: true}
`, root),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeConfig(t, tc.content)
			cfg, err := Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate: expected error for %s, got nil", tc.name)
			}
		})
	}
}
