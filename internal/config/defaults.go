package config

func DefaultConfigYAML() string {
	return `# example config.yaml

server:
  addr: ":8088"
  root: "/data/pics"
  log_level: "info"          # info|debug
  log_format: "json"         # json|text
  secret: "change-me-32bytes-min"
  cookie_name: "gal_sess"
  title: "Meine Galerie"
  per_page: 24
  metrics_addr: "127.0.0.1:9099"

thumbnails:
  cache:
    dir: "/var/cache/gallery/thumbs"
    ttl: "12h"
    max_size: "10GiB"
  janitor_interval: "15m"
  prewarm:
    enabled: true
    per_album: 24
    total: 0
    recursive: true
    delay: "10s"

session:
  max_age: "12h"
  idle_timeout: "45m"
  renew_before: "10m"
  rolling_idle: true

authentication:
  htpasswd:
    path: "/etc/gallery/htpasswd"
  ldap:
    addr: "ldap://127.0.0.1:389"
    user_dn_template: "cn=%s,ou=users,dc=example,dc=org"
    group_search:
      base_dn: "dc=example,dc=org"
      filter_tpl: "(&(objectClass=posixGroup)(|(memberUid=%s)(uniqueMember=cn=%s,ou=users,dc=example,dc=org)))"
      name_attr: "cn"

albums:
  - key: "public"
    name: "Public"
    dir: "public"
    public: true

  - key: "private"
    name: "Private"
    dir: "private"
    public: false
    require_login: true
    require_groups: ["admins"]
    allow_users: ["alice"]
`
}
