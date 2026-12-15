package db

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

var (
	ErrVoucherInvalid = errors.New("invalid voucher")
	ErrVoucherUsed    = errors.New("voucher already used")
)

func (d *DB) CreateVouchers(items []Voucher) error {
	if len(items) == 0 {
		return nil
	}
	return d.gorm.Create(&items).Error
}

// VoucherFilter selects vouchers by redemption state.
type VoucherFilter int

const (
	AllVouchers VoucherFilter = iota
	UnusedVouchers
	UsedVouchers
)

// ListVouchersPage returns one page of vouchers, newest first, and the
// total number matching filter.
func (d *DB) ListVouchersPage(filter VoucherFilter, offset, limit int) ([]Voucher, int64, error) {
	q := d.gorm.Model(&Voucher{})
	switch filter {
	case UnusedVouchers:
		q = q.Where("redeemed_at IS NULL")
	case UsedVouchers:
		q = q.Where("redeemed_at IS NOT NULL")
	}
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []Voucher
	err := q.Order("created_at DESC").Offset(offset).Limit(limit).Find(&out).Error
	return out, total, err
}

func (d *DB) DeleteUnusedVoucher(id string) error {
	if id == "" {
		return gorm.ErrRecordNotFound
	}
	res := d.gorm.Where("id = ? AND redeemed_at IS NULL", id).Delete(&Voucher{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 1 {
		return nil
	}
	var v Voucher
	if err := d.gorm.First(&v, "id = ?", id).Error; err != nil {
		return err
	}
	return ErrVoucherUsed
}

// RedeemVoucherForNewUser creates u and marks the voucher code as redeemed
// by it, in one transaction.
func (d *DB) RedeemVoucherForNewUser(code string, u *User) error {
	return d.gorm.Transaction(func(tx *gorm.DB) error {
		var v Voucher
		if err := tx.First(&v, "code = ?", code).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrVoucherInvalid
			}
			return err
		}
		if v.Used() {
			return ErrVoucherUsed
		}
		u.IsAdmin = false
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		// The redeemed_at guard catches a concurrent redemption of the code.
		res := tx.Model(&Voucher{}).
			Where("id = ? AND redeemed_at IS NULL", v.ID).
			Updates(map[string]any{"user_id": u.ID, "redeemed_at": time.Now().UTC()})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrVoucherUsed
		}
		return nil
	})
}
