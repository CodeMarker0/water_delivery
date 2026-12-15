package shop

import (
	"context"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"gorm.io/gorm"
)

var (
	Invalid        = &Problem{"invalid_input", "请核对填写的信息"}
	Missing        = &Problem{"not_found", "记录不存在"}
	Unavailable    = &Problem{"unavailable_product", "商品不存在或已下架，请重新选购"}
	InvalidTime    = &Problem{"invalid_slot", "配送时段已失效，请重新选择"}
	InvalidReturns = &Problem{"invalid_returns", "退桶数量不能超过本次购买的循环桶数"}
	PriceChanged   = &Problem{"price_changed", "金额已变化，请刷新商品并重新确认"}
	Conflict       = &Problem{"state_conflict", "订单状态已变化，请刷新后重试"}
	ReusedKey      = &Problem{"key_reused", "同一提交标识不能用于不同订单内容"}
	AddressLimit   = &Problem{"address_limit", "最多可保存 30 个收货地址"}
)

type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Problem) Error() string { return e.Code }

type Rules struct {
	OpenHour         int   `json:"openHour"`
	CloseHour        int   `json:"closeHour"`
	PrepMinutes      int   `json:"prepMinutes"`
	DepositPerBarrel int64 `json:"depositPerBarrel"`
	QuantityLimit    int   `json:"quantityLimit"`
}

var Policy = Rules{OpenHour: 8, CloseHour: 21, PrepMinutes: 30, DepositPerBarrel: 3000, QuantityLimit: 99}
var location = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		panic(err)
	}
	return loc
}()

type Slot struct {
	ID       string `json:"id"`
	StartsAt int64  `json:"startsAt"`
	EndsAt   int64  `json:"endsAt"`
}

func Slots(at time.Time) []Slot {
	now := at.In(location)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	start := day.Add(time.Duration(Policy.OpenHour) * time.Hour)
	end := day.Add(time.Duration(Policy.CloseHour) * time.Hour)
	ready := now.Add(time.Duration(Policy.PrepMinutes) * time.Minute)
	var slots []Slot
	if !now.Before(start) && !ready.After(end) {
		slots = append(slots, Slot{"soon", now.UnixMilli(), ready.UnixMilli()})
	}
	for i := 0; i <= 2; i++ {
		for t := start.AddDate(0, 0, i); t.Before(end.AddDate(0, 0, i)); t = t.Add(time.Hour) {
			if t.Before(ready) {
				continue
			}
			slots = append(slots, Slot{strconv.FormatInt(t.UnixMilli(), 10), t.UnixMilli(), t.Add(time.Hour).UnixMilli()})
		}
	}
	return slots
}

type Purchase struct {
	Items     map[string]int `json:"items"`
	Returned  *int           `json:"returns"`
	SlotID    string         `json:"slotId"`
	CouponID  string         `json:"couponId,omitempty"`
	UseWallet bool           `json:"useWallet,omitempty"`
}
type Quote struct {
	Amounts
	Extra *OrderInfo  `json:"extra,omitempty"`
	Lines []OrderLine `json:"lines"`
	Slot  Slot        `json:"slot"`
}

func price(items map[string]int, returned int, products []Product) (Quote, error) {
	var q Quote
	if len(items) == 0 || len(items) > 50 {
		return q, Invalid
	}
	barrels := 0
	for _, p := range products {
		qty, exists := items[p.ID]
		if !exists || !p.Active {
			continue
		}
		if qty <= 0 || qty > Policy.QuantityLimit {
			return Quote{}, Invalid
		}
		if p.Stock != nil && int64(qty) > *p.Stock {
			return Quote{}, StockShortage
		}
		if p.Price <= 0 || p.Price > 100000000 {
			return Quote{}, Unavailable
		}
		q.Subtotal += int64(qty) * p.Price
		if p.Returnable {
			barrels += qty
		}
		q.Lines = append(q.Lines, OrderLine{ProductID: p.ID, Unit: p.Unit, Name: p.Name, Spec: p.Spec, Feature: p.Feature, Returnable: p.Returnable, Price: p.Price, Qty: qty})
	}
	if len(q.Lines) != len(items) {
		return Quote{}, Unavailable
	}
	if returned < 0 || returned > barrels {
		return Quote{}, InvalidReturns
	}
	q.Returned = returned
	q.Deposit = int64(barrels-returned) * Policy.DepositPerBarrel
	q.Total = q.Subtotal + q.Deposit
	return q, nil
}

func products(db *gorm.DB) ([]Product, error) {
	var out []Product
	err := db.Where("active = ?", true).Order("position ASC, id ASC").Find(&out).Error
	return out, err
}

func (s *Service) Catalog(ctx context.Context) ([]Product, error) {
	db := s.DB.WithContext(ctx)
	rows, err := products(db)
	if err != nil {
		return nil, err
	}
	_, err = decorateProducts(db, rows, false)
	return rows, err
}

func (s *Service) Quote(ctx context.Context, input Purchase) (Quote, error) {
	return makeQuote(s.DB.WithContext(ctx), input, s.Now())
}

func makeQuote(db *gorm.DB, input Purchase, now time.Time) (Quote, error) {
	if len(input.Items) == 0 || len(input.Items) > 50 {
		return Quote{}, Invalid
	}
	ids := make([]string, 0, len(input.Items))
	for id := range input.Items {
		if id == "" || len(id) > 32 {
			return Quote{}, Invalid
		}
		ids = append(ids, id)
	}
	var slot Slot
	for _, v := range Slots(now) {
		if v.ID == input.SlotID {
			slot = v
			break
		}
	}
	if slot.ID == "" {
		return Quote{}, InvalidTime
	}
	rows, err := products(db.Where("id IN ?", ids))
	if err != nil {
		return Quote{}, err
	}
	if _, err = decorateProducts(db.Session(&gorm.Session{NewDB: true}), rows, false); err != nil {
		return Quote{}, err
	}
	// A missing value requests the usual one-for-one exchange. Explicit zero
	// means no empties are coming back (a full deposit is due).
	returned := 0
	if input.Returned != nil {
		returned = *input.Returned
	} else {
		for _, p := range rows {
			if p.Returnable {
				returned += input.Items[p.ID]
			}
		}
	}
	q, err := price(input.Items, returned, rows)
	if err != nil {
		return Quote{}, err
	}
	q.Slot = slot
	return q, nil
}

func validText(text string, maxLen int) bool {
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= maxLen && !strings.ContainsRune(text, 0)
}
