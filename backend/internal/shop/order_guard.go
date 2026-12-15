package shop

import (
	"context"
	"gorm.io/gorm"
	"strings"
	"time"
)

var TooFrequent = &Problem{"order_frequency", "下单较频繁，请稍后再试"}
var TooManyOpen = &Problem{"open_orders", "未完成订单已达上限，请先处理已有订单"}

type OrderReview struct {
	OrderID string `gorm:"primaryKey;size:32"`
	Reason  string `gorm:"size:100;not null"`
}

// Called inside the existing per-customer transaction, after idempotency
// lookup. Only committed orders consume a place in the rolling time window.
func (s *Service) checkOrder(tx *gorm.DB, id uint64, m Member, at time.Time, q Quote) (string, error) {
	l := s.Limits
	var count int64
	if err := tx.Model(&Order{}).Where("customer_id = ? AND created_at > ?", id, at.Add(-time.Minute).UnixMilli()).Count(&count).Error; err != nil {
		return "", err
	}
	if count >= int64(l.OrdersPerMinute) {
		return "", TooFrequent
	}
	if err := tx.Model(&Order{}).Where("customer_id = ? AND state IN ?", id, activeStates()).Count(&count).Error; err != nil {
		return "", err
	}
	if count >= int64(l.OpenOrders) {
		return "", TooManyOpen
	}
	day := at.In(location)
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, location)
	// Staff-initiated cancellations must not penalize the customer.
	if err := tx.Model(&Entry{}).Where("member = ? AND kind = ? AND actor = ? AND created_at >= ? AND created_at < ?", m.Code, "cancel", "", start.UnixMilli(), start.AddDate(0, 0, 1).UnixMilli()).Count(&count).Error; err != nil {
		return "", err
	}
	var reasons []string
	if count > int64(l.CancelDay) {
		reasons = append(reasons, "当日取消较多")
	}
	barrels := 0
	for _, line := range q.Lines {
		if line.Returnable || line.Unit == "桶" {
			barrels += line.Qty
		}
	}
	if barrels > l.Barrels {
		reasons = append(reasons, "大批量订水")
	}
	if q.Total > int64(l.ReviewFen) {
		reasons = append(reasons, "大额订单")
	}
	return strings.Join(reasons, "、"), nil
}

func activeStates() []string {
	return []string{"review", "pending", "accepted", "scheduled", "delivering"}
}

// Only the caller's own opaque attempt can be recovered after an app restart.
func (s *Service) OrderAttempt(ctx context.Context, id uint64, key string) (string, error) {
	if !validKey.MatchString(key) {
		return "", Invalid
	}
	var o Order
	err := s.DB.WithContext(ctx).Select("id").Where("customer_id = ? AND request_key = ?", id, key).Take(&o).Error
	return o.ID, notFound(err)
}
