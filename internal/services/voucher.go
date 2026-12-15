package services

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/ac0d3r/ipa-decrypter/internal/db"
)

const (
	voucherAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ" // 32 symbols
	voucherRawLen   = 8
	voucherMaxBatch = 50
	voucherPageSize = 20
	voucherMaxPage  = 100
)

type VoucherCreateInput struct {
	Count int `json:"count"`
}

type VoucherCreated struct {
	Codes []string `json:"codes"`
}

type VoucherView struct {
	ID               string     `json:"id"`
	Code             string     `json:"code"`
	Redeemed         bool       `json:"redeemed"`
	UserID           string     `json:"user_id,omitempty"`
	RedeemedUsername string     `json:"redeemed_username,omitempty"`
	RedeemedAt       *time.Time `json:"redeemed_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

func (s *AuthService) CreateVouchers(in VoucherCreateInput) (VoucherCreated, error) {
	if in.Count < 1 || in.Count > voucherMaxBatch {
		return VoucherCreated{}, fmt.Errorf("count must be 1–%d", voucherMaxBatch)
	}
	const maxAttempts = 8
	for attempt := 0; attempt < maxAttempts; attempt++ {
		items, codes, err := generateVoucherBatch(in.Count)
		if err != nil {
			return VoucherCreated{}, err
		}
		if err := s.db.CreateVouchers(items); err != nil {
			if isDuplicate(err) {
				continue
			}
			return VoucherCreated{}, err
		}
		return VoucherCreated{Codes: codes}, nil
	}
	return VoucherCreated{}, errors.New("failed to allocate unique voucher codes")
}

type VoucherListQuery struct {
	Status string
	UserID string
	Offset int
	Limit  int
}

type VoucherRedeemer struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

type VoucherListPage struct {
	Items  []VoucherView     `json:"items"`
	Users  []VoucherRedeemer `json:"users,omitempty"`
	Total  int               `json:"total"`
	Offset int               `json:"offset"`
	Limit  int               `json:"limit"`
}

func (s *AuthService) ListVouchers(q VoucherListQuery) (VoucherListPage, error) {
	q.Offset = max(q.Offset, 0)
	if q.Limit <= 0 {
		q.Limit = voucherPageSize
	}
	q.Limit = min(q.Limit, voucherMaxPage)

	f := db.VoucherListFilter{Offset: q.Offset, Limit: q.Limit}
	page := VoucherListPage{Items: []VoucherView{}, Offset: q.Offset, Limit: q.Limit}

	switch strings.ToLower(strings.TrimSpace(q.Status)) {
	case "", "all":
	case "unused":
		f.Unused = true
	case "used":
		f.Used = true
	case "user":
		f.Used = true
		users, err := s.voucherRedeemers()
		if err != nil {
			return VoucherListPage{}, err
		}
		page.Users = users
		userID := strings.TrimSpace(q.UserID)
		if userID == "" {
			return page, nil
		}
		f.UserIDs = []string{userID}
	default:
		return VoucherListPage{}, errors.New("invalid status")
	}

	items, total, err := s.db.ListVouchersPage(f)
	if err != nil {
		return VoucherListPage{}, err
	}
	views, err := s.toVoucherViews(items)
	if err != nil {
		return VoucherListPage{}, err
	}
	page.Items = views
	page.Total = int(total)
	return page, nil
}

func (s *AuthService) voucherRedeemers() ([]VoucherRedeemer, error) {
	users, err := s.db.ListVoucherRedeemers()
	if err != nil {
		return nil, err
	}
	out := make([]VoucherRedeemer, 0, len(users))
	for i := range users {
		out = append(out, VoucherRedeemer{ID: users[i].ID, Username: users[i].Username})
	}
	return out, nil
}

func (s *AuthService) toVoucherViews(items []db.Voucher) ([]VoucherView, error) {
	userIDs := make([]string, 0, len(items))
	for i := range items {
		if items[i].UserID != "" {
			userIDs = append(userIDs, items[i].UserID)
		}
	}
	users, err := s.db.GetUsersByIDs(userIDs)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(users))
	for i := range users {
		names[users[i].ID] = users[i].Username
	}
	out := make([]VoucherView, 0, len(items))
	for i := range items {
		v := &items[i]
		row := VoucherView{
			ID:        v.ID,
			Code:      v.Code,
			Redeemed:  v.Used(),
			CreatedAt: v.CreatedAt,
		}
		if v.Used() {
			row.UserID = v.UserID
			row.RedeemedUsername = names[v.UserID]
			row.RedeemedAt = v.RedeemedAt
		}
		out = append(out, row)
	}
	return out, nil
}

func (s *AuthService) DeleteVoucher(id string) error {
	return s.db.DeleteUnusedVoucher(id)
}

type RegisterInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Code     string `json:"code"`
}

func (s *AuthService) Register(in RegisterInput) (LoginResult, error) {
	code, err := parseVoucherCode(in.Code)
	if err != nil {
		return LoginResult{}, err
	}
	u, err := newUser(in.Username, in.Password, false)
	if err != nil {
		return LoginResult{}, err
	}
	if err := s.db.RedeemVoucherForNewUser(code, &u); err != nil {
		if isDuplicate(err) {
			return LoginResult{}, ErrUsernameTaken
		}
		return LoginResult{}, err
	}
	return s.startSession(&u)
}

func generateVoucherBatch(count int) ([]db.Voucher, []string, error) {
	items := make([]db.Voucher, 0, count)
	codes := make([]string, 0, count)
	seen := make(map[string]struct{}, count)
	for len(items) < count {
		code, err := generateVoucherCode()
		if err != nil {
			return nil, nil, err
		}
		if _, ok := seen[code]; ok {
			continue
		}
		seen[code] = struct{}{}
		items = append(items, db.Voucher{
			ID:   uuid.NewString(),
			Code: code,
		})
		codes = append(codes, code)
	}
	return items, codes, nil
}

// generateVoucherCode returns a random "XXXX-XXXX" code. 256 is a multiple
// of the 32-symbol alphabet, so reducing a random byte modulo it is unbiased.
func generateVoucherCode() (string, error) {
	var b [voucherRawLen]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = voucherAlphabet[int(b[i])%len(voucherAlphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:]), nil
}

func parseVoucherCode(code string) (string, error) {
	n := strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, code)
	invalid := func(r rune) bool { return !strings.ContainsRune(voucherAlphabet, r) }
	if len(n) != voucherRawLen || strings.ContainsFunc(n, invalid) {
		return "", db.ErrVoucherInvalid
	}
	return n[:4] + "-" + n[4:], nil
}
