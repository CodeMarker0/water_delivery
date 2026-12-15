package shop

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"strings"
	"time"

	"gorm.io/gorm"
)

type Benefits struct {
	Member   Member   `json:"member"`
	Coupons  []Coupon `json:"coupons"`
	Offer    Offer    `json:"offer"`
	Referral string   `json:"referral,omitempty"`
}

func (s *Service) Benefits(ctx context.Context, id uint64) (Benefits, error) {
	var b Benefits
	var err error
	b.Member, err = s.Member(ctx, id)
	if err != nil {
		return b, err
	}
	db := s.DB.WithContext(ctx)
	if b.Member.Role != RoleCustomer {
		p, e := access(db, id)
		if e != nil {
			return b, e
		}
		if p.Suspended {
			b.Member.Role = RoleCustomer
			b.Member.Subscriptions = 0
			b.Member.Name = ""
		}
	}
	if err = db.First(&b.Offer, 1).Error; err != nil {
		return b, err
	}
	if b.Offer.Referral > 0 {
		b.Referral = b.Member.Invite
	}
	err = db.Where("customer_id = ? AND used_by = ? AND expires_at > ?", id, "", s.Now().UnixMilli()).Order("expires_at, id").Find(&b.Coupons).Error
	return b, err
}

func (s *Service) Offer(ctx context.Context) (Offer, error) {
	var o Offer
	err := s.DB.WithContext(ctx).First(&o, 1).Error
	return o, err
}

func (s *Service) SaveOffer(ctx context.Context, a Scope, o Offer) error {
	o.ID = 1
	for _, v := range []int64{o.Recharge, o.Bonus, o.Welcome, o.Referral, o.Minimum} {
		if v < 0 || v > 1000000 {
			return Invalid
		}
	}
	if (o.Recharge != 0 && o.Recharge < 100) || o.Bonus > o.Recharge || o.Days < 1 || o.Days > 365 {
		return Invalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		auth, err := a.verify(tx, true)
		if err != nil {
			return err
		}
		if err = tx.Save(&o).Error; err != nil {
			return err
		}
		return entry(tx, auth, Entry{Category: "offers", Kind: "offer", CreatedAt: s.Now().UnixMilli(),
			Note: fmt.Sprintf("充值 %d 赠 %d，新客 %d，推荐 %d，门槛 %d 分，有效 %d 天", o.Recharge, o.Bonus, o.Welcome, o.Referral, o.Minimum, o.Days)})
	})
}

func issue(tx *gorm.DB, m Member, title string, amount, minimum int64, days int, source string, a Scope, now int64) error {
	c := Coupon{ID: randomID("C"), CustomerID: m.CustomerID, Title: title, Amount: amount, Minimum: minimum, Source: source,
		CreatedAt: now, ExpiresAt: time.UnixMilli(now).Add(time.Duration(days) * 24 * time.Hour).UnixMilli()}
	if err := tx.Create(&c).Error; err != nil {
		return err
	}
	return entry(tx, a, Entry{Category: "offers", Kind: "coupon", Member: m.Code, Reference: c.ID, Amount: amount, Note: title, CreatedAt: now})
}

type CouponInput struct {
	Code    string `json:"code"`
	Title   string `json:"title"`
	Amount  int64  `json:"amount"`
	Minimum int64  `json:"minimum"`
	Days    int    `json:"days"`
}

