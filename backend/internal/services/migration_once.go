package services

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

// runMigrationOnce runs migrate and writes the marker setting in one transaction, unless the marker exists. A failed step
// changes nothing, so the next start tries again. name describes the migration in errors.
func runMigrationOnce(db *gorm.DB, marker, name string, migrate func(tx *gorm.DB) error) error {
	var markers int64
	if err := db.Model(&models.Setting{}).Where("key = ?", marker).Count(&markers).Error; err != nil {
		return fmt.Errorf("check %s migration marker: %w", name, err)
	}
	if markers > 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := migrate(tx); err != nil {
			return err
		}
		row := models.Setting{Key: marker, Value: "done", Type: "string", Category: "migration"}
		if err := tx.Where(models.Setting{Key: marker}).Attrs(row).FirstOrCreate(&row).Error; err != nil {
			return fmt.Errorf("write %s migration marker: %w", name, err)
		}
		return nil
	})
}
