package persistence

import (
	"strings"
	"testing"

	"github.com/lib/pq"
)

func TestSecretValuesAreEscapedInDatabaseConnectionString(t *testing.T) {
	cfg := DatabaseConfig{Host: "localhost", Port: "5432", User: "user name", Password: `secret ' with\slashes`, Name: "database name", SSLMode: "verify-full", SSLRootCert: "/secrets/db ca.crt"}
	dsn := cfg.GetConnString()
	if !strings.Contains(dsn, `password='secret \' with\\slashes'`) || !strings.Contains(dsn, `sslrootcert='/secrets/db ca.crt'`) {
		t.Fatalf("secret/CA values were not safely quoted: %s", dsn)
	}
	if _, err := pq.NewConnector(dsn); err != nil {
		t.Fatalf("quoted configuration does not parse: %v", err)
	}
}
