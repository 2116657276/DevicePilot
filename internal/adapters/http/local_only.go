package httpadapter

import (
	"net"
	"net/http"

	"github.com/2116657276/DevicePilot/internal/domain"
)

// requireLoopback keeps operational endpoints off the public API surface.
// The local-native runtime has no proxy trust model, so forwarded headers are
// deliberately ignored and only the TCP peer address is authoritative.
func requireLoopback(w http.ResponseWriter, r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if address := net.ParseIP(host); address != nil && address.IsLoopback() {
			return true
		}
	}
	writeAppError(w, r, domain.ErrNotFound)
	return false
}
