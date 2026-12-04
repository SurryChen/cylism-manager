package model

import (
	"errors"
	"time"
)

var ErrOSSCredentialBusy = errors.New("凭据正在处理，请稍后重试")

type OSSApplicationCredential struct {
	ID              uint               `gorm:"primaryKey" json:"id"`
	ConnectionID    uint               `gorm:"not null;index" json:"connection_id"`
	AccountID       string             `gorm:"size:32;not null;uniqueIndex:oss_credential_scope" json:"-"`
	Bucket          string             `gorm:"size:63;not null;uniqueIndex:oss_credential_scope" json:"bucket"`
	Prefix          string             `gorm:"size:512;not null;uniqueIndex:oss_credential_scope" json:"prefix"`
	Region          string             `json:"region"`
	Application     string             `json:"application"`
	RAMName         string             `gorm:"uniqueIndex;not null" json:"ram_user"`
	RAMUserID       string             `json:"-"`
	Steps           OSSCredentialSteps `gorm:"serializer:json;type:text" json:"steps"`
	Keys            []OSSCredentialKey `gorm:"serializer:json;type:text" json:"keys"`
	Versioned       bool               `json:"versioned"`
	RotationDays    int                `gorm:"not null;default:0" json:"rotation_days"`
	LastError       string             `json:"last_error,omitempty"`
	PendingIssue    *time.Time         `json:"pending_issue,omitempty"`
	UnresolvedKeyID string             `json:"unresolved_key_id,omitempty"`
	Lease           string             `json:"-"`
	LeaseUntil      *time.Time         `json:"-"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
}

type OSSCredentialSteps struct {
	User     bool `json:"user"`
	Policy   bool `json:"policy"`
	Attached bool `json:"attached"`
}

type OSSCredentialKey struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}
