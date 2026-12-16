package shop

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var memberCode = regexp.MustCompile("^[A-Z2-7]{12}$")
var productCode = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,31}$")
var invitation = regexp.MustCompile("^[a-f0-9]{24}$")

func locked(db *gorm.DB) *gorm.DB {
	return db.Clauses(clause.Locking{Strength: "UPDATE"})
}

func account(tx *gorm.DB, id uint64, now int64) (Member, error) {
	var m Member
	err := locked(tx).Where("customer_id = ?", id).Take(&m).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return m, err
	}
	var bytes [8]byte
	rand.Read(bytes[:])
	m = Member{CustomerID: id, Code: base32.StdEncoding.EncodeToString(bytes[:])[:12], Invite: randomID(""), Role: RoleCustomer, CreatedAt: now}
	var previous Order
	err = tx.Select("id").Where("customer_id = ? AND state = ?", id, "done").Take(&previous).Error
	if err == nil {
		m.FirstSale = previous.ID
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return m, err
	}
	if err = tx.Create(&m).Error; err != nil {
		return m, err
	}
	var offer Offer
	if err = tx.First(&offer, 1).Error; err != nil {
		return m, err
	}
	if offer.Welcome > 0 && m.FirstSale == "" {
		var n int64
		if err = tx.Model(&Order{}).Where("customer_id = ?", id).Count(&n).Error; err != nil {
			return m, err
		}
		if n == 0 {
			err = issue(tx, m, "新客礼券", offer.Welcome, offer.Minimum, offer.Days, "new:"+m.Code, Scope{}, now)
		}
	}
	return m, err
}

func (s *Service) EnsureMember(ctx context.Context, id uint64, recipient string) (Member, error) {
	var m Member
	err := s.withCustomer(ctx, id, func(tx *gorm.DB, _ *Customer) error {
		var err error
		m, err = account(tx, id, s.Now().UnixMilli())
		if err == nil && recipient != "" && m.Recipient != recipient {
			m.Recipient = recipient
			err = tx.Model(&m).Update("recipient", recipient).Error
		}
		return err
	})
	return m, err
}

func (s *Service) Member(ctx context.Context, id uint64) (Member, error) {
	var m Member
	err := s.DB.WithContext(ctx).Where("customer_id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.EnsureMember(ctx, id, "")
	}
	return m, err
}

func staffScope(db *gorm.DB, id uint64) (Scope, error) {
	var m Member
	if err := db.Session(&gorm.Session{}).Where("customer_id = ?", id).Take(&m).Error; err != nil {
		return Scope{}, notFound(err)
	}
	if m.Role != RoleOwner && m.Role != RoleCourier {
		return Scope{}, Forbidden
	}
	p, err := access(db, id)
	if err != nil {
		return Scope{}, err
	}
	if p.Suspended {
		return Scope{}, Forbidden
	}
	return Scope{CustomerID: id, Merchant: true, Code: m.Code, Name: m.Name, Role: m.Role, AccessVersion: p.Version}, nil
}

func (s *Service) Staff(ctx context.Context, id uint64) (Scope, error) {
	return staffScope(s.DB.WithContext(ctx), id)
}

func (a Scope) owner() bool { return a.Merchant && (a.CustomerID == 0 || a.Role == RoleOwner) }

func (a Scope) operator() (string, string) {
	if a.Merchant && a.CustomerID == 0 {
		return "WEB", "水站后台"
	}
	if a.Merchant {
		if a.Web {
			return a.Code, a.Name + "（网页）"
		}
		return a.Code, a.Name
	}
	return "", "顾客"
}

// Resolve the actor again inside write transactions. A cached access token
// cannot grant a role after the owner has removed it.
func (a Scope) verify(tx *gorm.DB, owner bool) (Scope, error) {
	if !a.Merchant {
		return Scope{}, Forbidden
	}
	if a.CustomerID != 0 {
		next, err := staffScope(locked(tx), a.CustomerID)
		if err != nil {
			return Scope{}, err
		}
		if next.AccessVersion != a.AccessVersion {
			return Scope{}, Forbidden
		}
		next.Web = a.Web
		a = next
	}
	if owner && !a.owner() {
		return Scope{}, Forbidden
	}
	return a, nil
}

func entry(tx *gorm.DB, a Scope, e Entry) error {
	e.Actor, e.Operator = a.operator()
	if !a.Merchant && a.CustomerID == 0 {
		e.Operator = "系统"
	}
	switch e.Kind {
	case "role", "suspend", "resume", "revoke", "approve", "collect", "offer", "coupon", "member", "inventory", "stock", "cancel", "dispatch_settings", "destination":
		if a.Merchant || e.Kind == "role" {
			target := e.Reference
			if target == "" || e.Kind == "coupon" {
				target = e.Member
			}
			if err := audit(tx, a, e.Kind, target, e.CreatedAt); err != nil {
				return err
			}
		}
	}
	return tx.Create(&e).Error
}

type Employee struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Role string `json:"role"`
}

func (s *Service) Team(ctx context.Context) ([]Employee, error) {
	var people []Employee
	err := activeStaff(s.DB.WithContext(ctx).Model(&Member{})).Select("code,name,role").Where("role IN ?", []string{RoleOwner, RoleCourier}).Order("role DESC, name, code").Find(&people).Error
	return people, err
}

