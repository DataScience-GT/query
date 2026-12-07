package seed

import (
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
)

// Guard reports why rawURL is not a database to put fake data in, or nil. It
// judges the hosts pgx will dial, the primary and every fallback, after pgx has
// read the URL, so a host that a query key or an environment variable supplies
// counts too.
func Guard(rawURL string) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("DATABASE_URL is not set")
	}
	if strings.Contains(strings.ToLower(rawURL), "neon.tech") {
		return errors.New("DATABASE_URL points at neon.tech, not a local database")
	}
	cfg, err := pgconn.ParseConfig(rawURL)
	if err != nil {
		return errors.New("DATABASE_URL is not a valid connection string")
	}
	hosts := []string{cfg.Host}
	for _, fb := range cfg.Fallbacks {
		hosts = append(hosts, fb.Host)
	}
	for _, host := range hosts {
		if !db.IsLocalHost(host) {
			return fmt.Errorf("DATABASE_URL points at %q, not a local database", host)
		}
	}
	return nil
}
