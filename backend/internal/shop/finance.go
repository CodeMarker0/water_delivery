package shop

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

func (s *Service) StartRecharge(ctx context.Context, id uint64, key string, amount, bonus int64) (Recharge, error) {
	var r Recharge
	if !validKey.MatchString(key) || amount <= 0 || bonus < 0 {
		return r, Invalid
	}
	err := s.withCustomer(ctx, id, func(tx *gorm.DB, _ *Customer) error {
		err := tx.Where("customer_id = ? AND attempt = ?", id, key).Take(&r).Error
		if err == nil {
			if r.Amount != amount || r.Bonus != bonus {
				return ReusedKey
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var o Offer
		if err = tx.First(&o, 1).Error; err != nil {
			return err
		}
		if o.Recharge == 0 {
			return PaymentUnavailable
		}
		if amount != o.Recharge || bonus != o.Bonus {
			return PriceChanged
		}
		m, err := account(tx, id, s.Now().UnixMilli())
		if err != nil {
			return err
		}
		r = Recharge{ID: randomID("R"), Member: m.Code, CustomerID: id, Attempt: key, Amount: amount, Bonus: bonus, State: "pending", CreatedAt: s.Now().UnixMilli()}
		return tx.Create(&r).Error
	})
	return r, err
}

func (s *Service) Recharge(ctx context.Context, id uint64, ref string) (Recharge, error) {
	var r Recharge
	db := s.DB.WithContext(ctx)
	if id != 0 {
		db = db.Where("customer_id = ?", id)
	}
	err := db.Where("id = ?", ref).Take(&r).Error
	return r, notFound(err)
}

func (s *Service) Recharges(ctx context.Context, a Scope, p Period, ref string, offset, limit int) ([]Recharge, error) {
	if !a.owner() {
		return nil, Forbidden
	}
	if limit < 1 || limit > 100 || offset < 0 || len(ref) > 64 {
		return nil, Invalid
	}
	db := p.query(s.DB.WithContext(ctx))
	if ref != "" {
		db = db.Where("id = ? OR member = ? OR transaction_id = ?", ref, ref, ref)
	}
	var rows []Recharge
	err := db.Order("created_at DESC, id DESC").Offset(offset).Limit(limit).Find(&rows).Error
	return rows, err
}

func (s *Service) CloseRecharge(ctx context.Context, id uint64, ref string) error {
	return s.DB.WithContext(ctx).Model(&Recharge{}).Where("customer_id = ? AND id = ? AND state = ?", id, ref, "pending").Update("state", "closed").Error
}

// Only after the payment provider's signature and transaction details have been
// verified. Credit the original offer once, even when webhooks and queries race.
func (s *Service) Credit(ctx context.Context, ref, transaction string, amount int64, customerID uint64) error {
	if transaction == "" || len(transaction) > 64 || customerID == 0 || amount <= 0 {
		return Invalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r Recharge
		err := locked(tx).Where("id = ?", ref).Take(&r).Error
		if err != nil {
			return notFound(err)
		}
		if r.Amount != amount || r.CustomerID != customerID {
			return Invalid
		}
		if r.State == "paid" && r.TransactionID != nil && *r.TransactionID == transaction {
			return nil
		}
		if r.State != "pending" {
			return Conflict
		}
		var m Member
		if err = locked(tx).Where("customer_id = ?", r.CustomerID).Take(&m).Error; err != nil {
			return err
		}
		now := s.Now().UnixMilli()
		r.PaidAt = now
		r.State = "paid"
		r.TransactionID = &transaction
		if err = tx.Save(&r).Error; err != nil {
			return err
		}
		return walletEntry(tx, &m, Scope{}, r.Amount, r.Bonus, r.Amount, "recharge", r.ID, now)
	})
}

type Summary struct {
	Deposits    int64 `json:"deposits"`
	Orders      int64 `json:"orders"`
	Sales       int64 `json:"sales"`
	SalesCount  int64 `json:"salesCount"`
	Collected   int64 `json:"collected"`
	Topups      int64 `json:"topups"`
	Gifts       int64 `json:"gifts"`
	Refund      int64 `json:"refund"`
	Spent       int64 `json:"spent"`
	Outstanding int64 `json:"outstanding"`
	Pending     int64 `json:"pending"`
	Waiting     int64 `json:"waiting"`
	Reviewing   int64 `json:"reviewing"`
	Balance     int64 `json:"balance"`
}

type Period struct{ From, Until int64 }

func Range(from, to string) (Period, error) {
	var p Period
	if from != "" {
		t, err := time.ParseInLocation("2006-01-02", from, location)
		if err != nil {
			return p, Invalid
		}
		p.From = t.UnixMilli()
	}
	if to != "" {
		t, err := time.ParseInLocation("2006-01-02", to, location)
		if err != nil {
			return p, Invalid
		}
		p.Until = t.AddDate(0, 0, 1).UnixMilli()
	}
	if p.Until != 0 && p.Until <= p.From {
		return p, Invalid
	}
	return p, nil
}

func (p Period) query(db *gorm.DB) *gorm.DB {
	if p.From != 0 {
		db = db.Where("created_at >= ?", p.From)
	}
	if p.Until != 0 {
		db = db.Where("created_at < ?", p.Until)
	}
	return db
}

func (s *Service) Summary(ctx context.Context, p Period) (Summary, error) {
	var r Summary
	db := s.DB.WithContext(ctx)
	err := p.query(db.Model(&Entry{})).Select(`
 COALESCE(SUM(CASE WHEN kind='sale' THEN amount ELSE 0 END),0) AS sales,
 COUNT(CASE WHEN kind='sale' THEN 1 END) AS sales_count,
 COALESCE(SUM(CASE WHEN kind='collect' THEN cash ELSE 0 END),0) AS collected,
 COALESCE(SUM(CASE WHEN kind='recharge' THEN cash ELSE 0 END),0) AS topups,
 COALESCE(SUM(CASE WHEN kind='recharge' THEN gift ELSE 0 END),0) AS gifts,
 COALESCE(SUM(CASE WHEN kind='refund' THEN amount ELSE 0 END),0) AS refund,
 COALESCE(SUM(CASE WHEN kind='spend' THEN -amount ELSE 0 END),0) AS spent`).Scan(&r).Error
	if err != nil {
		return r, err
	}
	if err = p.query(db.Model(&Order{})).Count(&r.Orders).Error; err != nil {
		return r, err
	}
	sales := p.query(db.Model(&Entry{})).Select("reference").Where("kind = ?", "sale")
	if err = db.Model(&Order{}).Where("id IN (?)", sales).Select("COALESCE(SUM(deposit),0)").Scan(&r.Deposits).Error; err != nil {
		return r, err
	}
	if err = db.Model(&Order{}).Where("state = ?", "review").Count(&r.Reviewing).Error; err != nil {
		return r, err
	}
	if err = db.Model(&Order{}).Where("state = ?", "pending").Count(&r.Pending).Error; err != nil {
		return r, err
	}
	if err = waitingOrders(db.Model(&Order{})).Count(&r.Waiting).Error; err != nil {
		return r, err
	}
	if err = db.Model(&OrderInfo{}).Joins("JOIN orders ON orders.id = order_infos.order_id").Where("orders.state = ? AND order_infos.collected_at = 0", "done").Select("COALESCE(SUM(order_infos.cash_due),0)").Scan(&r.Outstanding).Error; err != nil {
		return r, err
	}
	err = db.Model(&Member{}).Select("COALESCE(SUM(principal + gift),0)").Scan(&r.Balance).Error
	return r, err
}

func (s *Service) Entries(ctx context.Context, a Scope, p Period, category, ref string, offset, limit int) ([]Entry, error) {
	if limit < 1 || limit > 100 || offset < 0 || len(ref) > 40 {
		return nil, Invalid
	}
	db := s.DB.WithContext(ctx)
	if !a.Merchant {
		m, err := s.Member(ctx, a.CustomerID)
		if err != nil {
			return nil, err
		}
		db = db.Where("member = ? AND kind IN ?", m.Code, []string{"recharge", "spend", "refund"})
	} else if !a.owner() {
		return nil, Forbidden
	}
	if category != "" && category != "all" {
		switch category {
		case "orders", "funds", "team", "offers", "products", "inventory":
			db = db.Where("category = ?", category)
		default:
			return nil, Invalid
		}
	}
	if ref != "" {
		db = db.Where("(reference = ? OR member = ?)", ref, ref)
	}
	var records []Entry
	err := p.query(db).Order("id DESC").Offset(offset).Limit(limit).Find(&records).Error
	if !a.Merchant {
		for i := range records {
			records[i].Operator = ""
			records[i].Actor = ""
			records[i].Member = ""
		}
	}
	return records, err
}
