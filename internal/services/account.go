package services

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ac0d3r/ipa-decrypter/internal/config"
	"github.com/ac0d3r/ipa-decrypter/internal/db"
	"github.com/ac0d3r/ipa-decrypter/internal/ipatool"
	"github.com/ac0d3r/ipa-decrypter/internal/logger"
	"github.com/ac0d3r/ipa-decrypter/internal/util"
)

var accountLog = logger.WithComponent("account")

type AccountService struct {
	cfg    config.Config
	db     *db.DB
	runner ipatool.Runner
}

func NewAccountService(cfg config.Config, database *db.DB) *AccountService {
	return &AccountService{
		cfg: cfg,
		db:  database,
		runner: ipatool.Runner{
			Bin:        cfg.IPATOOLBin,
			Passphrase: cfg.KeychainPassphrase,
		},
	}
}

type AccountCreateInput struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Label    string `json:"label"`
	Region   string `json:"region"`
	LoginNow bool   `json:"login_now"`
}

// AccountLoginError is returned when login fails. Needs2FA means Apple
// expects a verification code.
type AccountLoginError struct {
	Account  db.Account
	Needs2FA bool
	Message  string
}

func (e *AccountLoginError) Error() string {
	switch {
	case e.Message != "":
		return e.Message
	case e.Needs2FA:
		return "2fa required"
	default:
		return "login failed"
	}
}

func (s *AccountService) List() ([]db.Account, error) {
	rows, err := s.db.ListAccounts()
	if err != nil {
		return nil, err
	}
	out := make([]db.Account, 0, len(rows))
	for i := range rows {
		out = append(out, accountView(&rows[i]))
	}
	return out, nil
}

func (s *AccountService) Get(id string) (db.Account, error) {
	row, err := s.db.GetAccount(id)
	if err != nil {
		return db.Account{}, err
	}
	return accountView(&row), nil
}

// accountView strips persisted secrets and fills derived fields.
func accountView(row *db.AccountRow) db.Account {
	acc := row.Account
	acc.HasCredential = row.CredentialEnc != ""
	return acc
}

// pickLoggedIn returns a random logged-in account for region. With
// needCredential, only accounts that can decrypt (hold a FairPlay
// credential) qualify.
func (s *AccountService) pickLoggedIn(region string, needCredential bool) (db.Account, error) {
	accounts, err := s.List()
	if err != nil {
		return db.Account{}, err
	}
	var candidates []db.Account
	for i := range accounts {
		a := &accounts[i]
		if a.Status == db.AccountLoggedIn && strings.EqualFold(a.Region, region) && (a.HasCredential || !needCredential) {
			candidates = append(candidates, *a)
		}
	}
	if len(candidates) == 0 {
		if needCredential {
			return db.Account{}, fmt.Errorf("no logged-in account with a FairPlay credential for region %s", region)
		}
		return db.Account{}, fmt.Errorf("no logged-in account for region %s", region)
	}
	return candidates[rand.IntN(len(candidates))], nil
}

// SetCredential stores the account's 16-byte FairPlay credential
// (credential.bin), encrypted with the keychain passphrase.
func (s *AccountService) SetCredential(id string, credential []byte) (db.Account, error) {
	if len(credential) != 16 {
		return db.Account{}, errors.New("credential must contain exactly 16 bytes")
	}
	enc, err := util.Encrypt(s.cfg.KeychainPassphrase, string(credential))
	if err != nil {
		return db.Account{}, err
	}
	acc, err := s.updateCredential(id, enc)
	if err == nil {
		accountLog.WithField("account_id", id).Info("account credential uploaded")
	}
	return acc, err
}

func (s *AccountService) ClearCredential(id string) (db.Account, error) {
	acc, err := s.updateCredential(id, "")
	if err == nil {
		accountLog.WithField("account_id", id).Info("account credential removed")
	}
	return acc, err
}

