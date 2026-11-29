package persistence

import (
	"fmt"
	"strings"
	"time"
)

const connStringf string = "host=%s port=%s user=%s password=%s dbname=%s sslmode=%s"

// DatabaseConfig holds PostgreSQL connection settings.
// Password is required and must be set via APP_DB_PASSWORD environment variable.
type DatabaseConfig struct {
	User               string        `envconfig:"default=postgres,APP_DB_USER"`
	Password           string        `envconfig:"default=password,APP_DB_PASSWORD"`
	Host               string        `envconfig:"default=localhost,APP_DB_HOST"`
	Port               string        `envconfig:"default=5432,APP_DB_PORT"`
	Name               string        `envconfig:"default=postgres,APP_DB_NAME"`
	SSLMode            string        `envconfig:"default=disable,APP_DB_SSL"`
	SSLRootCert        string        `envconfig:"APP_DB_SSL_ROOT_CERT,optional"`
	MaxOpenConnections int           `envconfig:"default=2,APP_DB_MAX_OPEN_CONNECTIONS"`
	MaxIdleConnections int           `envconfig:"default=2,APP_DB_MAX_IDLE_CONNECTIONS"`
	ConnMaxLifetime    time.Duration `envconfig:"default=30m,APP_DB_CONNECTION_MAX_LIFETIME"`
}

// GetConnString returns the PostgreSQL connection string.
func (cfg DatabaseConfig) GetConnString() string {
	quote := func(value string) string {
		return "'" + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), "'", `\'`) + "'"
	}
	dsn := fmt.Sprintf(connStringf, quote(cfg.Host), quote(cfg.Port), quote(cfg.User), quote(cfg.Password), quote(cfg.Name), quote(cfg.SSLMode))
	if cfg.SSLRootCert != "" {
		dsn += " sslrootcert=" + quote(cfg.SSLRootCert)
	}
	return dsn
}
