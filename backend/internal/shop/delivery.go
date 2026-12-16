package shop

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

func attach(tx *gorm.DB, a Scope, orders []*Order) error {
	if len(orders) == 0 {
		return nil
	}
	ids := make([]string, 0, len(orders))
	for _, o := range orders {
		ids = append(ids, o.ID)
	}
	if a.owner() {
		var pending []string
		for _, o := range orders {
			if o.State == "review" {
				pending = append(pending, o.ID)
			}
		}
		if len(pending) > 0 {
			var reviews []OrderReview
			if err := tx.Where("order_id IN ?", pending).Find(&reviews).Error; err != nil {
				return err
			}
			reasons := map[string]string{}
			for _, v := range reviews {
				reasons[v.OrderID] = v.Reason
			}
			for _, o := range orders {
				o.ReviewReason = reasons[o.ID]
			}
		}
	}
	var extras []OrderInfo
	if err := tx.Where("order_id IN ?", ids).Find(&extras).Error; err != nil {
		return err
	}
	byID := make(map[string]OrderInfo, len(extras))
	for _, x := range extras {
		byID[x.OrderID] = x
	}
	targets := map[string]**MapPoint{}
	for _, o := range orders {
		x, exists := byID[o.ID]
		if !exists {
			x = OrderInfo{OrderID: o.ID, CashDue: o.Total, Legacy: o.State == "done" || o.State == "cancelled"}
		}
		o.Extra = &x
		redact(o, a)
		if o.Address.Phone != "" && o.State != "done" && o.State != "cancelled" {
			targets["o:"+o.ID] = &o.Address.Location
			if a.Merchant {
				targets["d:"+o.ID] = &o.DeliveryLocation
			}
		}
	}
	return loadPoints(tx, targets)
}

func redact(o *Order, a Scope) {
	x := o.Extra
	if !a.Merchant {
		x.AcceptedBy = ""
		x.AcceptedName = ""
		x.Courier = ""
		x.CourierName = ""
		return
	}
	if len(o.Lines) > 0 {
		o.Ticket = workTicket(o.CreatedAt, o.Lines[0].ID)
	}
	if a.Role == RoleCourier {
		if x.Courier != a.Code || o.State == "cancelled" || o.State == "done" {
			o.Address = Contact{}
			o.Note = ""
		}
		x.CouponID = ""
		x.PrincipalPaid = 0
		x.GiftPaid = 0
	}
}

