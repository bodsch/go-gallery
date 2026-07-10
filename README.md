# simple Gallery in go

```bash
bin/gallery --help
gallery

Usage:
  gallery -config config.yaml
  gallery -config config.yaml -config-check
  gallery -version
  gallery -config-dump
  gallery -help

Flags:
  -config         Pfad zur YAML-Konfiguration (default "config.yaml")
  -config-check   Konfiguration laden und validieren, dann beenden (Exit 0 = ok)
  -version        Version ausgeben und beenden
  -config-dump    vollständige Beispiel-Konfiguration auf stdout
  -help           Kurzhilfe anzeigen
```


## Features
- Alben (öffentlich, login-pflichtig, gruppen-/userbasiert)
- Zwei Auth-Backends: LDAP und htpasswd (kombinierbar)
- Sessions mit Idle-Timeout, Rolling-Session, CSRF-geschütztem Login
- Thumbnails mit Worker-Pool, zentralem Cache, TTL/LRU-Janitor, Prewarm
- Lazy-Loading (HTML-Fragment + `X-Next-URL`)
- Prometheus-Metriken, Health-/Ready-Checks
- Security-Header (CSP, nosniff, frame-ancestors, …)
- Secrets extern bereitstellbar (Datei oder Umgebungsvariable, kein Klartext nötig)
- Konfiguration zur Laufzeit neu ladbar (SIGHUP)

### Endpunkte

- GET / Index, sichtbare Alben
- GET /album/<key> Album-Ansicht, Query: page, per, fragment=1
- GET /files/<album>/<rel> Originaldatei
- GET /thumbs/<album>/<rel>.jpg Thumbnail (on-demand + Cache)
- GET|POST /login CSRF-geschützt
- GET /logout
- GET /metrics Prometheus (auf `metrics_addr`, eigener Port)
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

```nginx
location / {
  proxy_pass http://127.0.0.1:8088;
  proxy_set_header X-Forwarded-Proto https;
  proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
  proxy_set_header Host $host;
}
```

Damit `X-Forwarded-For` zur Client-IP-Ermittlung (Rate-Limit) ausgewertet wird,
muss `server.trust_proxy_headers: true` gesetzt sein. Nur aktivieren, wenn der
Dienst hinter einem vertrauenswürdigen Reverse-Proxy läuft, der den Header selbst
setzt/überschreibt — andernfalls ist er fälschbar.


## config

```yaml
server: {}
thumbnails: {}
session: {}
authentication:
  htpasswd: {}
  ldap: {}
albums: []
```

Die Konfiguration wird beim Start **streng** geprüft: unbekannte Felder,
ungültige Zeit-/Größenangaben (z. B. `ttl: "12x"`), unbekannte `log_level`/
`log_format` sowie aus `server.root` ausbrechende Album-Pfade (`../…`) führen zu
einem harten Fehler. Ein `SIGHUP` lädt die Datei erneut und validiert sie; bei
Fehlern bleibt die laufende Konfiguration unverändert.

Die Prüfung lässt sich ohne Serverstart separat ausführen — geeignet für CI oder
als Vorabprüfung vor einem Reload:

```bash
gallery -config config.yaml -config-check
# config OK: config.yaml            (Exit 0)
# config check failed (…): …        (Exit 1)
```

### server

```yaml
server:
  addr: ":8088"
  root: "/usr/share/wallpapers"     # absoluter Pfad zu deinem Bilder-Root
  log_level: "info"                 # debug | info | warn | error
  log_format: "json"                # json | text
  secret: "change-me-32bytes-min"   # HMAC-Secret für Session-Cookie; >= 16 Bytes (32+ empfohlen)
  cookie_name: "gal_sess"
  title: "Meine Galerie"
  per_page: 20                      # 1..200
  metrics_addr: "127.0.0.1:9099"    # Prometheus unter /metrics; leer = deaktiviert
  base_path: ""                     # z. B. "/gallery", wenn unter Unterpfad betrieben
  trust_proxy_headers: false        # X-Forwarded-For auswerten (nur hinter vertrauenswürdigem Proxy)
```

### Secrets extern bereitstellen

`server.secret` und `authentication.ldap.bind_password` müssen nicht im Klartext
in der YAML stehen. Beide werden nach folgender Reihenfolge aufgelöst (höchste
Priorität zuerst); eine explizit gesetzte, aber unlesbare Quelle ist ein harter
Fehler (kein stiller Rückfall):

| Priorität | `secret` | `bind_password` |
|-----------|----------|-----------------|
| 1. Datei via Env | `GALLERY_SECRET_FILE` | `GALLERY_LDAP_BIND_PASSWORD_FILE` |
| 2. Wert via Env  | `GALLERY_SECRET` | `GALLERY_LDAP_BIND_PASSWORD` |
| 3. Datei via Config | `server.secret_file` | `…ldap.bind_password_file` |
| 4. Inline (Klartext) | `server.secret` | `…ldap.bind_password` |

Aus einer Secret-Datei wird ein abschließender Zeilenumbruch entfernt; sonstige
Zeichen bleiben unverändert. Da die Auflösung bei jedem Reload erneut erfolgt,
wird eine rotierte Secret-Datei per `SIGHUP` übernommen.

```bash
# 12-Factor / Container
GALLERY_SECRET="…32+ Bytes…" gallery -config config.yaml

# Docker-/Kubernetes-Secret (gemountete Datei)
GALLERY_SECRET_FILE=/run/secrets/gallery_secret gallery -config config.yaml
```

```yaml
# systemd / Ansible: Pfad in der Config
server:
  secret_file: "/etc/gallery/secret"
```

### thumbnails

```yaml
thumbnails:
  cache:
    dir: "/var/cache/gallery/thumbs"
    ttl: "12h"                      # 30d | 720h | "" = aus
    max_size: "10MiB"               # 10GiB | 500MB | 0 = unbegrenzt
  janitor_interval: "15m"
  prewarm:
    enabled: true
    per_album: 24
    total: 0                        # 0 = kein globales Limit
    recursive: true
    delay: "10s"
```

### session

```yaml
session:
  max_age: "12h"
  idle_timeout: "45m"
  renew_before: "10m"
  rolling_idle: true                # Standard: true; für festes Idle-Fenster explizit false
```

### authentication

```yaml
authentication:
  htpasswd:
    path: /path/to/htpasswd
  ldap:
    addr: "ldap://127.0.0.1:389"    # glauth-kompatibel
    start_tls: false                # empfohlen: true, sonst Zugangsdaten im Klartext
    insecure_skip_verify: false     # true deaktiviert TLS-Zertifikatsprüfung (MITM-Risiko)
    user_dn_template: "uid=%s,ou=people,dc=example,dc=org"
    groups_attr: ""                 # optional, z. B. "memberOf"
    group_search:
      base_dn: "ou=groups,dc=example,dc=org"
      filter_tpl: "(&(objectClass=posixGroup)(|(memberUid=%s)(uniqueMember=cn=%s,ou=groups,dc=example,dc=org)))"
      name_attr: "ou"
    # optionaler Service-Bind; Passwort extern bereitstellbar (siehe "Secrets extern bereitstellen")
    # bind_dn: "cn=service,dc=example,dc=org"
    # bind_password_file: "/run/secrets/gallery_ldap_bind"
```

### albums

`dir` ist relativ zu `server.root`; absolute Pfade oder `../`-Ausbrüche werden
abgelehnt.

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
    require_groups: ["admins", "family"]
    allow_users: ["alice"]          # Whitelist einzelner User (Vorrang vor Gruppen)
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
