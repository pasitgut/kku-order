package httpx

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// documentIDParam อ่านรหัสเอกสารจาก path ถ้าไม่ใช่ตัวเลขตอบ 400 ไปเลย
// ห้ามส่ง c.Param("id") ให้ First ตรงๆ เพราะ GORM อ่านสตริงที่ไม่ใช่ตัวเลขเป็นเงื่อนไข SQL
func DocumentIDParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "รหัสเอกสารไม่ถูกต้อง"})
		return 0, false
	}
	return uint(id), true
}
