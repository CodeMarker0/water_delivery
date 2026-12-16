package shop

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

func (s *Service) Subscribe(ctx context.Context, actor Scope, enable bool, recipient string) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		a, err := actor.verify(tx, false)
		if err != nil {
			return err
		}
		if a.CustomerID == 0 {
			return Forbidden
		}
		updates := map[string]any{"subscriptions": 0}
		if enable {
			if recipient == "" {
				return Invalid
			}
			updates["recipient"] = recipient
			updates["subscriptions"] = gorm.Expr("CASE WHEN subscriptions < 99 THEN subscriptions + 1 ELSE subscriptions END")
		} else {
			if err = tx.Model(&Notice{}).Where("member = ? AND state = ?", a.Code, "queued").Update("state", "cancelled").Error; err != nil {
				return err
			}
		}
		return tx.Model(&Member{}).Where("customer_id = ?", a.CustomerID).Updates(updates).Error
	})
}

func queueNotices(tx *gorm.DB, order, kind, to string, now int64) error {
	db := activeStaff(tx.Model(&Member{})).Where("role IN ? AND subscriptions > 0 AND recipient <> ''", []string{RoleCourier, RoleOwner})
	if kind == "review" {
		db = db.Where("role = ?", RoleOwner)
	}
	if to != "" {
		db = db.Where("code = ?", to)
	}
	var codes []string
	if err := db.Pluck("code", &codes).Error; err != nil {
		return err
	}
	if len(codes) == 0 {
		return nil
	}
	items := make([]Notice, 0, len(codes))
	for _, code := range codes {
		items = append(items, Notice{Member: code, OrderID: order, Kind: kind, State: "queued", DueAt: now, CreatedAt: now})
	}
	return tx.CreateInBatches(&items, 100).Error
}

// Every order has at least one immutable line. Its first line ID is
// unique across orders and provides a stable numeric ticket for WeChat.
func workTicket(placed int64, first uint64) string {
	if first == 0 {
		return ""
	}
	return fmt.Sprintf("%s%06d", time.UnixMilli(placed).In(location).Format("060102"), first)
}

type DeliveryNotice struct {
	Notice
	Recipient string
	Ticket    string
	PlacedAt  int64
}

// Claim before network I/O. Do not retry uncertain sends (a one-off WeChat
// authorization could otherwise be spent twice). Explicit temporary rejections
// may be retried with the same reserved permission.
func (s *Service) NextNotice(ctx context.Context) (DeliveryNotice, bool, error) {
	var out DeliveryNotice
	var send bool
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := s.Now().UnixMilli()
		var n Notice
		err := locked(tx).Where("state = ? AND due_at <= ?", "queued", now).Order("id").Take(&n).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var m Member
		err = locked(tx).Where("code = ?", n.Member).Take(&m).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		perm, err := access(locked(tx), m.CustomerID)
		if err != nil {
			return err
		}
		query := tx.Model(&Order{}).Where("id = ?", n.OrderID)
		if n.Kind == "review" {
			query = query.Where("state = ?", "review")
		} else if n.Kind == "auto" {
			query = query.Where("state IN ? AND id IN (SELECT order_id FROM order_infos WHERE accepted_by = ? AND courier = '')", []string{"accepted", "scheduled"}, SystemReceiver)
		} else if n.Kind == "new" {
			query = query.Where("state = ?", "pending")
		} else {
			query = query.Where("state IN ? AND id IN (SELECT order_id FROM order_infos WHERE courier = ?)", []string{"scheduled", "accepted", "delivering"}, n.Member)
		}
		var target struct {
			CreatedAt int64
			FirstLine uint64
		}
		err = query.Select("orders.created_at, (SELECT MIN(id) FROM order_lines WHERE order_id=orders.id) AS first_line").Scan(&target).Error
		if err != nil {
			return err
		}
		if perm.Suspended || (n.Kind == "review" && m.Role != RoleOwner) || target.FirstLine == 0 || now-n.CreatedAt > 600000 || (m.Role != RoleOwner && m.Role != RoleCourier) || m.Recipient == "" || (n.Attempts == 0 && m.Subscriptions == 0) {
			return tx.Model(&n).Update("state", "skipped").Error
		}
		if n.Attempts == 0 {
			if err = tx.Model(&m).Update("subscriptions", m.Subscriptions-1).Error; err != nil {
				return err
			}
		}
		n.State = "sending"
		n.Attempts++
		send = true
		out = DeliveryNotice{Notice: n, Recipient: m.Recipient, PlacedAt: target.CreatedAt, Ticket: workTicket(target.CreatedAt, target.FirstLine)}
		return tx.Save(&n).Error
	})
	return out, send, err
}

func (s *Service) FinishNotice(ctx context.Context, n Notice, status string) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if status == "denied" {
			if err := tx.Model(&Member{}).Where("code = ?", n.Member).Update("subscriptions", 0).Error; err != nil {
				return err
			}
		}
		if status == "retry" {
			status = "failed"
			if n.Attempts < 3 {
				status = "queued"
				n.DueAt = s.Now().UnixMilli() + int64(n.Attempts)*15000
			}
		}
		return tx.Model(&Notice{}).Where("id = ? AND state = ?", n.ID, "sending").Updates(map[string]any{"state": status, "due_at": n.DueAt}).Error
	})
}
