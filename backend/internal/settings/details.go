package settings

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	auditpkg "document-command-center/backend/internal/audit"
)

// settingsChangeDetails lists the OCR setting keys whose values changed, with
// old and new values. previous is empty on the first save. The stored JSON
// holds no secrets: the API key lives in its own settings row.
func SettingsChangeDetails(previous, next string) string {
	before := map[string]any{}
	after := map[string]any{}
	if previous != "" {
		_ = json.Unmarshal([]byte(previous), &before)
	}
	_ = json.Unmarshal([]byte(next), &after)

	keys := make([]string, 0, len(after)+len(before))
	seen := map[string]bool{}
	for key := range before {
		keys = append(keys, key)
		seen[key] = true
	}
	for key := range after {
		if !seen[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	var parts []string
	for _, key := range keys {
		old, new := before[key], after[key]
		if fmt.Sprint(old) == fmt.Sprint(new) {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s: %s → %s", key, auditpkg.AuditText(old), auditpkg.AuditText(new)))
	}
	if len(parts) == 0 {
		return "ไม่มีการเปลี่ยนแปลงค่า"
	}
	return strings.Join(parts, "; ")
}
