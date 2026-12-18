package textutil

import (
	"fmt"
	"strings"
	"time"
)

// dayAfter คือขอบบน (ไม่รวม) ของช่วงที่รวมวัน last ทั้งวัน

func MinInt(values ...int) int {
	minimum := values[0]
	for _, value := range values[1:] {
		if value < minimum {
			minimum = value
		}
	}
	return minimum
}

func MinConfidence(values ...float32) float32 {
	minimum := float32(1)
	for _, value := range values {
		if value < minimum {
			minimum = value
		}
	}
	return minimum
}

func FormatDate(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.Format("2006-01-02")
}

func ChooseNonEmpty(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return primary
	}
	return fallback
}
func TruncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}

func DateOnly(value time.Time) time.Time {
	return time.Date(value.Year(), value.Month(), value.Day(), 0, 0, 0, 0, time.Local)
}

func DayAfter(last time.Time) time.Time {
	return DateOnly(last).AddDate(0, 0, 1)
}

func FirstString(item map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := item[key]; ok && value != nil {
			switch typed := value.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					return strings.TrimSpace(typed)
				}
			default:
				candidate := strings.TrimSpace(fmt.Sprint(typed))
				if candidate != "" && candidate != "<nil>" {
					return candidate
				}
			}
		}
	}
	return ""
}
