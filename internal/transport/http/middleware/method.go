package middleware

import "net/http"

// otherMethod stands for every method that is not a standard one.
const otherMethod = "other"

// BoundMethod renames a method that is not a standard one to "other" before
// anything else sees the request. A method is any token the caller likes, up
// to the header limit, and metric labels, logs and traces would keep it
// (ADR-044). It wraps the whole handler so that no later reader can miss it.
func BoundMethod(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
			http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
		default:
			r = r.WithContext(r.Context())
			r.Method = otherMethod
		}
		next.ServeHTTP(w, r)
	})
}
