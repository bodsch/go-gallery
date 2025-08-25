// Package config lädt/prüft die YAML-Konfiguration.
//
// Kernbereiche:
//
//	server: addr, root, log_level|format, secret, cookie_name, title, per_page, metrics_addr
//	thumbnails: cache{dir,ttl,max_size}, janitor_interval, prewarm{enabled,per_album,total,recursive,delay}
//	session: max_age, idle_timeout, renew_before, rolling_idle
//	authentication: htpasswd{path}, ldap{addr, user_dn_template, group_search{base_dn, filter_tpl, name_attr}}
//	albums: [ { key, name, dir, public, require_login, require_groups[], allow_users[] } ]
//
// Convenience-Getter konvertieren Strings nach time.Duration oder Bytes.
// Validate() prüft Minimalanforderungen (z.B. server.root, secret).
package config
