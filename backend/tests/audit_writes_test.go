package tests

import (
	"strings"
	"testing"
	"time"

	auditpkg "document-command-center/backend/internal/audit"
	documentpkg "document-command-center/backend/internal/document"
	modelpkg "document-command-center/backend/internal/model"
	settingspkg "document-command-center/backend/internal/settings"
	usersyncpkg "document-command-center/backend/internal/usersync"
)

func TestDescribeDocumentChangesNamesFieldAndOldToNew(t *testing.T) {
	got := auditpkg.DescribeDocumentChanges([]modelpkg.DocumentRevision{
		{FieldKey: "title", OldValue: "เก่า", NewValue: "ใหม่"},
		{FieldKey: "expiry_date", OldValue: "", NewValue: "2027-01-31"},
	}, false)
	want := "เจ้าหน้าที่แก้ไขข้อมูลก่อนยืนยัน: title: เก่า → ใหม่; expiry_date: (ว่าง) → 2027-01-31"
	if got != want {
		t.Fatalf("describeDocumentChanges() = %q, want %q", got, want)
	}
}

func TestDescribeDocumentChangesMentionsAppointments(t *testing.T) {
	got := auditpkg.DescribeDocumentChanges(nil, true)
	if !strings.Contains(got, "รายชื่อ") {
		t.Fatalf("describeDocumentChanges() = %q, want a note that the people list changed", got)
	}
}

func TestSettingsChangeDetailsListsOnlyChangedFields(t *testing.T) {
	previous := `{"apiUrl":"https://a.example","dpi":300,"importEnabled":false}`
	next := `{"apiUrl":"https://b.example","dpi":300,"importEnabled":true}`
	got := settingspkg.SettingsChangeDetails(previous, next)
	want := "apiUrl: https://a.example → https://b.example; importEnabled: false → true"
	if got != want {
		t.Fatalf("settingsChangeDetails() = %q, want %q", got, want)
	}
}

func TestSettingsChangeDetailsWithoutChanges(t *testing.T) {
	same := `{"dpi":300}`
	if got := settingspkg.SettingsChangeDetails(same, same); got != "ไม่มีการเปลี่ยนแปลงค่า" {
		t.Fatalf("settingsChangeDetails() = %q", got)
	}
}

func TestSettingsChangeDetailsFirstSaveRecordsValues(t *testing.T) {
	got := settingspkg.SettingsChangeDetails("", `{"dpi":300}`)
	if got != "dpi: (ว่าง) → 300" {
		t.Fatalf("settingsChangeDetails() = %q", got)
	}
}

func TestSyncRunAuditDetailsReportsCountsAndError(t *testing.T) {
	ok := usersyncpkg.SyncRunAuditDetails(usersyncpkg.UserSyncResult{Fetched: 10, Created: 1, Updated: 2, Unchanged: 7}, nil)
	if ok != "สถานะ: สำเร็จ; ดึงมา 10, เพิ่ม 1, แก้ไข 2, ไม่เปลี่ยน 7" {
		t.Fatalf("success details = %q", ok)
	}
	failed := usersyncpkg.SyncRunAuditDetails(usersyncpkg.UserSyncResult{}, errTestAudit("users API returned 403"))
	if !strings.HasPrefix(failed, "สถานะ: ล้มเหลว; users API returned 403") {
		t.Fatalf("failure details = %q", failed)
	}
}

func TestExpiryNoticeDetailsNamesTypeAndDueDate(t *testing.T) {
	due := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	got := documentpkg.ExpiryNoticeDetails("3_MONTHS", due)
	if got != "แจ้งเตือน 3_MONTHS ครบกำหนด 2026-10-01" {
		t.Fatalf("expiryNoticeDetails() = %q", got)
	}
}

type errTestAudit string

func (e errTestAudit) Error() string { return string(e) }
