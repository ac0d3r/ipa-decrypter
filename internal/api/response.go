package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/ac0d3r/ipa-decrypter/internal/db"
	"github.com/ac0d3r/ipa-decrypter/internal/services"
)

// apiError carries an explicit HTTP status.
type apiError struct {
	status  int
	message string
}

func (e apiError) Error() string { return e.message }

func errStatus(code int, msg string) error {
	return apiError{status: code, message: msg}
}

// writeErr writes err as {"error": msg}. Errors without a known mapping are
// reported as 400 with their own message.
func writeErr(c *gin.Context, err error) {
	code := http.StatusBadRequest
	msg := err.Error()
	var ae apiError
	switch {
	case errors.As(err, &ae):
		code = ae.status
	case errors.Is(err, services.ErrNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		code, msg = http.StatusNotFound, "not found"
	case errors.Is(err, services.ErrTaskNotDeletable),
		errors.Is(err, services.ErrUsernameTaken),
		errors.Is(err, db.ErrVoucherUsed):
		code = http.StatusConflict
	}
	c.JSON(code, gin.H{"error": msg})
}

func writeAccountErr(c *gin.Context, err error) {
	var le *services.AccountLoginError
	if !errors.As(err, &le) {
		writeErr(c, err)
		return
	}
	// Not 401: that would tell the client its own session is invalid.
	code := http.StatusBadRequest
	if le.Needs2FA {
		code = http.StatusConflict
	}
	c.JSON(code, gin.H{
		"error":     le.Message,
		"needs_2fa": le.Needs2FA,
		"account":   le.Account,
	})
}