func (s *Service) Issue(ctx context.Context, a Scope, key string, in CouponInput) error {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Title = strings.TrimSpace(in.Title)
	if !validKey.MatchString(key) || !memberCode.MatchString(in.Code) || !validText(in.Title, 28) || in.Title == "" || in.Amount < 1 || in.Amount > 1000000 || in.Minimum < 0 || in.Minimum > 1000000 || in.Days < 1 || in.Days > 365 {
		return Invalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		auth, err := a.verify(tx, true)
		if err != nil {
			return err
		}
		var m Member
		if err = locked(tx).Where("code = ?", in.Code).Take(&m).Error; err != nil {
			return notFound(err)
		}
		source := "manual:" + key
		var old Coupon
		err = tx.Where("source = ?", source).Take(&old).Error
		if err == nil {
			if old.CustomerID != m.CustomerID || old.Title != in.Title || old.Amount != in.Amount || old.Minimum != in.Minimum || old.ExpiresAt-old.CreatedAt != int64(in.Days)*86400000 {
				return ReusedKey
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return issue(tx, m, in.Title, in.Amount, in.Minimum, in.Days, source, auth, s.Now().UnixMilli())
	})
}

// Visiting a share does not earn a coupon. An attribution is first-touch,
// immutable and accepted only before the new customer's first order.
func (s *Service) Refer(ctx context.Context, id uint64, token string) error {
	if !invitation.MatchString(token) {
		return Invalid
	}
	return s.withCustomer(ctx, id, func(tx *gorm.DB, c *Customer) error {
		m, err := account(tx, c.ID, s.Now().UnixMilli())
		if err != nil {
			return err
		}
		if m.Invite == token || m.Referrer != 0 || m.FirstSale != "" {
			return nil
		}
		var cfg Offer
		if err = tx.First(&cfg, 1).Error; err != nil {
			return err
		}
		if cfg.Referral <= 0 {
			return nil
		}
		var n int64
		if err = tx.Model(&Order{}).Where("customer_id = ?", id).Count(&n).Error; err != nil {
			return err
		}
		if n != 0 {
			return nil
		}
		var ref Member
		if err = tx.Where("invite = ?", token).Take(&ref).Error; errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if ref.CustomerID == id || ref.Referrer == id {
			return nil
		}
		return tx.Model(&m).Update("referrer", ref.CustomerID).Error
	})
}

// splitWallet allocates one debit using the balances immediately before it.
// All amounts are nonnegative cents. A returnable deposit cannot consume gift
// credit, so the maximum debit is also bounded by principal plus net goods.
func splitWallet(principal, gift, total, goods int64) (paidPrincipal, paidGift int64) {
	available := uint64(principal) + uint64(gift)
	if available == 0 || total == 0 {
		return 0, 0
	}
	paid := min(uint64(total), uint64(principal)+uint64(min(gift, goods)))
	// Use a wide product, round only the gift share to the nearest cent (half
	// up), and assign the remainder to principal. Never round two shares.
	hi, lo := bits.Mul64(paid, uint64(gift))
	share, remainder := bits.Div64(hi, lo, available)
	if remainder >= available-remainder {
		share++
	}
	paidGift = min(int64(share), goods)
	return int64(paid) - paidGift, paidGift
}

func computeBenefits(tx *gorm.DB, id uint64, in Purchase, q *Quote, now int64, lockedMember *Member) (OrderInfo, error) {
	var info OrderInfo
	info.CashDue = q.Total
	if in.CouponID != "" {
		if len(in.CouponID) > 32 {
			return info, Invalid
		}
		var c Coupon
		db := tx
		if lockedMember != nil {
			db = locked(tx)
		}
		err := db.Where("id = ? AND customer_id = ? AND used_by = ? AND expires_at > ?", in.CouponID, id, "", now).Take(&c).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return info, CouponUnavailable
		}
		if err != nil {
			return info, err
		}
		if q.Subtotal < c.Minimum {
			return info, CouponUnavailable
		}
		info.CouponID = c.ID
		info.Discount = min(q.Subtotal, c.Amount)
		q.Total -= info.Discount
	}
	if in.UseWallet {
		m := lockedMember
		if m == nil {
			m = &Member{}
			if err := tx.Where("customer_id = ?", id).Take(m).Error; err != nil {
				return info, notFound(err)
			}
		}
		if m.Principal < 0 || m.Gift < 0 {
			return info, PriceChanged
		}
		info.PrincipalPaid, info.GiftPaid = splitWallet(m.Principal, m.Gift, q.Total, q.Subtotal-info.Discount)
	}
	info.CashDue = q.Total - info.GiftPaid - info.PrincipalPaid
	return info, nil
}

func (s *Service) CustomerQuote(ctx context.Context, id uint64, in Purchase) (Quote, error) {
	var q Quote
	now := s.Now()
	tx := s.DB.WithContext(ctx)
	if err := mayOrder(tx, id); err != nil {
		return q, err
	}
	q, err := makeQuote(tx, in, now)
	if err != nil {
		return q, err
	}
	x, err := computeBenefits(tx, id, in, &q, now.UnixMilli(), nil)
	q.Extra = &x
	return q, err
}

