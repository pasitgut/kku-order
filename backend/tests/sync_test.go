package tests

import (
	"encoding/json"
	"testing"
	"time"

	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"
	modelpkg "document-command-center/backend/internal/model"
	usersyncpkg "document-command-center/backend/internal/usersync"
)

func TestNormalizeUserItemsSupportsCommonEnvelopes(t *testing.T) {
	tests := []struct {
		name string
		body string
		want int
	}{
		{name: "array", body: `[{"id":"1","email":"one@kku.ac.th"},{"id":"2","email":"two@kku.ac.th"}]`, want: 2},
		{name: "data envelope", body: `{"data":[{"id":"1","name":"One"}]}`, want: 1},
		{name: "users envelope", body: `{"users":{"items":[{"userId":"1","name":"One"}]}}`, want: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			items, err := usersyncpkg.NormalizeUserItems([]byte(test.body))
			if err != nil {
				t.Fatalf("normalizeUserItems() error = %v", err)
			}
			if len(items) != test.want {
				t.Fatalf("normalizeUserItems() count = %d, want %d", len(items), test.want)
			}
		})
	}
}

func TestUserFullNameBuildsFromParts(t *testing.T) {
	item := map[string]any{"first_name": "สมชาย", "last_name": "ใจดี"}
	if got := usersyncpkg.UserFullName(item); got != "สมชาย ใจดี" {
		t.Fatalf("userFullName() = %q, want %q", got, "สมชาย ใจดี")
	}
	actualItem := map[string]any{"prefix": "นาย", "user_fname": "สมชาย", "user_lname": "ใจดี"}
	if got := usersyncpkg.UserFullName(actualItem); got != "นาย สมชาย ใจดี" {
		t.Fatalf("userFullName() actual API shape = %q, want %q", got, "นาย สมชาย ใจดี")
	}
}

func TestDirectoryUserFromActualExternalMapping(t *testing.T) {
	item := map[string]any{
		"user_id":            1001,
		"prefix":             "รศ. ดร.",
		"user_fname":         "งามนิจ",
		"user_lname":         "อาจอินทร์",
		"gender":             "female",
		"email":              "ngamnij@kku.ac.th",
		"tel":                "089-6222316",
		"tel_format":         "08 9622 2316",
		"position_title":     "รองศาสตราจารย์",
		"position_en":        "Associate Professor",
		"prefix_position_en": "Assoc. Prof.",
		"role_id":            1,
		"role_name":          "teacher",
		"is_active":          "A",
		"updated_at":         "2026-07-15T13:52:37+07:00",
	}
	user := usersyncpkg.DirectoryUserFromPayload(item, "1001", `{}`, "fingerprint", time.Now())
	if user.UserID != "1001" || user.FirstName != "งามนิจ" || user.LastName != "อาจอินทร์" {
		t.Fatalf("name mapping = %#v", user)
	}
	if user.PositionTitle != "รองศาสตราจารย์" || user.PositionEN != "Associate Professor" || user.PositionPrefixEN != "Assoc. Prof." {
		t.Fatalf("position mapping = %#v", user)
	}
	if user.Phone != "089-6222316" || user.PhoneFormatted != "08 9622 2316" || user.RoleID != 1 || user.RoleName != "teacher" || user.IsActive != "A" {
		t.Fatalf("contact/status mapping = %#v", user)
	}
}

func TestFirstBoolUsesConfiguredFallback(t *testing.T) {
	if got := usersyncpkg.FirstBool(map[string]any{}, true, "active"); !got {
		t.Fatal("firstBool() fallback = false, want true")
	}
	if got := usersyncpkg.FirstBool(map[string]any{"active": "inactive"}, true, "active"); got {
		t.Fatal("firstBool() inactive = true, want false")
	}
	if got := usersyncpkg.FirstBool(map[string]any{"active": json.Number("0")}, true, "active"); got {
		t.Fatal("firstBool() numeric inactive = true, want false")
	}
	if got := usersyncpkg.FirstBool(map[string]any{"active": "A"}, false, "active"); !got {
		t.Fatal("firstBool() API active code = false, want true")
	}
	if got := usersyncpkg.FirstBool(map[string]any{"active": "I"}, true, "active"); got {
		t.Fatal("firstBool() API inactive code = true, want false")
	}
}

func TestNormalizeUsersEndpoint(t *testing.T) {
	if got := usersyncpkg.NormalizeUsersEndpoint("https://fs.computing.kku.ac.th/api/ext/v1/users"); got != "https://fs.computing.kku.ac.th/api/ext/v1/users" {
		t.Fatalf("full endpoint = %q", got)
	}
	if got := usersyncpkg.NormalizeUsersEndpoint("https://fs.computing.kku.ac.th/api/ext/v1/"); got != "https://fs.computing.kku.ac.th/api/ext/v1/users" {
		t.Fatalf("base endpoint = %q", got)
	}
}

func TestNormalizeAPIKey(t *testing.T) {
	if got := usersyncpkg.NormalizeAPIKey("  \"secret-key\"\r\n"); got != "secret-key" {
		t.Fatalf("normalizeAPIKey() = %q, want %q", got, "secret-key")
	}
}

