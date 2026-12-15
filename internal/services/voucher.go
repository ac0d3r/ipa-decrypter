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

// VoucherView is a voucher as listed in the admin console. A redeemed
// voucher without RedeemedUsername was used by a since-deleted user.
type VoucherView struct {
	ID               string     `json:"id"`
	Code             string     `json:"code"`
	Redeemed         bool       `json:"redeemed"`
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
	Status string // "", "unused" or "used"
	Offset int
	Limit  int
}

type VoucherListPage struct {
	Items  []VoucherView `json:"items"`
	Total  int           `json:"total"`
	Offset int           `json:"offset"`
	Limit  int           `json:"limit"`
}

func (s *AuthService) ListVouchers(q VoucherListQuery) (VoucherListPage, error) {
	var filter db.VoucherFilter
	switch strings.ToLower(strings.TrimSpace(q.Status)) {
	case "":
		filter = db.AllVouchers
	case "unused":
		filter = db.UnusedVouchers
	case "used":
		filter = db.UsedVouchers
	default:
		return VoucherListPage{}, errors.New("invalid status")
	}
	q.Offset = max(q.Offset, 0)
	if q.Limit <= 0 {
		q.Limit = voucherPageSize
	}
	q.Limit = min(q.Limit, voucherMaxPage)

	items, total, err := s.db.ListVouchersPage(filter, q.Offset, q.Limit)
	if err != nil {
		return VoucherListPage{}, err
	}
	views, err := s.toVoucherViews(items)
	if err != nil {
		return VoucherListPage{}, err
	}
	return VoucherListPage{Items: views, Total: int(total), Offset: q.Offset, Limit: q.Limit}, nil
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
