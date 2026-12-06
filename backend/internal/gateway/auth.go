package gateway

import (
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// This file mirrors investment_assistant/api/auth.py.

const challenge = `Basic realm="Hermes Investment Assistant"`

// basicAuth lets everything through when no password is configured. The header itself is left on the request: the
// proxy forwards it, so the browser authenticates once and the Python service accepts the same credentials.
func basicAuth(s config.ServerConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		if authorized(s, c.GetHeader("Authorization")) {
			return
		}
		c.Header("WWW-Authenticate", challenge)
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
	}
}

func authorized(s config.ServerConfig, header string) bool {
	if s.Password == "" {
		return true
	}
	encoded, found := strings.CutPrefix(header, "Basic ")
	if !found {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return false
	}
	user, password, found := strings.Cut(string(decoded), ":")
	if !found {
		return false
	}
	userOK := subtle.ConstantTimeCompare([]byte(user), []byte(s.User))
	passwordOK := subtle.ConstantTimeCompare([]byte(password), []byte(s.Password))
	return userOK&passwordOK == 1
}

// ResolveBindHost refuses to expose the gateway publicly without opting in and setting a password.
func ResolveBindHost(s config.ServerConfig) (string, error) {
	switch s.Host {
	case "127.0.0.1", "localhost", "::1":
		return s.Host, nil
	}
	if !s.AllowPublic {
		return "", fmt.Errorf("Refusing to bind dashboard to public host '%s'. "+
			"Set HERMES_DASHBOARD_ALLOW_PUBLIC=1 to opt in (and front it with TLS).", s.Host)
	}
	if s.Password == "" {
		return "", fmt.Errorf("Refusing to bind dashboard to public host '%s' without auth. "+
			"Set SERVER_PWD (or HERMES_DASHBOARD_PASSWORD) first.", s.Host)
	}
	return s.Host, nil
}
