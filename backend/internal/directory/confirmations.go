package directory

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	modelpkg "document-command-center/backend/internal/model"
)

type DirectoryPreviousName struct {
	DirectoryPersonID uint   `gorm:"primaryKey;autoIncrement:false"`
	NormalizedName    string `gorm:"primaryKey"`
	FirstName         string
	LastName          string
	Source            string
	CreatedAt         time.Time
}

func (DirectoryPreviousName) TableName() string { return "directory_previous_names" }

func RememberPreviousName(tx *gorm.DB, person modelpkg.DirectoryPerson, firstName, lastName, source string) error {
	key := NormalizePersonName(person.FirstName + " " + person.LastName)
	if key == "" || key == NormalizePersonName(firstName+" "+lastName) {
		return nil
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&DirectoryPreviousName{
		DirectoryPersonID: person.ID, NormalizedName: key, FirstName: person.FirstName, LastName: person.LastName, Source: source,
	}).Error
}

func RecordDocumentConfirmation(tx *gorm.DB, id uint, by string, at time.Time) error {
	names := []modelpkg.ConfirmationName{}
	if err := tx.Table("appointments AS a").
		Select("a.id AS appointment_id, a.directory_user_id AS directory_person_id, a.full_name AS document_name, a.position, p.prefix, p.first_name, p.last_name").
		Joins("LEFT JOIN directory_people AS p ON p.id = a.directory_user_id").
		Where("a.document_id = ?", id).Order("a.id").Clauses(clause.Locking{Strength: "UPDATE"}).Scan(&names).Error; err != nil {
		return err
	}
	return tx.Create(&modelpkg.DocumentConfirmation{DocumentID: id, ConfirmedBy: by, ConfirmedAt: at, Names: names}).Error
}

func CheckConfirmationNames(tx *gorm.DB, id uint) error {
	var names []string
	if err := tx.Model(&modelpkg.Appointment{}).Where("document_id = ? AND TRIM(full_name) <> '' AND COALESCE(name_match_method, '') <> ?", id, MatchMethodManual).
		Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("full_name", &names).Error; err != nil || len(names) == 0 {
		return err
	}
	users, aliases, err := LoadDirectory(tx)
	if err != nil {
		return err
	}
	for _, name := range names {
		if MatchDirectoryUser(name, users, aliases).Method == MatchMethodAmbiguous {
			return modelpkg.ErrAmbiguousConfirmationName
		}
	}
	return nil
}
