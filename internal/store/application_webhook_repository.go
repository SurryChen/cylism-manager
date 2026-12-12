package store

import (
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Store) GetApplicationDeployWebhook(applicationID uint) (*model.ApplicationDeployWebhook, error) {
	var webhook model.ApplicationDeployWebhook
	err := s.db.First(&webhook, "application_id = ?", applicationID).Error
	return &webhook, err
}

func (s *Store) SaveApplicationDeployWebhook(webhook *model.ApplicationDeployWebhook) error {
	return saveApplicationDeployWebhook(s.db, webhook)
}

func saveApplicationDeployWebhook(db *gorm.DB, webhook *model.ApplicationDeployWebhook) error {
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "application_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"enabled", "encrypted_secret", "updated_at"}),
	}).Create(webhook).Error
}

func (s *Store) DisableApplicationDeployWebhook(applicationID uint) error {
	enabled := false
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := saveApplicationDeployWebhook(tx, &model.ApplicationDeployWebhook{ApplicationID: applicationID, Enabled: &enabled}); err != nil {
			return err
		}
		return tx.Delete(&model.ApplicationDeployWebhookNonce{}, "application_id = ?", applicationID).Error
	})
}

func (s *Store) ConsumeApplicationDeployWebhookNonce(webhook *model.ApplicationDeployWebhook, nonce string, now time.Time) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at <= ?", now.UTC()).Delete(&model.ApplicationDeployWebhookNonce{}).Error; err != nil {
			return err
		}
		var current model.ApplicationDeployWebhook
		if err := tx.First(&current, "application_id = ?", webhook.ApplicationID).Error; err != nil {
			return err
		}
		if current.EncryptedSecret != webhook.EncryptedSecret {
			return gorm.ErrRecordNotFound
		}
		return tx.Create(&model.ApplicationDeployWebhookNonce{ApplicationID: webhook.ApplicationID, Nonce: nonce, ExpiresAt: now.UTC().Add(24 * time.Hour)}).Error
	})
}
