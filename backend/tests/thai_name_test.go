package tests

import (
	"testing"
	"time"

	directorypkg "document-command-center/backend/internal/directory"
	documentpkg "document-command-center/backend/internal/document"
	extractionpkg "document-command-center/backend/internal/extraction"
	modelpkg "document-command-center/backend/internal/model"
)

func TestSplitThaiHonorificSeparatesRankFromName(t *testing.T) {
	for _, tc := range []struct{ in, rank, name string }{
		{"ผู้ช่วยศาสตราจารย์ภาณุพงษ์ วันจันทึก", "ผู้ช่วยศาสตราจารย์", "ภาณุพงษ์ วันจันทึก"},
		{"รองศาสตราจารย์ ดร.สมชาย ใจดี", "รองศาสตราจารย์", "ดร.สมชาย ใจดี"},
		{"ผศ.ดร. สมหญิง รักเรียน", "ผู้ช่วยศาสตราจารย์", "ดร.สมหญิง รักเรียน"},
		{"รศ. ดร.วิชัย มั่นคง", "รองศาสตราจารย์", "ดร.วิชัย มั่นคง"},
		{"ศ.ดร.ปรีชา ฉลาด", "ศาสตราจารย์", "ดร.ปรีชา ฉลาด"},
		{"อ. ดร.กมล ศรีสุข", "อาจารย์", "ดร.กมล ศรีสุข"},
		{"อาจารย์วิไล ดี", "อาจารย์", "วิไล ดี"},
		{"นางสาวจิราภรณ์ หอมอ่อน", "", "จิราภรณ์ หอมอ่อน"},
		{"น.ส. จิราภรณ์ หอมอ่อน", "", "จิราภรณ์ หอมอ่อน"},
		{"นายชานนท์ เดชสุภา", "", "ชานนท์ เดชสุภา"},
		{"นางมาลี สุขใจ", "", "มาลี สุขใจ"},
		{"ชานนท์ เดชสุภา", "", "ชานนท์ เดชสุภา"},
		{"", "", ""},
	} {
		rank, name := directorypkg.SplitThaiHonorific(tc.in)
		if rank != tc.rank || name != tc.name {
			t.Errorf("splitThaiHonorific(%q) = %q, %q; want %q, %q", tc.in, rank, name, tc.rank, tc.name)
		}
	}
}

func TestBuildExtractionRecordsMovesRankOutOfTheName(t *testing.T) {
	r := sampleResult()
	r.Groups[0].Members[0].Prefix = extractionpkg.ExtractedValue{Text: "ผู้ช่วยศาสตราจารย์"}
	r.Groups[0].Members[0].Name = extractionpkg.ExtractedValue{Text: "ภาณุพงษ์ วันจันทึก"}
	r.Groups[0].Members[0].Position = extractionpkg.ExtractedValue{}
	rec := documentpkg.BuildExtractionRecords(r, 0.8)
	got := rec.Appointments[0]
	if got.FullName != "ภาณุพงษ์ วันจันทึก" || got.Position != "ผู้ช่วยศาสตราจารย์" {
		t.Fatalf("appointment = %q / %q", got.FullName, got.Position)
	}
}

func TestTidyAppointmentNamesFixesRowsAlreadyImported(t *testing.T) {
	db := testDatabase(t)
	document, _ := createReviewDocument(t, db, map[string]string{})
	glued := modelpkg.Appointment{DocumentID: document.ID, FullName: "ผู้ช่วยศาสตราจารย์ภาณุพงษ์ วันจันทึก", BoundingBoxJSON: "null"}
	clean := modelpkg.Appointment{DocumentID: document.ID, FullName: "ชานนท์ เดชสุภา", Position: "รองศาสตราจารย์", BoundingBoxJSON: "null"}
	for _, row := range []*modelpkg.Appointment{&glued, &clean} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := directorypkg.TidyAppointmentNames(db); err != nil {
		t.Fatal(err)
	}
	db.First(&glued, glued.ID)
	db.First(&clean, clean.ID)
	if glued.FullName != "ภาณุพงษ์ วันจันทึก" || glued.Position != "ผู้ช่วยศาสตราจารย์" {
		t.Fatalf("glued row = %q / %q", glued.FullName, glued.Position)
	}
	if clean.FullName != "ชานนท์ เดชสุภา" || clean.Position != "รองศาสตราจารย์" {
		t.Fatalf("clean row changed: %q / %q", clean.FullName, clean.Position)
	}
}

