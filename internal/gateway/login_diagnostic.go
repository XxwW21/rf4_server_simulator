//go:build rf4logindiag

package gateway

import "net/http"

// DiagnosticHandler exposes the real login routing to the isolated diagnostic build.
func (s *LoginServer) DiagnosticHandler() http.Handler {
	return s.handler
}
