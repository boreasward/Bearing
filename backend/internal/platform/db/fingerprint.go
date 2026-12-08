package db

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Fingerprint says which database conn is on: two processes with the same value read and write the same one. It is
// made of the database (name and oid) and the server (port and start time), not of the address used to reach it, and
// carries no credential.
func Fingerprint(conn *gorm.DB) (string, error) {
	var name, port, started, oid string
	err := conn.Raw("SELECT current_database()::text, current_setting('port'), "+
		"extract(epoch from pg_postmaster_start_time())::text, "+
		"(SELECT oid::text FROM pg_database WHERE datname = current_database())").Row().Scan(&name, &port, &started, &oid)
	if err != nil {
		return "", fmt.Errorf("database fingerprint: %w", err)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(name+"|"+port+"|"+started+"|"+oid))), nil
}

// DBID is GET /internal/dbid: which database the service is on, for the daily job to compare with its own. open gives
// the service's connection.
func DBID(open func() (*gorm.DB, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		conn, err := open()
		var fingerprint string
		if err == nil {
			fingerprint, err = Fingerprint(conn.WithContext(c.Request.Context()))
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "dbid: %v\n", err)
			pyapi.Write(c, http.StatusServiceUnavailable, map[string]any{"error": "database_unavailable"})
			return
		}
		pyapi.OK(c, map[string]any{"fingerprint": fingerprint})
	}
}
