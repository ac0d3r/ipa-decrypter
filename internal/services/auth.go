package services

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/ac0d3r/ipa-decrypter/internal/config"
	"github.com/ac0d3r/ipa-decrypter/internal/db"
	"github.com/ac0d3r/ipa-decrypter/internal/logger"
)

const (
	sessionTTL        = 7 * 24 * time.Hour
	sessionTokenBytes = 32
	maxUsernameLen    = 64
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrForbidden          = errors.New("forbidden")
	ErrNotFound           = errors.New("not found")
	ErrUsernameTaken      = errors.New("username already exists")
)

// dummyHash is compared against when a username does not exist, so that
// Login takes the same time for unknown users and wrong passwords.
var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("dummy-password"), bcrypt.DefaultCost)
	return h
})

type AuthService struct {
	cfg config.Config
	db  *db.DB
}

func NewAuthService(cfg config.Config, database *db.DB) *AuthService {
	return &AuthService{cfg: cfg, db: database}
}

// EnsureBootstrapAdmin creates the admin from config if no admin exists.
func (s *AuthService) EnsureBootstrapAdmin() error {
	n, err := s.db.CountAdmins()
	if err != nil || n > 0 {
		return err
	}
	username, password := s.cfg.AdminUsername, s.cfg.AdminPassword
	if username == "" || password == "" {
		return errors.New("ADMIN_USERNAME and ADMIN_PASSWORD required to bootstrap admin")
	}
	if _, err := s.createUser(username, password, true); err != nil {
		return err
	}
	log := logger.WithComponent("auth")
	if password == "admin" {
		log.Warn("ADMIN_PASSWORD is using the default value; set ADMIN_PASSWORD or change it after first login")
	}
	log.WithField("username", username).Info("bootstrapped admin user")
	return nil
}

type LoginResult struct {
	Token     string
	Username  string
	IsAdmin   bool
	ExpiresAt time.Time
}

func (s *AuthService) Login(username, password string) (LoginResult, error) {
	u, err := s.db.GetUserByUsername(strings.TrimSpace(username))
	if err != nil {
		_ = bcrypt.CompareHashAndPassword(dummyHash(), []byte(password))
		return LoginResult{}, ErrInvalidCredentials
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return LoginResult{}, ErrInvalidCredentials
	}
	return s.startSession(&u)
}

// startSession issues a new session token for u, replacing any previous one.
func (s *AuthService) startSession(u *db.User) (LoginResult, error) {
	token, err := randomToken()
	if err != nil {
		return LoginResult{}, err
	}
	expires := time.Now().Add(sessionTTL)
	u.SessionToken = token
	u.SessionExpiresAt = &expires
	if err := s.db.UpdateUser(u); err != nil {
		return LoginResult{}, err
	}
	return LoginResult{
		Token:     token,
		Username:  u.Username,
		IsAdmin:   u.IsAdmin,
		ExpiresAt: expires,
	}, nil
}

func (s *AuthService) Logout(token string) error {
	u, err := s.db.GetUserBySessionToken(token)
	if err != nil {
		return nil
	}
	return s.clearSession(&u)
}

func (s *AuthService) clearSession(u *db.User) error {
	u.SessionToken = ""
	u.SessionExpiresAt = nil
	return s.db.UpdateUser(u)
}

func (s *AuthService) Validate(token string) (db.User, error) {
	u, err := s.db.GetUserBySessionToken(token)
	if err != nil {
		return db.User{}, ErrUnauthorized
	}
	if u.SessionExpiresAt == nil || time.Now().After(*u.SessionExpiresAt) {
		_ = s.clearSession(&u)
		return db.User{}, ErrUnauthorized
	}
	return u, nil
}

func (s *AuthService) ValidateAdmin(token string) (db.User, error) {
	u, err := s.Validate(token)
	if err != nil {
		return db.User{}, err
	}
	if !u.IsAdmin {
		return db.User{}, ErrForbidden
	}
	return u, nil
}

type UserCreateInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type UserUpdateInput struct {
	Password *string `json:"password"`
}

func (s *AuthService) ListUsers() ([]db.User, error) {
	return s.db.ListUsers()
}

func (s *AuthService) CreateUser(in UserCreateInput) (db.User, error) {
	return s.createUser(in.Username, in.Password, false)
}

func (s *AuthService) createUser(username, password string, isAdmin bool) (db.User, error) {
	u, err := newUser(username, password, isAdmin)
	if err != nil {
		return db.User{}, err
	}
	if err := s.db.CreateUser(&u); err != nil {
		if isDuplicate(err) {
			return db.User{}, ErrUsernameTaken
		}
		return db.User{}, err
	}
	return u, nil
}

func newUser(username, password string, isAdmin bool) (db.User, error) {
	username = strings.TrimSpace(username)
	if username == "" || strings.TrimSpace(password) == "" {
		return db.User{}, errors.New("username and password required")
	}
	if len(username) > maxUsernameLen {
		return db.User{}, errors.New("username too long")
	}
	hash, err := hashPassword(password)
	if err != nil {
		return db.User{}, err
	}
	return db.User{
		ID:           uuid.NewString(),
		Username:     username,
		PasswordHash: hash,
		IsAdmin:      isAdmin,
	}, nil
}

// UpdateUser changes the password and revokes the user's session.
func (s *AuthService) UpdateUser(id string, in UserUpdateInput) (db.User, error) {
	u, err := s.getUser(id)
	if err != nil {
		return db.User{}, err
	}
	if in.Password == nil {
		return u, nil
	}
	// Hash the password exactly as given: Login compares it untrimmed.
	if strings.TrimSpace(*in.Password) == "" {
		return db.User{}, errors.New("password required")
	}
	if u.PasswordHash, err = hashPassword(*in.Password); err != nil {
		return db.User{}, err
	}
	if err := s.clearSession(&u); err != nil {
		return db.User{}, err
	}
	return u, nil
}

func (s *AuthService) DeleteUser(id, actorID string) error {
	u, err := s.getUser(id)
	if err != nil {
		return err
	}
	if u.ID == actorID {
		return errors.New("cannot delete yourself")
	}
	if u.IsAdmin {
		n, err := s.db.CountAdmins()
		if err != nil {
			return err
		}
		if n <= 1 {
			return errors.New("cannot delete the last admin")
		}
	}
	return s.db.DeleteUser(id)
}

func (s *AuthService) getUser(id string) (db.User, error) {
	u, err := s.db.GetUser(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return db.User{}, ErrNotFound
	}
	return u, err
}

func randomToken() (string, error) {
	b := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}
