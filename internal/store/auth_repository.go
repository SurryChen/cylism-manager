package store

import (
	"time"

	"github.com/cylism/cylism-manager/internal/model"
)

func (s *Store) CreateUser(user *model.User) error { return s.db.Create(user).Error }
func (s *Store) GetUserByUsername(username string) (*model.User, error) {
	var user model.User
	err := s.db.Where("username = ?", username).First(&user).Error
	return &user, err
}
func (s *Store) GetUserByID(id uint) (*model.User, error) {
	var user model.User
	err := s.db.First(&user, id).Error
	return &user, err
}

// GetPlatformAdministrator resolves the sole bootstrapped account. With multiple
// users, only the configured administrator can be selected.
func (s *Store) GetPlatformAdministrator(id uint, configuredUsername string) (*model.User, error) {
	var user model.User
	err := s.db.Select("id", "username").Where("id = ?", id).
		Where("(username = ? OR NOT EXISTS (SELECT 1 FROM users AS other WHERE other.id <> users.id))", configuredUsername).
		First(&user).Error
	return &user, err
}
func (s *Store) CountUsers() (int64, error) {
	var count int64
	err := s.db.Model(&model.User{}).Count(&count).Error
	return count, err
}

func (s *Store) CreateTemporaryLoginToken(token *model.TemporaryLoginToken) error {
	return s.db.Create(token).Error
}

func (s *Store) ListTemporaryLoginTokens(userID uint) ([]model.TemporaryLoginToken, error) {
	var tokens []model.TemporaryLoginToken
	err := s.db.Where("created_by = ?", userID).Order("id desc").Find(&tokens).Error
	return tokens, err
}

func (s *Store) FindActiveTemporaryLoginToken(hash string, now time.Time) (*model.TemporaryLoginToken, error) {
	var token model.TemporaryLoginToken
	err := s.db.Where("token_hash = ? AND revoked_at IS NULL AND expires_at > ?", hash, now).First(&token).Error
	return &token, err
}

func (s *Store) MarkTemporaryLoginTokenUsed(hash string, usedAt time.Time) error {
	return s.db.Model(&model.TemporaryLoginToken{}).Where("token_hash = ?", hash).Update("last_used_at", usedAt).Error
}

func (s *Store) RevokeTemporaryLoginToken(userID, tokenID uint, revokedAt time.Time) error {
	return s.db.Model(&model.TemporaryLoginToken{}).Where("id = ? AND created_by = ? AND revoked_at IS NULL", tokenID, userID).Update("revoked_at", revokedAt).Error
}

func (s *Store) ListTemporaryLoginTokensPage(userID uint, limit, offset int) ([]model.TemporaryLoginToken, int64, error) {
	query := s.db.Model(&model.TemporaryLoginToken{}).Where("created_by = ?", userID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	items := []model.TemporaryLoginToken{}
	err := query.Order("id desc").Limit(limit).Offset(offset).Find(&items).Error
	return items, total, err
}
