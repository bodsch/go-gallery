package web

import (
	"net/http"
)

type SecurityOpts struct {
	// Vollständige CSP. Wenn leer, wird eine sichere Default-CSP gesetzt.
	CSP string

	// Optional overrides. Leerlassen für Defaults.
	ReferrerPolicy    string // default: strict-origin-when-cross-origin
	XFrameOptions     string // default: DENY
	PermissionsPolicy string // default: geolocation=(), microphone=(), camera=(), browsing-topics=()
	COOP              string // Cross-Origin-Opener-Policy, default: same-origin
	CORP              string // Cross-Origin-Resource-Policy, default: same-origin
	NoSniff           *bool  // default: true
}

// WithSecurityHeaders setzt gängige Sicherheits-Header.
// Keine HSTS hier, da Service hinter Proxy ohne TLS läuft.
func WithSecurityHeaders(next http.Handler, opts SecurityOpts) http.Handler {
	// Defaults
	csp := opts.CSP
	if csp == "" {
		// Script/Style inline erlaubt, da Templates Inline-JS/-CSS nutzen.
		csp = "" +
			"default-src 'self'; " +
			"base-uri 'self'; " +
			"object-src 'none'; " +
			"frame-ancestors 'none'; " +
			"form-action 'self'; " +
			"script-src 'self' 'unsafe-inline'; " +
			"style-src 'self' 'unsafe-inline'; " +
			"img-src 'self' data: blob:; " +
			"connect-src 'self'"
	}
	ref := opts.ReferrerPolicy
	if ref == "" {
		ref = "strict-origin-when-cross-origin"
	}
	xfo := opts.XFrameOptions
	if xfo == "" {
		xfo = "DENY"
	}
	perm := opts.PermissionsPolicy
	if perm == "" {
		perm = "geolocation=(), microphone=(), camera=(), browsing-topics=()"
	}
	coop := opts.COOP
	if coop == "" {
		coop = "same-origin"
	}
	corp := opts.CORP
	if corp == "" {
		corp = "same-origin"
	}
	nosniff := true
	if opts.NoSniff != nil {
		nosniff = *opts.NoSniff
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()

		// Setze nur, wenn nicht bereits gesetzt.
		if h.Get("Content-Security-Policy") == "" {
			h.Set("Content-Security-Policy", csp)
		}
		if h.Get("Referrer-Policy") == "" {
			h.Set("Referrer-Policy", ref)
		}
		if nosniff && h.Get("X-Content-Type-Options") == "" {
			h.Set("X-Content-Type-Options", "nosniff")
		}
		if h.Get("X-Frame-Options") == "" {
			h.Set("X-Frame-Options", xfo)
		}
		if h.Get("Permissions-Policy") == "" {
			h.Set("Permissions-Policy", perm)
		}
		if h.Get("Cross-Origin-Opener-Policy") == "" {
			h.Set("Cross-Origin-Opener-Policy", coop)
		}
		if h.Get("Cross-Origin-Resource-Policy") == "" {
			h.Set("Cross-Origin-Resource-Policy", corp)
		}

		next.ServeHTTP(w, r)
	})
}
