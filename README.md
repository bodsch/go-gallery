# simple Gallery in go

```bash
bin/gallery --help
gallery

Usage:
  gallery -config config.yaml
  gallery -version
  gallery -config-dump
  gallery -help

Flags:
  -config         Pfad zur YAML-Konfiguration (default "config.yaml")
  -version        Version ausgeben und beenden
  -config-dump    vollständige Beispiel-Konfiguration auf stdout
  -help           Kurzhilfe anzeigen
```


## Features
- Alben (öffentlich, login-pflichtig, gruppen-/userbasiert)
- Zwei Auth-Backends: LDAP und htpasswd (kombinierbar)
- Sessions mit Idle-Timeout, Rolling-Session, CSRF-geschützter Login
- Thumbnails mit Worker-Pool, zentralem Cache, TTL/LRU-Janitor, Prewarm
- Lazy-Loading (HTML-Fragment + `X-Next-URL`)
- Prometheus-Metriken, Health-/Ready-Checks
- Security-Header (CSP, nosniff, frame-ancestors, …)

### Endpunkte

- GET / Index, sichtbare Alben
- GET /album/<key> Album-Ansicht, Query: page, per, fragment=1
- GET /files/<album>/<rel> Originaldatei
- GET /thumbs/<album>/<rel>.jpg Thumbnail (on-demand + Cache)
- GET|POST /login CSRF-geschützt
- GET /logout
- GET /metrics Prometheus
- GET /healthz Liveness
- GET /readyz Readiness
- GET /debug/albums, GET /debug/render/<tpl> Debug

### Metriken

Namen beginnen i.d.R. mit `gallery_`.

*_http_requests_total{method,path,status}
*_login_attempts_total{result} (ok|invalid|csrf|ratelimit|error)
*_auth_backend_total{backend,result} (htpasswd|ldap, ok|nomatch|error)
*_visible_albums (gauge)
*_active_sessions (gauge)
*_thumbs_cache_hits_total
*_thumbs_build_total{result} (ok|error)
*_thumbs_building (gauge)

Cache: *_cache_info{dir}, *_cache_files, *_cache_size_bytes, *_cache_evictions_total{reason}, *_cache_janitor_runs_total

LDAP: *_ldap_binds_total{result}

### Reverse Proxy (nginx)

```yaml
location / {
  proxy_pass http://127.0.0.1:8088;
  proxy_set_header X-Forwarded-Proto https;
  proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  proxy_set_header Host $host;
}
```


## config

```yaml
server: {}
thumbnails: {}
session: {}
authentication:
  htpasswd: {}
  ldpa: {}
albums: []
```

### server

```yaml
server:
  addr: ":8080"
  root: "/usr/share/wallpapers"            # absolute Pfad zu deinem Bilder-Root
  log_level: "debug"              # info | debug
  log_format: json     # oder text
  reload: true
  secret: "change-me-32bytes-min" # HMAC-Secret für Session-Cookie
  cookie_name: "gal_sess"
  title: "Meine Galerie"
  per_page: 20
  metrics_addr: "127.0.0.0:9099"   # Prometheus unter /metrics
```

### thumbnails

```yaml
thumbnails:
  cache:
    dir: "/var/cache/gallery/thumbs"
    ttl: "12h"
    max_size: "10MiB"
  janitor_interval: "15m"
  prewarm:
    enabled: true
    per_album: 24
    total: 0
    recursive: true
    delay: "10s"
```

### session

```yaml
session:
  max_age: "12h"
  idle_timeout: "45m"
  renew_before: "10m"
  rolling_idle: true
```

### authentication

```yaml
authentication:
  htpasswd:
    path: /path/to/htpasswd
  ldap:
    addr: "ldap://127.0.0.1:389"    # glauth kompatibel
    starttls: false
    insecure_skip_verify: false
    user_dn_template: "uid=%s,ou=people,dc=example,dc=org"
    groups_attr: ""                  # optional, z.B. "memberOf"
    group_search:
      base_dn: "ou=groups,dc=example,dc=org"
      filter_tpl: "(&(objectClass=posixGroup)(|(memberUid=%s)(uniqueMember=cn=%s,ou=groups,dc=example,dc=org)))"
      name_attr: "ou"
```

### albums

```yaml
albums:
  - key: "urlaub24"
    name: "Urlaub 2024"
    dir: "urlaub2024"
    public: true

  - key: "familie"
    name: "Familie"
    dir: "familie"
    public: false
    require_login: true

  - key: "intern"
    name: "Intern"
    dir: "intern"
    public: false
    require_groups: ["admins","family"]
```







## build

```bash
export GOPATH="$HOME/src/go"
export GOMODCACHE=$GOPATH/pkg/mod
```

```bash
make

ls -1 bin/
gallery

bin/gallery -config config.yaml
```

or 

```bash
make release
>> build linux/amd64
>> build linux/arm64
>> build darwin/amd64
>> build darwin/arm64

ls -1 dist/
gallery_darwin_amd64
gallery_darwin_arm64
gallery_linux_amd64
gallery_linux_arm64
```
