package model

import "time"

// ApplicationDeployWebhook holds the callback preference and signing key for an application.
type ApplicationDeployWebhook struct {
	ApplicationID   uint   `gorm:"primaryKey"`
	EncryptedSecret string `gorm:"type:text;not null"`
	Enabled         *bool  // nil follows the deployment environment's default.
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (w *ApplicationDeployWebhook) EnabledFor(environmentKind string) bool {
	if w.Enabled != nil {
		return *w.Enabled
	}
	return environmentKind == "testing"
}

type ApplicationDeployWebhookNonce struct {
	ID            uint      `gorm:"primaryKey"`
	ApplicationID uint      `gorm:"uniqueIndex:idx_application_webhook_nonce;not null"`
	Nonce         string    `gorm:"size:256;uniqueIndex:idx_application_webhook_nonce;not null"`
	ExpiresAt     time.Time `gorm:"index;not null"`
}
