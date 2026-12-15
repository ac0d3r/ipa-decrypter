package services

import (
	"errors"
	"strings"

	"gorm.io/gorm"
)

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// containsFold reports whether msg contains any of subs, ignoring case.
// subs must be lowercase.
func containsFold(msg string, subs ...string) bool {
	lower := strings.ToLower(msg)
	for _, s := range subs {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

func looksLikeLicenseRequired(msg string) bool {
	return containsFold(msg, "license is required", "license required")
}

func looksLikeLicenseAlreadyOwned(msg string) bool {
	return containsFold(msg, "license already exists", "already purchased")
}

func looksLikeAppleUnknownError(msg string) bool {
	return containsFold(msg, "unknown error")
}

// looksLikeAppleHTTP204 matches ipatool failing on the empty HTTP 204 reply
// Apple sometimes sends for a successful free-app purchase.
func looksLikeAppleHTTP204(msg string) bool {
	return strings.Contains(msg, "HTTP 204")
}

func looksLikeNeeds2FA(msg string) bool {
	return containsFold(msg,
		"auth code is required", "2fa code", "two-factor", "two factor",
		"verification code", "--auth-code",
	)
}

func looksLikeAccountDisabled(msg string) bool {
	return containsFold(msg, "account is disabled")
}

func isDuplicate(err error) bool {
	return errors.Is(err, gorm.ErrDuplicatedKey)
}