// The order row protects both state transitions and the accompanying assignment,
// settlement, wallet entries, and any one-time referral reward.
func (s *Service) UpdateOrder(ctx context.Context, scope Scope, id, action, assignee string) (Order, error) {
	var o Order
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		a := scope
		if scope.Merchant {
			a, err = scope.verify(tx, false)
			if err != nil {
				return err
			}
		} else if action != "cancel" && action != "receive" {
			return Forbidden
		}
		if err = includeLines(locked(a.orders(tx))).Where("id = ?", id).Take(&o).Error; err != nil {
			return notFound(err)
		}
		var x OrderInfo
		err = tx.Where("order_id = ?", o.ID).Take(&x).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Historical final orders have no collection evidence. Never permit a
			// synthetic collection to be entered against a pre-upgrade receipt.
			if o.State == "done" || o.State == "cancelled" {
				return Conflict
			}
			x = OrderInfo{OrderID: o.ID, CashDue: o.Total}
		} else if err != nil {
			return err
		}
		now := s.Now()
		ms := now.UnixMilli()
		actor, name := a.operator()
		if a.Role == RoleCourier {
			switch action {
			case "accept":
			case "claim":
				if x.AcceptedBy != SystemReceiver || x.Courier != "" {
					return Forbidden
				}
			case "assign", "dispatch":
				if x.Courier != "" {
					if action == "assign" || x.Courier != actor {
						return Forbidden
					}
				} else if x.AcceptedBy != actor {
					return Forbidden
				}
			case "complete", "collect":
				if x.Courier != actor {
					return Forbidden
				}
			default:
				return Forbidden
			}
		}
		customer, err := account(tx, o.CustomerID, ms)
		if err != nil {
			return err
		}
		event := Entry{Category: "orders", Kind: action, Reference: o.ID, Member: customer.Code, CreatedAt: ms}
		dispatchKind := ""
		switch action {
		case "claim":
			if actor == "" || a.CustomerID == 0 || x.AcceptedBy != SystemReceiver || x.Courier != "" || (o.State != "accepted" && o.State != "scheduled") {
				return Conflict
			}
			x.Courier, x.CourierName = actor, name
		case "assign":
			assignee = strings.ToUpper(strings.TrimSpace(assignee))
			if o.State != "accepted" && o.State != "scheduled" && o.State != "delivering" {
				return Conflict
			}
			if assignee == x.Courier {
				return Conflict
			}
			if !memberCode.MatchString(assignee) {
				return InvalidMember
			}
			var m Member
			err = activeStaff(locked(tx)).Where("code = ? AND role IN ?", assignee, []string{RoleOwner, RoleCourier}).Take(&m).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return InvalidMember
			}
			if err != nil {
				return err
			}
			event.Note = m.Name
			if x.CourierName != "" {
				event.Note = x.CourierName + " → " + m.Name
			}
			x.Courier, x.CourierName = m.Code, m.Name
			if actor != m.Code {
				if err = queueNotices(tx, o.ID, "assign", m.Code, ms); err != nil {
					return err
				}
			}
		case "collect":
			if o.State != "done" || x.CashDue <= 0 || x.CollectedAt != 0 {
				return Conflict
			}
			x.CollectedAt = ms
			event.Category = "funds"
			event.Cash = x.CashDue
			event.Amount = x.CashDue
		default:
			next, e := transition(o, a.Merchant, action, now)
			if e != nil {
				return e
			}
			if action == "approve" {
				if !a.owner() {
					return Forbidden
				}
				if err = reserveStock(tx, o, ms); err != nil {
					return err
				}
				o.State = next
				dispatchKind, err = prepareDispatch(tx, &o, &x, now)
				if err != nil {
					return err
				}
				next = o.State
			}
			if action == "accept" {
				x.AcceptedBy, x.AcceptedName = actor, name
			}
			if action == "dispatch" && x.Courier == "" {
				x.Courier, x.CourierName = actor, name
			}
			o.State = next
			if next == "done" || next == "cancelled" {
				o.FinishedAt = ms
			}
		}
		if o.State == "cancelled" || o.State == "done" {
			if err = tx.Where("reference IN ?", []string{"o:" + o.ID, "d:" + o.ID}).Delete(&DeliveryPoint{}).Error; err != nil {
				return err
			}
			if o.State == "cancelled" {
				if err = releaseStock(tx, o, a, ms); err != nil {
					return err
				}
				if err = refund(tx, o, &customer, x, a, ms); err != nil {
					return err
				}
			} else if err = settle(tx, o, &customer, &x, a, ms); err != nil {
				return err
			}
		}
		if err = tx.Save(&x).Error; err != nil {
			return err
		}
		o.UpdatedAt = max(o.UpdatedAt+1, ms)
		if err = tx.Model(&o).Updates(map[string]any{"state": o.State, "finished_at": o.FinishedAt, "updated_at": o.UpdatedAt}).Error; err != nil {
			return err
		}
		if err = entry(tx, a, event); err != nil {
			return err
		}
		if dispatchKind != "" {
			if err = publishDispatch(tx, o, customer, dispatchKind, ms); err != nil {
				return err
			}
		}
		o.Extra = &x
		redact(&o, a)
		if o.Address.Phone != "" && o.State != "done" && o.State != "cancelled" {
			o.Address.Location, err = getPoint(tx, "o:"+o.ID)
			if err == nil && a.Merchant && o.Address.Location == nil {
				o.DeliveryLocation, err = getPoint(tx, "d:"+o.ID)
			}
			return err
		}
		return nil
	})
	return o, err
}
