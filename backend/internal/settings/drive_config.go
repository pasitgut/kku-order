package settings

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
)

func ValidDriveID(id string) bool {
	if id == "" || len(id) > 255 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func GoogleDriveAccountEmail() string {
	return strings.TrimSpace(os.Getenv("GOOGLE_DRIVE_ACCOUNT_EMAIL"))
}

func ValidateDriveCredentials(contents []byte) error {
	var credentials struct {
		Type         string `json:"type"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(contents, &credentials); err != nil {
		return fmt.Errorf("อ่าน Google OAuth credential JSON ไม่สำเร็จ")
	}
	if credentials.Type != "authorized_user" || credentials.ClientID == "" || credentials.ClientSecret == "" || credentials.RefreshToken == "" {
		return fmt.Errorf("Google Drive ต้องใช้ OAuth credential ของบัญชี Google (authorized_user) พร้อม refresh token")
	}
	return nil
}
func GoogleDriveCredentialsFile() string {
	path := strings.TrimSpace(os.Getenv("GOOGLE_DRIVE_CREDENTIALS_FILE"))
	if path == "" {
		path = strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"))
	}
	return path
}

func OsReadDriveCredentials() ([]byte, error) {
	file, err := os.Open(GoogleDriveCredentialsFile())
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, 1<<20))
}

func GoogleDriveCredentialsConfigured() bool {
	contents, err := OsReadDriveCredentials()
	if err != nil {
		return false
	}
	return ValidateDriveCredentials(contents) == nil
}

func NormalizeDriveFolderID(value string) string {
	value = strings.TrimSpace(value)
	if ValidDriveID(value) {
		return value
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "drive.google.com" {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	for index, part := range parts {
		if part == "folders" && index+1 < len(parts) && ValidDriveID(parts[index+1]) {
			return parts[index+1]
		}
	}
	if (parsed.Path == "/open" || parsed.Path == "/folderview") && ValidDriveID(parsed.Query().Get("id")) {
		return parsed.Query().Get("id")
	}
	return ""
}
