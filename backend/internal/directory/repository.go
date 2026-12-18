package directory

import (
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"gorm.io/gorm"

	modelpkg "document-command-center/backend/internal/model"
	textutilpkg "document-command-center/backend/internal/textutil"
)

func LoadDirectory(db *gorm.DB) ([]modelpkg.DirectoryUser, map[string]uint, error) {
	var people []modelpkg.DirectoryPerson
	if err := db.Where("status IS NULL OR UPPER(status) NOT IN ?", []string{"I", "INACTIVE", "0", "FALSE", "NO"}).Find(&people).Error; err != nil {
		return nil, nil, err
	}
	profiles, err := LoadDirectoryProfiles(db, people)
	if err != nil {
		return nil, nil, err
	}
	var previous []DirectoryPreviousName
	if err := db.Find(&previous).Error; err != nil {
		return nil, nil, err
	}
	previousByPerson := make(map[uint][]string)
	for _, name := range previous {
		previousByPerson[name.DirectoryPersonID] = append(previousByPerson[name.DirectoryPersonID], name.NormalizedName)
	}
	users := make([]modelpkg.DirectoryUser, 0, len(people))
	for _, person := range people {
		user := DirectoryPersonAPI(person, profiles[person.ID])
		user.PreviousNames = previousByPerson[person.ID]
		users = append(users, user)
	}

	var rows []modelpkg.PersonNameAlias
	if err := db.Find(&rows).Error; err != nil {
		return nil, nil, err
	}
	aliases := make(map[string]uint, len(rows))
	for _, row := range rows {
		aliases[row.NormalizedName] = row.DirectoryPersonID
	}
	return users, aliases, nil
}

// directoryAccountQuery finds the synced person behind an SSO account. The sync
// stores the university user id as external_id and the mail address as email.
func DirectoryAccountQuery(db *gorm.DB, accountID string) *gorm.DB {
	return db.Where("LOWER(email) = LOWER(?) OR CAST(external_id AS CHAR) = ?", accountID, accountID)
}

// loadDirectoryUserForAccount returns the directory entry for an SSO account, if the sync has one.
func LoadDirectoryUserForAccount(db *gorm.DB, accountID string) (modelpkg.DirectoryUser, bool) {
	var person modelpkg.DirectoryPerson
	if err := DirectoryAccountQuery(db, accountID).Take(&person).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("directory lookup for account %q failed: %v", accountID, err)
		}
		return modelpkg.DirectoryUser{}, false
	}
	profiles, err := LoadDirectoryProfiles(db, []modelpkg.DirectoryPerson{person})
	if err != nil {
		log.Printf("directory profile for person %d failed: %v", person.ID, err)
		return modelpkg.DirectoryUser{}, false
	}
	return DirectoryPersonAPI(person, profiles[person.ID]), true
}

func CreateDirectoryPersonWithProfile(tx *gorm.DB, person *modelpkg.DirectoryPerson, profile *modelpkg.DirectoryPersonProfile) error {
	if err := tx.Create(person).Error; err != nil {
		return err
	}
	profile.PersonID = person.ID
	return tx.Create(profile).Error
}

func LoadDirectoryProfiles(db *gorm.DB, people []modelpkg.DirectoryPerson) (map[uint]modelpkg.DirectoryPersonProfile, error) {
	profiles := make(map[uint]modelpkg.DirectoryPersonProfile, len(people))
	if len(people) == 0 {
		return profiles, nil
	}
	ids := make([]uint, 0, len(people))
	for _, person := range people {
		ids = append(ids, person.ID)
	}
	var rows []modelpkg.DirectoryPersonProfile
	if err := db.Where("person_id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		profiles[row.PersonID] = row
	}
	return profiles, nil
}

func DirectoryPersonAPI(person modelpkg.DirectoryPerson, profile modelpkg.DirectoryPersonProfile) modelpkg.DirectoryUser {
	personID := ""
	if person.ExternalID != nil {
		personID = strconv.FormatInt(*person.ExternalID, 10)
	}
	fullName := person.FullName
	if fullName == "" {
		fullName = strings.TrimSpace(strings.Join([]string{person.Prefix, person.FirstName, person.LastName}, " "))
	}
	phone := ""
	if person.Phone != nil {
		phone = *person.Phone
	}
	email := ""
	if person.Email != nil {
		email = *person.Email
	}
	department := profile.Department
	faculty := profile.Faculty
	source := strings.TrimSpace(profile.Source)
	if source == "" {
		source = modelpkg.SourceSynced
		if person.ExternalID == nil {
			source = modelpkg.SourceManual
		}
	}
	return modelpkg.DirectoryUser{
		ID: person.ID, UserID: personID, ExternalID: personID, Prefix: person.Prefix,
		FullName: fullName, FirstName: person.FirstName, LastName: person.LastName,
		Email: email, Phone: phone, Department: department, Faculty: faculty,
		PositionTitle: person.PositionTitle, JobTitle: person.PositionTitle,
		IsActive: modelpkg.ActiveStatusCode(person.Status), Source: source, CreatedBy: profile.CreatedBy,
		SourceUpdatedAt: profile.SourceUpdatedAt, LastSeenAt: person.SyncedAt,
		SyncedAt: person.SyncedAt, CreatedAt: person.CreatedAt, UpdatedAt: person.UpdatedAt,
		Fingerprint: profile.Fingerprint, RawPayload: profile.RawPayload,
	}
}

func DirectoryPersonProfileFromPayload(item map[string]any, source, createdBy, fingerprint, rawPayload string) modelpkg.DirectoryPersonProfile {
	return modelpkg.DirectoryPersonProfile{
		Department: textutilpkg.FirstString(item, "department", "department_name", "departmentName", "unit"),
		Faculty:    textutilpkg.FirstString(item, "faculty", "faculty_name", "facultyName"),
		Source:     source, CreatedBy: createdBy,
		SourceUpdatedAt: textutilpkg.FirstString(item, "updated_at", "updatedAt"),
		RawPayload:      rawPayload, Fingerprint: fingerprint,
	}
}

func NormalizePersonStatus(active string) string {
	if modelpkg.ActiveStatusCode(active) == "I" {
		return "INACTIVE"
	}
	return "ACTIVE"
}

func NonEmptySQLValue(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func EnrichAppointmentDirectoryPeople(db *gorm.DB, document *modelpkg.Document) error {
	people := make([]modelpkg.DirectoryPerson, 0, len(document.Appointments))
	seen := make(map[uint]struct{}, len(document.Appointments))
	for _, appointment := range document.Appointments {
		if appointment.DirectoryPerson == nil {
			continue
		}
		if _, ok := seen[appointment.DirectoryPerson.ID]; ok {
			continue
		}
		seen[appointment.DirectoryPerson.ID] = struct{}{}
		people = append(people, *appointment.DirectoryPerson)
	}
	profiles, err := LoadDirectoryProfiles(db, people)
	if err != nil {
		return fmt.Errorf("load directory person profiles: %w", err)
	}
	for index := range document.Appointments {
		person := document.Appointments[index].DirectoryPerson
		if person == nil {
			continue
		}
		user := DirectoryPersonAPI(*person, profiles[person.ID])
		document.Appointments[index].DirectoryUser = &user
	}
	return nil
}
