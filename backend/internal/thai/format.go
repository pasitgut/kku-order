package thai

import (
	"fmt"
	"time"
)

var thaiMonthNames = [...]string{"มกราคม", "กุมภาพันธ์", "มีนาคม", "เมษายน", "พฤษภาคม", "มิถุนายน", "กรกฎาคม", "สิงหาคม", "กันยายน", "ตุลาคม", "พฤศจิกายน", "ธันวาคม"}

// thaiDateText เขียนวันที่เป็นข้อความไทย (พ.ศ.) ให้ parseThaiDate อ่านกลับได้
func ThaiDateText(t *time.Time) string {
	if t == nil {
		return ""
	}
	return fmt.Sprintf("%d %s %d", t.Day(), thaiMonthNames[t.Month()-1], t.Year()+543)
}