func (s *AccountService) updateCredential(id, enc string) (db.Account, error) {
	row, err := s.db.GetAccount(id)
	if err != nil {
		return db.Account{}, err
	}
	row.CredentialEnc = enc
	if err := s.db.UpdateAccount(&row); err != nil {
		return db.Account{}, err
	}
	return accountView(&row), nil
}

// Credential returns the decrypted 16-byte FairPlay credential.
func (s *AccountService) Credential(id string) ([]byte, error) {
	row, err := s.db.GetAccount(id)
	if err != nil {
		return nil, err
	}
	if row.CredentialEnc == "" {
		return nil, errors.New("account has no credential")
	}
	plain, err := util.Decrypt(s.cfg.KeychainPassphrase, row.CredentialEnc)
	if err != nil {
		return nil, err
	}
	return []byte(plain), nil
}

// Create stores a new account and, with LoginNow, logs it in. Once the
// account is stored Create succeeds; a failed first login only shows in the
// returned account's Status and LastError.
func (s *AccountService) Create(in AccountCreateInput) (db.Account, error) {
	in.Email = strings.TrimSpace(in.Email)
	in.Region = strings.ToLower(strings.TrimSpace(in.Region))
	in.Label = firstNonEmpty(in.Label, in.Region, in.Email)
	if in.Email == "" || in.Password == "" {
		return db.Account{}, errors.New("email and password required")
	}

	id := uuid.NewString()
	home, err := filepath.Abs(filepath.Join(s.cfg.AccountsDir, id))
	if err != nil {
		return db.Account{}, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return db.Account{}, err
	}
	enc, err := util.Encrypt(s.cfg.KeychainPassphrase, in.Password)
	if err != nil {
		return db.Account{}, err
	}
	row := db.AccountRow{
		Account: db.Account{
			ID:      id,
			Email:   in.Email,
			Label:   in.Label,
			Region:  in.Region,
			HomeDir: home,
			Status:  db.AccountLoggedOut,
		},
		PasswordEnc: enc,
	}
	if err := s.db.CreateAccount(&row); err != nil {
		return db.Account{}, err
	}
	accountLog.WithFields(map[string]any{
		"account_id": id,
		"email":      in.Email,
		"region":     in.Region,
		"login_now":  in.LoginNow,
	}).Info("account created")
	if in.LoginNow {
		// The account exists either way; a failed first login is reported
		// through its Status and LastError so the client never retries
		// the create and duplicates the account.
		view, err := s.Login(id, "")
		if le, ok := errors.AsType[*AccountLoginError](err); ok {
			return le.Account, nil
		}
		return view, err
	}
	return accountView(&row), nil
}

func (s *AccountService) Login(id, authCode string) (db.Account, error) {
	row, err := s.db.GetAccount(id)
	if err != nil {
		return db.Account{}, err
	}
	password, err := util.Decrypt(s.cfg.KeychainPassphrase, row.PasswordEnc)
	if err != nil {
		return db.Account{}, err
	}
	authCode = strings.TrimSpace(authCode)

	// First login may download SAP assets; allow several minutes.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	log := accountLog.WithFields(map[string]any{"account_id": id, "email": row.Email})
	log.Info("login started")

	res, err := s.runner.AuthLogin(ctx, row.HomeDir, row.Email, password, authCode)
	msg := firstNonEmpty(ipatool.FailureMessage(res.Stdout), errString(err), ipatool.CombinedOutput(res))
	stored, storedErr := s.runner.ReadStoredAccount(row.HomeDir)
	persisted := storedErr == nil

	// ipatool can exit 0 on 2FA-required without writing the keyring file.
	needs2FA := authCode == "" && looksLikeNeeds2FA(msg)
	disabled := looksLikeAccountDisabled(msg)
	if err == nil && res.ExitCode == 0 && persisted && !needs2FA && !disabled {
		row.Status = db.AccountLoggedIn
		row.LastError = ""
		applyStoreFront(&row, stored)
		log.WithFields(map[string]any{"region": row.Region, "storefront": row.StoreFront}).Info("login succeeded")
		err := s.db.UpdateAccount(&row)
		return accountView(&row), err
	}

	switch {
	case needs2FA:
		row.Status = db.AccountNeeds2FA
		row.LastError = "等待输入 2FA 验证码"
		msg = firstNonEmpty(msg, "2FA code required")
		log.Warn("login needs 2FA")
	default:
		row.Status = db.AccountError
		if disabled {
			msg = "Apple ID is disabled"
		} else if msg == "" && !persisted {
			msg = "login did not persist account credentials"
		}
		row.LastError = msg
		log.WithFields(map[string]any{"error": msg, "exit_code": res.ExitCode}).Error("login failed")
	}
	_ = s.db.UpdateAccount(&row)
	view := accountView(&row)
	return view, &AccountLoginError{Account: view, Needs2FA: needs2FA, Message: msg}
}

