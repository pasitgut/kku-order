package tests

import (
	"net"
	"strings"
	"testing"

	databasepkg "document-command-center/backend/internal/database"
)

func TestCheckDatabaseRejectsInvalidConfigWithoutExposingSecrets(t *testing.T) {
	for _, dsn := range []string{"password-secret", "user:password-secret@tcp(localhost:3306)/"} {
		err := databasepkg.CheckDatabase(dsn)
		if err == nil || strings.Contains(err.Error(), "password-secret") {
			t.Fatalf("expected safe configuration error, got %v", err)
		}
	}
}

func TestCheckDatabaseReportsUnreachableServerWithoutExposingSecrets(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	err = databasepkg.CheckDatabase("user:password-secret@tcp(" + address + ")/docflow")
	if err == nil || !strings.Contains(err.Error(), "connection failed") || strings.Contains(err.Error(), "password-secret") {
		t.Fatalf("expected safe connection error, got %v", err)
	}
}