func TestFindDirectoryUserPrefersExactAndSupportsFuzzyName(t *testing.T) {
	users := []modelpkg.DirectoryUser{
		{ID: 7, FullName: "นาย สมชาย ใจดี", JobTitle: "อาจารย์"},
		{ID: 8, FullName: "นางสาว สมหญิง ใจดี", JobTitle: "นักวิชาการ"},
	}
	matched, score, method, ok := directorypkg.FindDirectoryUser("นายสมชาย ใจดี", users)
	if !ok || matched.ID != 7 || score != 1 || method != "EXACT" {
		t.Fatalf("exact match = %#v, score=%v, method=%q, ok=%v", matched, score, method, ok)
	}
	matched, score, method, ok = directorypkg.FindDirectoryUser("นาย สมชาย ใจด", users)
	if !ok || matched.ID != 7 || method != "FUZZY" || score < 0.78 {
		t.Fatalf("fuzzy match = %#v, score=%v, method=%q, ok=%v", matched, score, method, ok)
	}
}

func TestFindDirectoryUserMatchesFirstAndLastNameWithoutPrefix(t *testing.T) {
	users := []modelpkg.DirectoryUser{{
		FullName:  "นาย สมชาย ใจดี",
		FirstName: "สมชาย",
		LastName:  "ใจดี",
	}}
	matched, score, method, ok := directorypkg.FindDirectoryUser("รศ. ดร. สมชาย ใจดี", users)
	if !ok || matched.FirstName != "สมชาย" || score != 1 || method != "EXACT" {
		t.Fatalf("prefix-independent match = %#v, score=%v, method=%q, ok=%v", matched, score, method, ok)
	}
}

func TestExtractCommandMetadataFromThaiOCR(t *testing.T) {
	result := documentpkg.ExtractCommandMetadata([]documentpkg.WorkerPage{{
		PageNo:   1,
		FullText: "ที่ 125 /2568\nเรื่อง แต่งตั้งคณะกรรมการจัดเตรียมงาน\n1.1 นายวชิราวุธ ธรรมวิเศษ เป็นกรรมการ",
		Lines:    []documentpkg.WorkerLine{{Text: "ที่ 125 /2568", Confidence: 0.98}, {Text: "เรื่อง แต่งตั้งคณะกรรมการจัดเตรียมงาน", Confidence: 0.98}, {Text: "1.1 นายวชิราวุธ ธรรมวิเศษ เป็นกรรมการ", Confidence: 0.95}},
	}}, "ที่ 125 /2568\nเรื่อง แต่งตั้งคณะกรรมการจัดเตรียมงาน\n1.1 นายวชิราวุธ ธรรมวิเศษ เป็นกรรมการ")
	if result.OrderNo != "125 /2568" || result.OrderYearBE != 2568 {
		t.Fatalf("unexpected order metadata: %#v", result)
	}
	if result.Title == "" || len(result.Appointments) != 1 || result.Appointments[0].CommitteeRole != "กรรมการ" {
		t.Fatalf("unexpected extracted metadata: %#v", result)
	}
}

func TestExtractCommandMetadataNormalizesThaiDigits(t *testing.T) {
	result := documentpkg.ExtractCommandMetadata([]documentpkg.WorkerPage{{
		PageNo:   1,
		FullText: "ที่ ๑๒๕/๒๕๖๘\nเรื่อง แต่งตั้งคณะกรรมการ",
		Lines:    []documentpkg.WorkerLine{{Text: "ที่ ๑๒๕/๒๕๖๘", Confidence: 0.98}},
	}}, "ที่ ๑๒๕/๒๕๖๘\nเรื่อง แต่งตั้งคณะกรรมการ")
	if result.OrderNo != "125/2568" || result.OrderYearBE != 2568 {
		t.Fatalf("Thai digit normalization = %q/%d", result.OrderNo, result.OrderYearBE)
	}
}

func TestExtractAppointmentsRebuildsTableRowsWithoutPhantomRoles(t *testing.T) {
	page := documentpkg.WorkerPage{
		PageNo: 2,
		Lines: []documentpkg.WorkerLine{
			{Text: "1. ฝ่ายวิชาการ", Confidence: 0.98, BoundingBox: []float64{120, 100, 420, 30}},
			{Text: "1.1 รองคณบดี", Confidence: 0.96, BoundingBox: []float64{120, 160, 260, 30}},
			{Text: "นายสมชาย ใจดี", Confidence: 0.96, BoundingBox: []float64{390, 160, 300, 30}},
			{Text: "เป็นกรรมการ", Confidence: 0.96, BoundingBox: []float64{760, 160, 180, 30}},
			{Text: "1.2 นางสาวสมหญิง ใจดี", Confidence: 0.95, BoundingBox: []float64{120, 210, 500, 30}},
			{Text: "เป็นเลขานุการ", Confidence: 0.95, BoundingBox: []float64{760, 210, 180, 30}},
			{Text: "1.3 นายไม่พบในฐานข้อมูล", Confidence: 0.82, BoundingBox: []float64{120, 260, 500, 30}},
			{Text: "หมายเหตุ: โปรดตรวจสอบรายชื่อ", Confidence: 0.99, BoundingBox: []float64{120, 280, 500, 30}},
		},
	}
	result := documentpkg.ExtractCommandMetadata([]documentpkg.WorkerPage{page}, "")
	if len(result.Appointments) != 3 {
		t.Fatalf("appointments = %d, want 3: %#v", len(result.Appointments), result.Appointments)
	}
	if result.Appointments[0].FullName != "นายสมชาย ใจดี" || result.Appointments[0].CommitteeRole != "กรรมการ" {
		t.Fatalf("first appointment = %#v", result.Appointments[0])
	}
	if result.Appointments[1].FullName != "นางสาวสมหญิง ใจดี" || result.Appointments[1].CommitteeRole != "เลขานุการ" {
		t.Fatalf("second appointment = %#v", result.Appointments[1])
	}
	if result.Appointments[2].CommitteeRole != "กรรมการ" {
		t.Fatalf("role fallback = %#v", result.Appointments[2])
	}
}
