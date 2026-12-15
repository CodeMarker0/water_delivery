package shop

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"time"
)

type StaffAccess struct {
	CustomerID uint64 `gorm:"primaryKey;autoIncrement:false"`
	Version    string `gorm:"size:32;not null"`
	Suspended  bool   `gorm:"not null"`
}

type AuditEvent struct {
	ID        uint64 `gorm:"primaryKey" json:"id"`
	Event     string `gorm:"size:32;not null" json:"event"`
	Actor     string `gorm:"size:16;not null;index" json:"actor"`
	Channel   string `gorm:"size:12;not null" json:"channel"`
	Target    string `gorm:"size:40;not null" json:"target"`
	CreatedAt int64  `gorm:"index;not null" json:"createdAt"`
}

// Audit identifiers are server-selected. Never log a challenge, token,
// authorization code, raw URL, client-provided text or contact details.
func audit(db *gorm.DB, a Scope, event, target string, now int64) error {
	channel := "mini"
	if a.Web {
		channel = "web"
	} else if a.CustomerID == 0 {
		channel = "system"
	}
	return db.Create(&AuditEvent{Event: event, Actor: a.Code, Channel: channel, Target: target, CreatedAt: now}).Error
}
func (s *Service) Audit(ctx context.Context, a Scope, event, target string) error {
	return audit(s.DB.WithContext(ctx), a, event, target, s.Now().UnixMilli())
}
func (s *Service) SecurityEvents(ctx context.Context, a Scope, offset, limit int) ([]AuditEvent, error) {
	if !a.owner() {
		return nil, Forbidden
	}
	if limit < 1 || limit > 100 || offset < 0 {
		return nil, Invalid
	}
	var rows []AuditEvent
	err := s.DB.WithContext(ctx).Order("id DESC").Offset(offset).Limit(limit).Find(&rows).Error
	return rows, err
}

func access(db *gorm.DB, id uint64) (StaffAccess, error) {
	var p StaffAccess
	err := db.Where("customer_id = ?", id).Take(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return StaffAccess{CustomerID: id}, nil
	}
	return p, err
}
func (s *Service) Access(ctx context.Context, id uint64) (StaffAccess, error) {
	return access(s.DB.WithContext(ctx), id)
}

func activeStaff(db *gorm.DB) *gorm.DB {
	return db.Where("customer_id NOT IN (SELECT customer_id FROM staff_accesses WHERE suspended = ?)", true)
}

func rotateAccess(tx *gorm.DB, m Member, suspended bool) error {
	p := StaffAccess{CustomerID: m.CustomerID, Version: randomID("v"), Suspended: suspended}
	return tx.Save(&p).Error
}

// Owner-set changes share a deterministic lock order. An emergency
// suspension need not wait for delivery reassignment.
func lockedOwners(tx *gorm.DB) (int, error) {
	var owners []Member
	if err := locked(tx).Select("customer_id").Where("role = ?", RoleOwner).Order("customer_id").Find(&owners).Error; err != nil {
		return 0, err
	}
	n := 0
	for _, m := range owners {
		p, err := access(locked(tx), m.CustomerID)
		if err != nil {
			return 0, err
		}
		if !p.Suspended {
			n++
		}
	}
	return n, nil
}

var lastOwner = &Problem{"last_owner", "至少保留一位可正常使用工作台的老板"}

func (s *Service) staffControl(ctx context.Context, actor Scope, code string, in MemberEdit) error {
	if in.ExpectedRole == RoleCustomer || in.ConfirmCode != code {
		return Invalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		n, err := lockedOwners(tx)
		if err != nil {
			return err
		}
		a, err := actor.verify(tx, true)
		if err != nil {
			return err
		}
		var m Member
		if err = locked(tx).Where("code = ?", code).Take(&m).Error; err != nil {
			return notFound(err)
		}
		if m.Role != in.ExpectedRole {
			return Conflict
		}
		current, err := access(locked(tx), m.CustomerID)
		if err != nil {
			return err
		}
		suspended := current.Suspended
		note := "撤销全部会话"
		switch in.Action {
		case "suspend", "resume":
			if a.CustomerID == m.CustomerID {
				return Forbidden
			}
			suspended = in.Action == "suspend"
			if current.Suspended == suspended {
				return Conflict
			}
			if suspended && m.Role == RoleOwner && n <= 1 {
				return lastOwner
			}
			note = "恢复工作台权限"
			if suspended {
				note = "紧急停用工作台权限"
				if err = clearSubscriptions(tx, m); err != nil {
					return err
				}
			}
		case "revoke":
		default:
			return Invalid
		}
		if err = rotateAccess(tx, m, suspended); err != nil {
			return err
		}
		return entry(tx, a, Entry{Category: "team", Kind: in.Action, Member: m.Code, Note: note, CreatedAt: s.Now().UnixMilli()})
	})
}

func clearSubscriptions(tx *gorm.DB, m Member) error {
	if err := tx.Model(&Member{}).Where("customer_id = ?", m.CustomerID).Update("subscriptions", 0).Error; err != nil {
		return err
	}
	return tx.Model(&Notice{}).Where("member = ? AND state = ?", m.Code, "queued").Update("state", "cancelled").Error
}

// Visit history is intentionally short-lived. Keep financial records intact.
func (s *Service) TrimHistory(ctx context.Context) error {
	now := s.Now().In(location)
	cutoff := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location).AddDate(0, 0, 1-s.Limits.VisitDays)
	db := s.DB.WithContext(ctx)
	if err := db.Where("visit_day < ?", cutoff.UnixMilli()).Delete(&MemberVisit{}).Error; err != nil {
		return err
	}
	return db.Where("created_at < ?", now.AddDate(0, 0, -180).UnixMilli()).Delete(&AuditEvent{}).Error
}

// BootstrapOwner is for the server console only. Serialize with the
// optional first-sign-in flow and reject any station that already has an owner.
func (s *Service) BootstrapOwner(ctx context.Context, code string) error {
	if !memberCode.MatchString(code) {
		return InvalidMember
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var state StationSettings
		if err := locked(tx).First(&state, 1).Error; err != nil {
			return err
		}
		var owners []Member
		if err := locked(tx).Where("role = ?", RoleOwner).Order("customer_id").Find(&owners).Error; err != nil {
			return err
		}
		if len(owners) > 0 {
			return Conflict
		}
		var m Member
		if err := locked(tx).Where("code = ? AND role = ?", code, RoleCustomer).Take(&m).Error; err != nil {
			return notFound(err)
		}
		if err := mayOrder(tx, m.CustomerID); err != nil {
			return err
		}
		if err := rotateAccess(tx, m, false); err != nil {
			return err
		}
		if err := tx.Model(&m).Updates(map[string]any{"name": "管理员", "role": RoleOwner}).Error; err != nil {
			return err
		}
		if err := tx.Model(&state).Update("first_registration_done", true).Error; err != nil {
			return err
		}
		return entry(tx, Scope{}, Entry{Category: "team", Kind: "role", Member: m.Code, Note: "服务器初始化老板", CreatedAt: s.Now().UnixMilli()})
	})
}