func TestMatchingStillIgnoresEveryTitle(t *testing.T) {
	if got := directorypkg.StripThaiNamePrefixes("ผศ.ดร.สมชาย ใจดี"); got != "สมชาย ใจดี" {
		t.Fatalf("stripThaiNamePrefixes = %q", got)
	}
}

func TestRankStaysWithTheNameWhenOCRFoundAPosition(t *testing.T) {
	r := sampleResult()
	r.Groups[0].Members[0].Prefix = extractionpkg.ExtractedValue{Text: "ผศ.ดร."}
	r.Groups[0].Members[0].Name = extractionpkg.ExtractedValue{Text: "กมล ศรีสุข"}
	r.Groups[0].Members[0].Position = extractionpkg.ExtractedValue{Text: "หัวหน้าภาควิชา"}
	got := documentpkg.BuildExtractionRecords(r, 0.8).Appointments[0]
	if got.FullName != "ผศ.ดร.กมล ศรีสุข" || got.Position != "หัวหน้าภาควิชา" {
		t.Fatalf("appointment = %q / %q", got.FullName, got.Position)
	}
}

func TestTidyLeavesConfirmedDocumentsAlone(t *testing.T) {
	db := testDatabase(t)
	document, _ := createReviewDocument(t, db, map[string]string{})
	if err := db.Model(&modelpkg.Document{}).Where("id = ?", document.ID).Update("status", "CONFIRMED").Error; err != nil {
		t.Fatal(err)
	}
	row := modelpkg.Appointment{DocumentID: document.ID, FullName: "ผู้ช่วยศาสตราจารย์ภาณุพงษ์ วันจันทึก", BoundingBoxJSON: "null"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := directorypkg.TidyAppointmentNames(db); err != nil {
		t.Fatal(err)
	}
	db.First(&row, row.ID)
	if row.FullName != "ผู้ช่วยศาสตราจารย์ภาณุพงษ์ วันจันทึก" {
		t.Fatalf("confirmed row changed to %q", row.FullName)
	}
}

func TestRefreshPendingMatchesLinksExactNamesAndUnlinksGuesses(t *testing.T) {
	db := testDatabase(t)
	stamp := time.Now().Format("150405.000000")
	person := modelpkg.DirectoryPerson{FirstName: "ทดสอบ" + stamp, LastName: "ตรงเป๊ะ", Status: "A", SyncedAt: time.Now()}
	if err := db.Create(&person).Error; err != nil {
		t.Fatal(err)
	}
	document, _ := createReviewDocument(t, db, map[string]string{})
	exact := modelpkg.Appointment{DocumentID: document.ID, FullName: person.FirstName + " " + person.LastName, NameMatchMethod: directorypkg.MatchMethodNotFound, BoundingBoxJSON: "null"}
	guess := modelpkg.Appointment{DocumentID: document.ID, FullName: "ทดสอบ" + stamp + " ตรงเป", DirectoryUserID: &person.ID, NameMatchMethod: directorypkg.MatchMethodFuzzy, BoundingBoxJSON: "null"}
	for _, row := range []*modelpkg.Appointment{&exact, &guess} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := directorypkg.RefreshPendingMatches(db); err != nil {
		t.Fatal(err)
	}
	db.First(&exact, exact.ID)
	db.First(&guess, guess.ID)
	if exact.DirectoryUserID == nil || *exact.DirectoryUserID != person.ID || exact.NameMatchMethod != directorypkg.MatchMethodExact {
		t.Fatalf("exact row = %+v", exact)
	}
	if guess.DirectoryUserID != nil {
		t.Fatalf("a near-miss guess should wait for the reviewer, got %+v", guess)
	}
}
