package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/go-sql-driver/mysql"
)

// checkDatabase connects and runs SELECT 1 without starting migrations or workers.
func CheckDatabase(dsn string) error {
	config, err := mysql.ParseDSN(dsn)
	if err != nil || config.DBName == "" {
		return errors.New("invalid DB_DSN: specify a valid MySQL DSN including the database name")
	}
	const timeout = 10 * time.Second
	config.Timeout, config.ReadTimeout, config.WriteTimeout = timeout, timeout, timeout
	connector, err := mysql.NewConnector(config)
	if err != nil {
		return errors.New("invalid DB_DSN connection options")
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var result int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&result); err != nil {
		var serverError *mysql.MySQLError
		if errors.As(err, &serverError) {
			return fmt.Errorf("database connection failed (MySQL error %d): check DB_DSN, database and user permissions", serverError.Number)
		}
		return errors.New("database connection failed: check DB_DSN, server, network and firewall (timeout 10s)")
	}
	if result != 1 {
		return errors.New("database returned an unexpected SELECT 1 result")
	}
	return nil
}
