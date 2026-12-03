package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestPublicReadMiddlewareProtectsDelete is the release-endpoint auth contract:
// a private DELETE is reachable ONLY with the bearer token. A signed public URL
// grants GET for one object and must never authorize a deletion.
func TestPublicReadMiddlewareProtectsDelete(t *testing.T) {
	const token = "private-token"
	const secret = "0123456789abcdef0123456789abcdef"
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	handler := publicReadMiddleware(token, secret, next)

	cases := []struct {
		name    string
		request *http.Request
		want    int
	}{
		{
			name:    "no credentials",
			request: httptest.NewRequest(http.MethodDelete, "/objects/"+"aa", nil),
			want:    http.StatusUnauthorized,
		},
		{
			name:    "signed public URL is GET-only",
			request: httptest.NewRequest(http.MethodDelete, "/objects/aa?expires=9999999999&sig=deadbeef", nil),
			want:    http.StatusUnauthorized,
		},
		{
			name: "valid bearer token",
			request: func() *http.Request {
				req := httptest.NewRequest(http.MethodDelete, "/objects/aa", nil)
				req.Header.Set("Authorization", "Bearer "+token)
				return req
			}(),
			want: http.StatusNoContent,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, tc.request)
			if recorder.Code != tc.want {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.want)
			}
		})
	}
}