func (s *Service) Authorize(ctx context.Context, actor Scope, in Employee) error {
	return s.authorize(ctx, actor, in, "", false)
}

func (s *Service) authorize(ctx context.Context, actor Scope, in Employee, expectedRole string, confirmOwner bool) error {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	if !memberCode.MatchString(in.Code) || !validText(in.Name, 24) || (in.Role != RoleCustomer && in.Name == "") ||
		(in.Role != RoleCustomer && in.Role != RoleCourier && in.Role != RoleOwner) {
		return Invalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize changes to the owner set, including two owners racing to
		// remove each other. Lock in the same order for every role operation.
		owners, err := lockedOwners(tx)
		if err != nil {
			return err
		}
		a, err := actor.verify(tx, true)
		if err != nil {
			return err
		}
		var m Member
		err = locked(tx).Where("code = ?", in.Code).Take(&m).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return InvalidMember
		}
		if err != nil {
			return err
		}
		if expectedRole != "" && expectedRole != m.Role {
			return Conflict
		}
		if a.CustomerID != 0 && (in.Role == RoleOwner || m.Role == RoleOwner) && !confirmOwner {
			return Forbidden
		}
		if a.CustomerID == m.CustomerID && in.Role != m.Role {
			return Forbidden
		}
		p, err := access(locked(tx), m.CustomerID)
		if err != nil {
			return err
		}
		if p.Suspended && in.Role != RoleCustomer {
			return Forbidden
		}
		if m.Role == RoleOwner && in.Role != RoleOwner && !p.Suspended && owners <= 1 {
			return lastOwner
		}
		if in.Role != RoleCustomer {
			if err := mayOrder(tx, m.CustomerID); err != nil {
				if errors.Is(err, OrderBlocked) {
					return &Problem{"member_blocked", "请先恢复该会员的下单权限"}
				}
				return err
			}
		}
		if in.Role == RoleCustomer {
			var n int64
			err = tx.Model(&OrderInfo{}).Joins("JOIN orders ON orders.id = order_infos.order_id").Where("order_infos.courier = ? AND orders.state IN ?", in.Code, []string{"accepted", "scheduled", "delivering"}).Count(&n).Error
			if err != nil {
				return err
			}
			if n > 0 {
				return &Problem{"has_assignments", "请先改派或完成这位员工的配送订单"}
			}
			in.Name = ""
			m.Subscriptions = 0
			if err = clearSubscriptions(tx, m); err != nil {
				return err
			}
		}
		before := m.Role
		if before != in.Role {
			if err = rotateAccess(tx, m, false); err != nil {
				return err
			}
		}
		m.Name, m.Role = in.Name, in.Role
		if err = tx.Select("name", "role", "subscriptions").Save(&m).Error; err != nil {
			return err
		}
		return entry(tx, a, Entry{Category: "team", Kind: "role", Member: m.Code, Note: before + " → " + in.Role + " " + in.Name, CreatedAt: s.Now().UnixMilli()})
	})
}

func (s *Service) Products(ctx context.Context) ([]Product, error) {
	list, _, err := s.ManagedCatalog(ctx)
	return list, err
}

func validateProduct(p *Product) bool {
	p.Name = strings.TrimSpace(p.Name)
	p.Spec = strings.TrimSpace(p.Spec)
	p.Unit = strings.TrimSpace(p.Unit)
	if !productCode.MatchString(p.ID) || p.Name == "" || p.Spec == "" || p.Unit == "" || p.Price < 1 || p.Price > 100000000 || p.Position < 0 || p.Position > 99999 {
		return false
	}
	if p.Category != "桶装水" && p.Category != "瓶装水" && p.Category != "配件" {
		return false
	}
	return validText(p.Name, 48) && validText(p.Unit, 6) && validText(p.Spec, 48) && validText(p.Feature, 30) && validText(p.Description, 240)
}

func (s *Service) SaveProduct(ctx context.Context, a Scope, p Product, create bool, status *bool) (Product, error) {
	if !productCode.MatchString(p.ID) {
		return Product{}, Invalid
	}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		auth, err := a.verify(tx, true)
		if err != nil {
			return err
		}
		kind := "product_create"
		if !create {
			var old Product
			if err = locked(tx).Where("id = ?", p.ID).Take(&old).Error; err != nil {
				return notFound(err)
			}
			kind = "product_edit"
			if status != nil {
				p = old
				p.Active = *status
				if p.Active {
					kind = "list"
				} else {
					kind = "delist"
				}
			}
		}
		if !validateProduct(&p) {
			return Invalid
		}
		if create {
			err = tx.Create(&p).Error
		} else {
			err = tx.Model(&Product{}).Where("id = ?", p.ID).Select("*").Updates(&p).Error
		}
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return &Problem{"duplicate_product", "商品编号已存在"}
		}
		if err != nil {
			return err
		}
		if err = saveOptions(tx, auth, p, create, s.Now().UnixMilli()); err != nil {
			return err
		}
		note := fmt.Sprintf("%s · %s · %d 分", p.Name, p.Spec, p.Price)
		return entry(tx, auth, Entry{Kind: kind, Category: "products", Reference: p.ID, Note: note, CreatedAt: s.Now().UnixMilli()})
	})
	return p, err
}
