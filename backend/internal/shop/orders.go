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
	AddressID      string `json:"addressId"`
	Note           string `json:"note"`
	ExpectedTotal  int64  `json:"expectedTotal"`
	ExpectedWallet int64  `json:"expectedWallet,omitempty"`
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
			return attach(tx, Scope{CustomerID: owner}, []*Order{&order})
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var address Address
		if err := tx.Where("customer_id = ? AND id = ?", owner, in.AddressID).Take(&address).Error; err != nil {
			return notFound(err)
		}
		now := s.Now()
		m, err := account(tx, owner, now.UnixMilli())
		if err != nil {
			return err
		}
		if err = mayOrder(tx, owner); err != nil {
			return err
		}
		q, err := makeQuote(tx.Clauses(clause.Locking{Strength: "UPDATE"}), in.Purchase, now)
		if err != nil {
			return err
		}
		x, err := computeBenefits(tx, owner, in.Purchase, &q, now.UnixMilli(), &m)
		if err != nil {
			return err
		}
		if q.Total != in.ExpectedTotal || x.GiftPaid+x.PrincipalPaid != in.ExpectedWallet {
			return PriceChanged
		}
		reason, err := s.checkOrder(tx, owner, m, now, q)
		if err != nil {
			return err
		}
		order = Order{
			ID: randomID("QY"), CustomerID: owner, RequestKey: key, RequestHash: fingerprint,
			State: "pending", Address: address.Contact, Note: in.Note,
			SlotID: q.Slot.ID, StartsAt: q.Slot.StartsAt, EndsAt: q.Slot.EndsAt,
			Amounts: q.Amounts, Lines: q.Lines, CreatedAt: now.UnixMilli(),
		}
		kind := "review"
		if reason != "" {
			order.State = "review"
		} else {
			kind, err = prepareDispatch(tx, &order, &x, now)
			if err != nil {
				return err
			}
		}
		if err = tx.Create(&order).Error; err != nil {
			return err
		}
		if reason != "" {
			if err = tx.Create(&OrderReview{OrderID: order.ID, Reason: reason}).Error; err != nil {
				return err
			}
		} else if err = reserveStock(tx, order, now.UnixMilli()); err != nil {
			return err
		}
		pin, e := getPoint(tx, "a:"+address.ID)
		if e != nil {
			return e
		}
		if pin != nil {
			if e = putPoint(tx, "o:"+order.ID, pin); e != nil {
				return e
			}
			order.Address.Location = pin
		}
		if err = applyOrder(tx, order, &m, x, now.UnixMilli()); err != nil {
			return err
		}
		order.Extra = &x
		redact(&order, Scope{CustomerID: owner})
		return publishDispatch(tx, order, m, kind, now.UnixMilli())
	})
	return order, replay, err
}

// Scope is created only from the verified customer session or the merchant middleware.
type Scope struct {
	CustomerID       uint64
	Merchant         bool
	Role, Code, Name string
	AccessVersion    string
	Web              bool
}

func (scope Scope) orders(db *gorm.DB) *gorm.DB {
	if !scope.Merchant {
		return db.Where("customer_id = ?", scope.CustomerID)
	}
	if scope.Role == RoleCourier {
		return db.Where("(state = ? OR id IN (SELECT order_id FROM order_infos WHERE accepted_by = ? OR courier = ?) OR (state IN ? AND id IN (SELECT order_id FROM order_infos WHERE accepted_by = ? AND courier = '')))", "pending", scope.Code, scope.Code, []string{"accepted", "scheduled"}, SystemReceiver)
	}
	return db
}

func (s *Service) Find(ctx context.Context, scope Scope, id string) (Order, error) {
	var order Order
	db := s.DB.WithContext(ctx)
	err := includeLines(scope.orders(db)).Where("id = ?", id).Take(&order).Error
	if err == nil {
		err = attach(db, scope, []*Order{&order})
	}
	return order, notFound(err)
}

// Both reports and the workbench count the same orders awaiting a courier.
func waitingOrders(query *gorm.DB) *gorm.DB {
	return query.Where("(state = ? OR (state IN ? AND id IN (SELECT order_id FROM order_infos WHERE courier = '')))", "pending", []string{"accepted", "scheduled"})
}

func (s *Service) List(ctx context.Context, scope Scope, state string, offset, limit int) ([]Order, error) {
	var orders []Order
	query := scope.orders(s.DB.WithContext(ctx))
	switch state {
	case "", "all":
	case "active":
		query = query.Where("state IN ?", activeStates())
	case "waiting":
		if !scope.Merchant {
			return nil, Forbidden
		}
		query = waitingOrders(query)
	case "unpaid":
		if !scope.Merchant {
			return nil, Forbidden
		}
		query = query.Where("state = ? AND id IN (SELECT order_id FROM order_infos WHERE cash_due > 0 AND collected_at = 0)", "done")
	case "review", "pending", "accepted", "scheduled", "delivering", "done", "cancelled":
		query = query.Where("state = ?", state)
	default:
		return nil, Invalid
	}
	if offset < 0 || limit < 1 || limit > 100 {
		return nil, Invalid
	}
	err := includeLines(query).Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&orders).Error
	if err == nil {
		ptrs := make([]*Order, len(orders))
		for i := range orders {
			ptrs[i] = &orders[i]
		}
		err = attach(s.DB.WithContext(ctx), scope, ptrs)
	}
	return orders, err
}

func transition(o Order, merchant bool, action string, now time.Time) (string, error) {
	switch action {
	case "cancel":
		if o.State == "review" || o.State == "pending" || o.State == "accepted" || o.State == "scheduled" || (merchant && o.State == "delivering") {
			return "cancelled", nil
		}
	case "approve":
		if merchant && o.State == "review" {
			return "pending", nil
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
	return s.UpdateOrder(ctx, scope, id, action, "")
}
