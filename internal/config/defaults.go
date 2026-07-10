package config

func DefaultConfigYAML() string {
	return `# example config.yaml

server:
  addr: ":8088"
  root: "/data/pics"
  log_level: "info"          # info|debug
  log_format: "json"         # json|text
  secret: "change-me-32bytes-min"   # HMAC-Schluessel der Session-Cookies; >= 16 Bytes (32+ empfohlen)
  # Secret extern bereitstellen (empfohlen) statt inline:
  #   secret_file: "/run/secrets/gallery_secret"
  # oder via Umgebung: GALLERY_SECRET bzw. GALLERY_SECRET_FILE
  # Reihenfolge: GALLERY_SECRET_FILE > GALLERY_SECRET > secret_file > secret
  cookie_name: "gal_sess"
  title: "Meine Galerie"
  per_page: 24
  metrics_addr: "127.0.0.1:9099"
  trust_proxy_headers: false        # nur true, wenn hinter vertrauenswuerdigem Reverse-Proxy (X-Forwarded-For)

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
    start_tls: true               # empfohlen: sonst werden Zugangsdaten im Klartext uebertragen
    insecure_skip_verify: false   # true deaktiviert die TLS-Zertifikatspruefung (MITM-Risiko)
    user_dn_template: "cn=%s,ou=users,dc=example,dc=org"
    # Optionaler Service-Bind; Passwort extern bereitstellbar:
    #   bind_dn: "cn=service,dc=example,dc=org"
    #   bind_password_file: "/run/secrets/gallery_ldap_bind"
    # oder via Umgebung: GALLERY_LDAP_BIND_PASSWORD bzw. GALLERY_LDAP_BIND_PASSWORD_FILE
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
