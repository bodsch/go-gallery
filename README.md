# simple Gallery in go



## build

```bash
export GOPATH="$HOME/src/go"
export GOMODCACHE=$GOPATH/pkg/mod

make

bin/gallery -config config.yaml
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






