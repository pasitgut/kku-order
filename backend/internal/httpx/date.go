package httpx

import (
	"errors"
	"strings"
	"time"

	thaipkg "document-command-center/backend/internal/thai"
)

func ParseDateInput(value string) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	parsed, ok := thaipkg.NormalizeThaiDate(value)
	if !ok {
		return nil, errors.New("อ่านวันที่ไม่ได้: " + value)
	}
	return parsed, nil
}
