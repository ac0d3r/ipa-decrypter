package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/ac0d3r/ipa-decrypter/internal/db"
	"github.com/ac0d3r/ipa-decrypter/internal/services"
)

func TestTaskJSONHidesInternals(t *testing.T) {
	task := &db.Task{
		ID: "t1", BundleID: "com.app", Status: db.TaskCompleted,
		OutputPath: "/data/decrypted/t1.ipa", EncryptedPath: "/data/ipas/t1.ipa",
		AccountID: "acc", Logs: []string{"line"},
	}
	summary, _ := json.Marshal(taskSummary(task))
	for _, leak := range []string{"output_path", "encrypted_path", "account_id", "/data/", "logs"} {
		if strings.Contains(string(summary), leak) {
			t.Errorf("summary contains %q: %s", leak, summary)
		}
	}
	detail, _ := json.Marshal(taskDetail(task))
	if !strings.Contains(string(detail), `"logs":["line"]`) {
		t.Errorf("detail lacks logs: %s", detail)
	}
}

func TestDownloadName(t *testing.T) {
	for _, tc := range []struct {
		task db.Task
		want string
	}{
		{db.Task{BundleID: "com.app", DisplayVersion: "1.2.3", ExternalVersionID: "999"}, "com.app_1.2.3.ipa"},
		{db.Task{BundleID: "com.app", ExternalVersionID: "999"}, "com.app_999.ipa"},
		{db.Task{BundleID: "com.app"}, "com.app.ipa"},
	} {
		if got := downloadName(&tc.task); got != tc.want {
			t.Errorf("downloadName = %q, want %q", got, tc.want)
		}
	}
}

func TestAccount2FAIsNotUnauthorized(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	writeAccountErr(c, &services.AccountLoginError{Needs2FA: true, Message: "2fa"})
	if w.Code == http.StatusUnauthorized {
		t.Fatal("2FA prompt answered 401, which the frontend treats as a lost session")
	}
	if !strings.Contains(w.Body.String(), `"needs_2fa":true`) {
		t.Fatalf("body lacks needs_2fa: %s", w.Body.String())
	}
}