// Refresh checks the ipatool session and updates the account status.
func (s *AccountService) Refresh(id string) (db.Account, error) {
	row, err := s.db.GetAccount(id)
	if err != nil {
		return db.Account{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, runErr := s.runner.AuthInfo(ctx, row.HomeDir)
	if runErr != nil || res.ExitCode != 0 {
		row.Status = db.AccountLoggedOut
		row.LastError = firstNonEmpty(errString(runErr), ipatool.CombinedOutput(res))
		accountLog.WithFields(map[string]any{"account_id": id, "error": row.LastError}).Warn("session refresh failed")
	} else {
		row.Status = db.AccountLoggedIn
		row.LastError = ""
		if stored, err := s.runner.ReadStoredAccount(row.HomeDir); err == nil {
			applyStoreFront(&row, stored)
		}
		accountLog.WithFields(map[string]any{"account_id": id, "region": row.Region}).Info("session refreshed")
	}
	_ = s.db.UpdateAccount(&row)
	return accountView(&row), nil
}

// applyStoreFront copies the storefront, region and email that ipatool
// recorded at login onto row, relabelling it if the label was a default.
func applyStoreFront(row *db.AccountRow, stored ipatool.StoredAccount) {
	if stored.StoreFront == "" {
		return
	}
	row.StoreFront = stored.StoreFront
	if country, err := util.CountryFromStoreFront(stored.StoreFront); err == nil {
		if row.Label == "" || row.Label == row.Email || strings.EqualFold(row.Label, row.Region) {
			row.Label = strings.ToUpper(country)
		}
		row.Region = country
	}
	if stored.Email != "" {
		row.Email = stored.Email
	}
}

func (s *AccountService) Revoke(id string) (db.Account, error) {
	row, err := s.db.GetAccount(id)
	if err != nil {
		return db.Account{}, err
	}
	s.revoke(&row)
	_ = s.db.UpdateAccount(&row)
	return accountView(&row), nil
}

func (s *AccountService) revoke(row *db.AccountRow) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := s.runner.AuthRevoke(ctx, row.HomeDir)
	row.Status = db.AccountLoggedOut
	row.LastError = ""
	log := accountLog.WithField("account_id", row.ID)
	if err != nil || res.ExitCode != 0 {
		row.LastError = firstNonEmpty(errString(err), ipatool.CombinedOutput(res))
		log.WithField("error", row.LastError).Warn("session revoke failed")
		return
	}
	log.Info("session revoked")
}

func (s *AccountService) Delete(id string) error {
	row, err := s.db.GetAccount(id)
	if err != nil {
		return err
	}
	s.revoke(&row)
	if err := s.db.DeleteAccount(id); err != nil {
		return err
	}
	_ = os.RemoveAll(row.HomeDir)
	accountLog.WithField("account_id", id).Info("account deleted")
	return nil
}

func (s *AccountService) HomeDir(id string) (string, error) {
	row, err := s.db.GetAccount(id)
	return row.HomeDir, err
}