func walletEntry(tx *gorm.DB, m *Member, a Scope, principal, gift, cash int64, kind, ref string, now int64) error {
	if m.Principal+principal < 0 || m.Gift+gift < 0 {
		return PriceChanged
	}
	m.Principal += principal
	m.Gift += gift
	if err := tx.Model(m).Select("principal", "gift").Updates(m).Error; err != nil {
		return err
	}
	return entry(tx, a, Entry{Category: "funds", Kind: kind, Reference: ref, Member: m.Code, Principal: principal, Gift: gift, Cash: cash,
		Amount: principal + gift, Balance: m.Principal + m.Gift, CreatedAt: now})
}

func applyOrder(tx *gorm.DB, o Order, m *Member, x OrderInfo, now int64) error {
	x.OrderID = o.ID
	a := Scope{CustomerID: o.CustomerID}
	if x.CouponID != "" {
		res := tx.Model(&Coupon{}).Where("id = ? AND customer_id = ? AND used_by = ?", x.CouponID, o.CustomerID, "").Update("used_by", o.ID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return CouponUnavailable
		}
		if err := entry(tx, a, Entry{Category: "offers", Kind: "redeem", Member: m.Code, Reference: o.ID, Amount: x.Discount, CreatedAt: now}); err != nil {
			return err
		}
	}
	if x.PrincipalPaid+x.GiftPaid > 0 {
		if err := walletEntry(tx, m, a, -x.PrincipalPaid, -x.GiftPaid, 0, "spend", o.ID, now); err != nil {
			return err
		}
	}
	if err := tx.Create(&x).Error; err != nil {
		return err
	}
	return entry(tx, a, Entry{Category: "orders", Kind: "place", Reference: o.ID, Member: m.Code, Amount: o.Total, CreatedAt: now})
}

func refund(tx *gorm.DB, o Order, m *Member, x OrderInfo, a Scope, now int64) error {
	if x.CollectedAt > 0 || x.SettledAt > 0 {
		return Conflict
	}
	if x.CouponID != "" {
		res := tx.Model(&Coupon{}).Where("id = ? AND customer_id = ? AND used_by = ?", x.CouponID, o.CustomerID, o.ID).Update("used_by", "")
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return Conflict
		}
		if err := entry(tx, a, Entry{Category: "offers", Kind: "restore", Member: m.Code, Reference: o.ID, Amount: x.Discount, CreatedAt: now}); err != nil {
			return err
		}
	}
	if x.PrincipalPaid+x.GiftPaid > 0 {
		return walletEntry(tx, m, a, x.PrincipalPaid, x.GiftPaid, 0, "refund", o.ID, now)
	}
	return nil
}

func settle(tx *gorm.DB, o Order, m *Member, x *OrderInfo, a Scope, now int64) error {
	if o.State != "done" || (x.CashDue > 0 && x.CollectedAt == 0) || x.SettledAt != 0 {
		return nil
	}
	x.SettledAt = now
	if err := entry(tx, a, Entry{Category: "funds", Kind: "sale", Reference: o.ID, Member: m.Code, Amount: o.Total, CreatedAt: now}); err != nil {
		return err
	}
	if m.FirstSale != "" || o.Subtotal-x.Discount-x.GiftPaid <= 0 {
		return nil
	}
	if err := tx.Model(m).Update("first_sale", o.ID).Error; err != nil {
		return err
	}
	if m.Referrer == 0 || m.Referrer == m.CustomerID {
		return nil
	}
	var offer Offer
	if err := tx.First(&offer, 1).Error; err != nil {
		return err
	}
	if offer.Referral <= 0 {
		return nil
	}
	var ref Member
	if err := tx.Where("customer_id = ?", m.Referrer).Take(&ref).Error; err != nil {
		return err
	}
	return issue(tx, ref, "新客首单礼券", offer.Referral, offer.Minimum, offer.Days, "ref:"+m.Code, Scope{}, now)
}
