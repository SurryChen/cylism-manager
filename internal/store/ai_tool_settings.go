package store

import (
	"context"

	"github.com/cylism/cylism-manager/internal/model"
	"gorm.io/gorm/clause"
)

const aiToolSettingsKey = "integration.cylism_ai.tool_publisher"

func (s *Store) LoadAIToolSettings(ctx context.Context) (string, error) {
	var settings model.SystemConfig
	err := s.db.WithContext(ctx).Where("key = ?", aiToolSettingsKey).Find(&settings).Error
	return settings.Value, err
}

func (s *Store) SaveAIToolSettings(ctx context.Context, previous, value string) (bool, error) {
	db := s.db.WithContext(ctx)
	if previous == "" {
		result := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoNothing: true}).
			Create(&model.SystemConfig{Key: aiToolSettingsKey, Value: value})
		return result.RowsAffected == 1, result.Error
	}
	result := db.Model(&model.SystemConfig{}).Where("key = ? AND value = ?", aiToolSettingsKey, previous).Update("value", value)
	return result.RowsAffected == 1, result.Error
}
