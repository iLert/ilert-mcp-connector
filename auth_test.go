package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAuthMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	previous := authToken
	authToken = "s3cret-token"
	t.Cleanup(func() { authToken = previous })

	router := gin.New()
	router.Use(AuthMiddleware())
	router.GET("/protected", func(c *gin.Context) { c.Status(http.StatusOK) })

	tests := []struct {
		name   string
		header string
		want   int
	}{
		{"missing header", "", http.StatusUnauthorized},
		{"wrong token", "Bearer wrong", http.StatusUnauthorized},
		{"token prefix only", "Bearer s3cret", http.StatusUnauthorized},
		{"token with extra suffix", "Bearer s3cret-token-extra", http.StatusUnauthorized},
		{"lowercase bearer scheme is not stripped", "bearer s3cret-token", http.StatusUnauthorized},
		{"bearer token", "Bearer s3cret-token", http.StatusOK},
		{"bearer token with surrounding spaces", "  Bearer   s3cret-token  ", http.StatusOK},
		{"raw token", "s3cret-token", http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/protected", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != tt.want {
				t.Fatalf("Authorization %q: got status %d, want %d", tt.header, w.Code, tt.want)
			}
		})
	}
}
