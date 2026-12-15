package db

import (
	"time"

	"gorm.io/gorm"
)

// Account statuses.
const (
	AccountLoggedIn  = "logged_in"
	AccountLoggedOut = "logged_out"
	AccountNeeds2FA  = "needs_2fa"
	AccountError     = "error"
)

// Task statuses.
const (
	TaskQueued      = "queued"
	TaskDownloading = "downloading"
	TaskDecrypting  = "decrypting"
	TaskCompleted   = "completed"
	TaskFailed      = "failed"
)

// Account is the public view of an Apple ID; secrets live in AccountRow.
type Account struct {
	ID         string `gorm:"primaryKey" json:"id"`
	Email      string `json:"email"`
	Label      string `json:"label"`
	Region     string `json:"region"` // lowercase storefront country code
	StoreFront string `json:"store_front,omitempty"`
	HomeDir    string `json:"-"` // ipatool HOME on the server
	Status     string `json:"status"`
	LastError  string `json:"last_error,omitempty"`
	// HasCredential is derived from AccountRow.CredentialEnc, never stored.
	HasCredential bool      `gorm:"-" json:"has_credential"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type AccountRow struct {
	Account
	PasswordEnc   string `json:"-"`
	CredentialEnc string `json:"-"` // encrypted 16-byte FairPlay credential
}

func (AccountRow) TableName() string { return "accounts" }

type Task struct {
	ID                string    `gorm:"primaryKey" json:"id"`
	BundleID          string    `json:"bundle_id"`
	AppName           string    `json:"app_name"`
	Region            string    `json:"region"`
	ExternalVersionID string    `json:"external_version_id,omitempty"`
	DisplayVersion    string    `json:"display_version,omitempty"`
	IconURL           string    `json:"icon_url,omitempty"`
	SizeBytes         int64     `json:"size_bytes,omitempty"`
	AppID             int64     `json:"app_id,omitempty"`
	Status            string    `json:"status"`
	Error             string    `json:"error,omitempty"`
	AccountID         string    `json:"account_id,omitempty"`
	OutputPath        string    `json:"output_path,omitempty"`    // decrypted IPA
	EncryptedPath     string    `json:"encrypted_path,omitempty"` // downloaded encrypted IPA
	Logs              []string  `gorm:"serializer:json" json:"logs"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// Finished reports whether the task reached a terminal state.
func (t *Task) Finished() bool {
	return t.Status == TaskCompleted || t.Status == TaskFailed
}

// AfterFind makes Logs encode as [] rather than null.
func (t *Task) AfterFind(*gorm.DB) error {
	if t.Logs == nil {
		t.Logs = []string{}
	}
	return nil
}

// User is a web login; IsAdmin grants access to the admin API.
type User struct {
	ID               string     `gorm:"primaryKey" json:"id"`
	Username         string     `gorm:"uniqueIndex;size:64" json:"username"`
	PasswordHash     string     `json:"-"`
	IsAdmin          bool       `json:"is_admin"`
	SessionToken     string     `gorm:"index;size:64" json:"-"`
	SessionExpiresAt *time.Time `json:"-"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// Voucher is a one-time registration code.
type Voucher struct {
	ID         string     `gorm:"primaryKey" json:"id"`
	Code       string     `gorm:"uniqueIndex;size:16" json:"code"`
	UserID     string     `json:"user_id,omitempty"`
	RedeemedAt *time.Time `json:"redeemed_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (v *Voucher) Used() bool { return v.RedeemedAt != nil }
