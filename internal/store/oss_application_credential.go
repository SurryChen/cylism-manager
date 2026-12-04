package store

import (
	"time"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Store) ListOSSCredentials(connectionID uint, bucket string) ([]model.OSSApplicationCredential, error) {
	items := []model.OSSApplicationCredential{}
	err := s.db.Where("connection_id = ? AND bucket = ?", connectionID, bucket).Order("id DESC").Find(&items).Error
	return items, err
}

func (s *Store) ReserveOSSCredential(item *model.OSSApplicationCredential, audit *model.AuditLog) (bool, error) {
	created := false
	err := s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "account_id"}, {Name: "bucket"}, {Name: "prefix"}}, DoNothing: true}).Create(item)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		created = true
		audit.ResourceID = item.ID
		return tx.Create(audit).Error
	})
	return created && err == nil, err
}

func (s *Store) LeaseOSSCredential(connectionID uint, bucket string, id uint, lease string, now, until time.Time) (*model.OSSApplicationCredential, error) {
	var item model.OSSApplicationCredential
	err := s.db.Transaction(func(tx *gorm.DB) error {
		scope := func(q *gorm.DB) *gorm.DB {
			return q.Where("id = ? AND connection_id = ? AND bucket = ?", id, connectionID, bucket)
		}
		result := scope(tx.Model(&model.OSSApplicationCredential{})).Where("lease_until IS NULL OR lease_until < ?", now).Updates(map[string]any{"lease": lease, "lease_until": until})
		if result.Error != nil {
			return result.Error
		}
		if err := scope(tx).First(&item).Error; err != nil {
			return err
		}
		if result.RowsAffected != 1 {
			return model.ErrOSSCredentialBusy
		}
		return nil
	})
	return &item, err
}

func (s *Store) SaveOSSCredential(item *model.OSSApplicationCredential, lease string, audit *model.AuditLog) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(item).Where("lease = ?", lease).Select("ram_user_id", "steps", "keys", "pending_issue", "unresolved_key_id", "last_error", "rotation_days", "updated_at").Updates(item)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return model.ErrOSSCredentialBusy
		}
		if audit != nil {
			return tx.Create(audit).Error
		}
		return nil
	})
}

func (s *Store) ReleaseOSSCredential(id uint, lease string) error {
	return s.db.Model(&model.OSSApplicationCredential{}).Where("id = ? AND lease = ?", id, lease).UpdateColumns(map[string]any{"lease": "", "lease_until": nil}).Error
}
