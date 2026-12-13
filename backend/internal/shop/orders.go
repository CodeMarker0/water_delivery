package shop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PlaceInput struct {
	Purchase
	AddressID     string `json:"addressId"`
	Note          string `json:"note"`
	ExpectedTotal int64  `json:"expectedTotal"`
}

var validKey = regexp.MustCompile("^[a-z0-9_-]{16,64}$")

func includeLines(db *gorm.DB) *gorm.DB {
	return db.Preload("Lines", func(db *gorm.DB) *gorm.DB { return db.Order("id ASC") })
}

// A single customer lock serializes retries and address edits only for this customer.
// The uniqueness constraint persists across restarts, Redis expiry and concurrent requests.
func (s *Service) Place(ctx context.Context, owner uint64, key string, in PlaceInput) (Order, bool, error) {
	in.Note = strings.TrimSpace(in.Note)
	if !validKey.MatchString(key) || in.AddressID == "" || len(in.AddressID) > 32 || !validText(in.Note, 80) {
		return Order{}, false, Invalid
	}
	encoded, err := json.Marshal(in)
	if err != nil {
		return Order{}, false, err
	}
	hash := sha256.Sum256(encoded)
	fingerprint := hex.EncodeToString(hash[:])
	var order Order
	var replay bool
	err = s.withCustomer(ctx, owner, func(tx *gorm.DB, customer *Customer) error {
		err := includeLines(tx).Where("customer_id = ? AND request_key = ?", owner, key).Take(&order).Error
		if err == nil {
			if order.RequestHash != fingerprint {
				return ReusedKey
			}
			replay = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var address Address
		if err := tx.Where("customer_id = ? AND id = ?", owner, in.AddressID).Take(&address).Error; err != nil {
			return notFound(err)
		}
		now := s.Now()
		q, err := makeQuote(tx.Clauses(clause.Locking{Strength: "UPDATE"}), in.Purchase, now)
		if err != nil {
			return err
		}
		if q.Total != in.ExpectedTotal {
			return PriceChanged
		}
		order = Order{
			ID: randomID("QY"), CustomerID: owner, RequestKey: key, RequestHash: fingerprint,
			State: "pending", Address: address.Contact, Note: in.Note,
			SlotID: q.Slot.ID, StartsAt: q.Slot.StartsAt, EndsAt: q.Slot.EndsAt,
			Amounts: q.Amounts, Lines: q.Lines, CreatedAt: now.UnixMilli(),
		}
		return tx.Create(&order).Error
	})
	return order, replay, err
}

// Scope is created only from the verified customer session or the merchant middleware.
type Scope struct {
	CustomerID uint64
	Merchant   bool
}

func (scope Scope) orders(db *gorm.DB) *gorm.DB {
	if !scope.Merchant {
		return db.Where("customer_id = ?", scope.CustomerID)
	}
	return db
}

func (s *Service) Find(ctx context.Context, scope Scope, id string) (Order, error) {
	var order Order
	err := includeLines(scope.orders(s.DB.WithContext(ctx))).Where("id = ?", id).Take(&order).Error
	return order, notFound(err)
}

func (s *Service) List(ctx context.Context, scope Scope, state string, offset, limit int) ([]Order, error) {
	var orders []Order
	query := scope.orders(s.DB.WithContext(ctx))
	switch state {
	case "", "all":
	case "active":
		query = query.Where("state IN ?", []string{"pending", "accepted", "scheduled", "delivering"})
	case "pending", "accepted", "scheduled", "delivering", "done", "cancelled":
		query = query.Where("state = ?", state)
	default:
		return nil, Invalid
	}
	if offset < 0 || limit < 1 || limit > 100 {
		return nil, Invalid
	}
	err := includeLines(query).Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&orders).Error
	return orders, err
}

func transition(o Order, merchant bool, action string, now time.Time) (string, error) {
	switch action {
	case "cancel":
		if o.State == "pending" || o.State == "accepted" || o.State == "scheduled" || (merchant && o.State == "delivering") {
			return "cancelled", nil
		}
	case "accept":
		if merchant && o.State == "pending" {
			if o.SlotID != "soon" && o.StartsAt > now.UnixMilli() {
				return "scheduled", nil
			}
			return "accepted", nil
		}
	case "dispatch":
		if merchant && (o.State == "accepted" || o.State == "scheduled") {
			return "delivering", nil
		}
	case "complete":
		if merchant && o.State == "delivering" {
			return "done", nil
		}
	case "receive":
		if !merchant && o.State == "delivering" {
			return "done", nil
		}
	default:
		return "", Invalid
	}
	return "", Conflict
}

func (s *Service) Change(ctx context.Context, scope Scope, id, action string) (Order, error) {
	var o Order
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := includeLines(scope.orders(tx)).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&o).Error
		if err != nil {
			return notFound(err)
		}
		now := s.Now()
		next, err := transition(o, scope.Merchant, action, now)
		if err != nil {
			return err
		}
		o.State = next
		if next == "done" || next == "cancelled" {
			o.FinishedAt = now.UnixMilli()
		}
		return tx.Model(&o).Select("State", "FinishedAt", "UpdatedAt").Updates(&o).Error
	})
	return o, err
}
