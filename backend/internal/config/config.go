package config

import (
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

func GetenvInt(key string, fallback int) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return strconv.Itoa(fallback)
}

var AllowedExtensions = map[string]bool{".pdf": true, ".docx": true, ".xlsx": true, ".csv": true}

func RedactDSN(dsn string) string {
	parts := strings.SplitN(dsn, "@", 2)
	if len(parts) != 2 {
		return "<invalid DB_DSN>"
	}
	credentials := strings.SplitN(parts[0], ":", 2)
	if len(credentials) == 2 && credentials[0] != "" {
		return credentials[0] + ":<redacted>@" + parts[1]
	}
	return "<redacted>@" + parts[1]
}

func Getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func EnvInt(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil {
		return fallback
	}
	return value
}

const DefaultExternalUsersURL = "https://fs.computing.kku.ac.th/api/ext/v1/users"

func LoadTimezone(name string, logger *log.Logger) *time.Location {
	location, err := time.LoadLocation(name)
	if err != nil {
		logger.Printf("invalid timezone %q, falling back to UTC: %v", name, err)
		return time.UTC
	}
	return location
}
