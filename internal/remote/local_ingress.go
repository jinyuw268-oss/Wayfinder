package remote

import (
	"context"
	"net/http"
)

type verifiedLocalIngressKey struct{}

// ServeAuthenticatedLocalIngress is called only after the listener verified
// the configured Unix peer. This context marker is never a wire header.
func ServeAuthenticatedLocalIngress(next http.Handler, w http.ResponseWriter, r *http.Request) {
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), verifiedLocalIngressKey{}, true)))
}

func (s *Server) acceptLocalIngress(r *http.Request) bool {
	return r.Context().Value(verifiedLocalIngressKey{}) == true
}
