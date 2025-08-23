package web

import "errors"

// ErrAuthDisabled signalisiert, dass keine Authentifizierung verfügbar ist.
// Wird von NoAuth.Authenticate zurückgegeben.
var ErrAuthDisabled = errors.New("auth disabled")
