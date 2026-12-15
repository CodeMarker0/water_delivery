package shop

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

func mayOrder(tx *gorm.DB, id uint64) error {
	var pref MemberPreference
	err := tx.Where("customer_id = ?", id).Take(&pref).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if pref.OrderBlocked {
		return OrderBlocked
	}
	return nil
}

// Never return an OpenID, credentials, full phone number or delivery address.
type MemberOverview struct {
	CustomerID  uint64 `json:"-"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	ContactName string `json:"contactName"`
	Masked      string `json:"masked"`
	Role        string `json:"role"`
	Joined      int64  `json:"joined"`
	LastVisit   int64  `json:"lastVisit"`
	Balance     int64  `json:"balance"`
	CouponCount int64  `json:"couponCount"`
	OrderCount  int64  `json:"orderCount"`
	Settled     int64  `json:"settled"`
	LastOrder   int64  `json:"lastOrder"`
	Blocked     bool   `json:"blocked"`
	Suspended   bool   `json:"suspended"`
	Remark      string `json:"remark"`
}

type MemberOrder struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Total     int64  `json:"total"`
	CreatedAt int64  `json:"createdAt"`
}

type MemberDetail struct {
	Member  MemberOverview `json:"member"`
	Orders  []MemberOrder  `json:"orders"`
	Coupons []Coupon       `json:"coupons"`
}

func directory(db *gorm.DB) *gorm.DB {
	return db.Table("members AS m").
		Joins("JOIN customers AS c ON c.id=m.customer_id").
		Joins("LEFT JOIN addresses AS a ON a.customer_id=c.id AND a.id=c.default_address_id").
		Joins("LEFT JOIN member_preferences AS pref ON pref.customer_id=m.customer_id").Joins("LEFT JOIN staff_accesses AS sa ON sa.customer_id=m.customer_id")
}

func memberFields(db *gorm.DB, now int64) *gorm.DB {
	return db.Select(`m.customer_id,m.code,m.role,m.name,m.created_at AS joined, COALESCE(sa.suspended,FALSE) AS suspended,
		COALESCE((SELECT MAX(v.last_seen) FROM member_visits v WHERE v.customer_id=m.customer_id),0) AS last_visit,
		m.principal+m.gift AS balance,COALESCE(pref.order_blocked,FALSE) AS blocked,
		COALESCE(pref.remark,'') AS remark,COALESCE(a.name,'') AS contact_name,
		CASE WHEN a.phone IS NULL THEN '' ELSE CONCAT(LEFT(a.phone,3),' **** ',RIGHT(a.phone,4)) END AS masked,
		(SELECT COUNT(*) FROM coupons cp WHERE cp.customer_id=m.customer_id AND cp.used_by='' AND cp.expires_at>?) AS coupon_count,
		(SELECT COUNT(*) FROM orders o WHERE o.customer_id=m.customer_id) AS order_count,
		COALESCE((SELECT MAX(o.created_at) FROM orders o WHERE o.customer_id=m.customer_id),0) AS last_order,
		COALESCE((SELECT SUM(o.total) FROM orders o JOIN order_infos oi ON oi.order_id=o.id WHERE o.customer_id=m.customer_id AND oi.settled_at>0),0) AS settled`, now)
}

func (s *Service) Members(ctx context.Context, actor Scope, q, role string, offset, limit int) ([]MemberOverview, int64, error) {
	if !actor.owner() {
		return nil, 0, Forbidden
	}
	q = strings.TrimSpace(q)
	if !validText(q, 36) || offset < 0 || limit < 1 || limit > 100 {
		return nil, 0, Invalid
	}
	db := directory(s.DB.WithContext(ctx))
	switch role {
	case "", "all":
	case "staff":
		db = db.Where("m.role IN ?", []string{RoleCourier, RoleOwner})
	case "blocked":
		db = db.Where("pref.order_blocked = ?", true)
	case RoleCustomer, RoleCourier, RoleOwner:
		db = db.Where("m.role = ?", role)
	default:
		return nil, 0, Invalid
	}
	if q != "" {
		// The LIKE escape is explicit so PostgreSQL and MySQL match the same
		// literal text, even for a name containing '%' or '_'.
		like := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(q)) + "%"
		db = db.Where("(LOWER(m.code) LIKE ? ESCAPE '!' OR LOWER(m.name) LIKE ? ESCAPE '!' OR LOWER(a.name) LIKE ? ESCAPE '!' OR LOWER(pref.remark) LIKE ? ESCAPE '!' OR RIGHT(a.phone,4)=?)", like, like, like, like, q)
	}
	var total int64
	if err := db.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]MemberOverview, 0, limit)
	err := memberFields(db, s.Now().UnixMilli()).Order("m.created_at DESC, m.customer_id DESC").Offset(offset).Limit(limit).Scan(&rows).Error
	return rows, total, err
}

func (s *Service) MemberDetail(ctx context.Context, actor Scope, code string) (MemberDetail, error) {
	var detail MemberDetail
	if !actor.owner() {
		return detail, Forbidden
	}
	if !memberCode.MatchString(code) {
		return detail, Invalid
	}
	db := s.DB.WithContext(ctx)
	now := s.Now().UnixMilli()
	result := memberFields(directory(db), now).Where("m.code = ?", code).Limit(1).Scan(&detail.Member)
	if result.Error != nil {
		return detail, result.Error
	}
	if result.RowsAffected != 1 {
		return detail, Missing
	}
	id := detail.Member.CustomerID
	if err := db.Model(&Order{}).Select("id,state,total,created_at").Where("customer_id = ?", id).Order("created_at DESC, id DESC").Limit(15).Scan(&detail.Orders).Error; err != nil {
		return detail, err
	}
	if detail.Orders == nil {
		detail.Orders = []MemberOrder{}
	}
	err := db.Where("customer_id = ? AND used_by = ? AND expires_at > ?", id, "", now).Order("expires_at,id").Limit(15).Find(&detail.Coupons).Error
	return detail, err
}

type MemberEdit struct {
	Action       string  `json:"action"`
	ExpectedRole string  `json:"expectedRole"`
	Role         string  `json:"role"`
	Name         string  `json:"name"`
	ConfirmCode  string  `json:"confirmCode"`
	Blocked      *bool   `json:"blocked"`
	Remark       *string `json:"remark"`
}

func (s *Service) ManageMember(ctx context.Context, actor Scope, code string, in MemberEdit) error {
	if !actor.owner() {
		return Forbidden
	}
	if !memberCode.MatchString(code) || (in.ExpectedRole != RoleCustomer && in.ExpectedRole != RoleCourier && in.ExpectedRole != RoleOwner) {
		return Invalid
	}
	if in.Action == "suspend" || in.Action == "resume" || in.Action == "revoke" {
		return s.staffControl(ctx, actor, code, in)
	}
	if in.Action == "role" {
		sensitive := in.Role == RoleOwner || in.ExpectedRole == RoleOwner
		if sensitive && strings.ToUpper(strings.TrimSpace(in.ConfirmCode)) != code {
			return &Problem{"confirm_member", "请核对并输入完整会员编号"}
		}
		return s.authorize(ctx, actor, Employee{Code: code, Name: in.Name, Role: in.Role}, in.ExpectedRole, sensitive)
	}
	if in.Action != "preferences" || (in.Blocked == nil && in.Remark == nil) {
		return Invalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		a, err := actor.verify(tx, true)
		if err != nil {
			return err
		}
		var m Member
		if err = locked(tx).Where("code = ?", code).Take(&m).Error; err != nil {
			return notFound(err)
		}
		if in.ExpectedRole != m.Role {
			return Conflict
		}
		var pref MemberPreference
		err = locked(tx).Where("customer_id = ?", m.CustomerID).Take(&pref).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		pref.CustomerID = m.CustomerID
		note := "更新会员备注"
		if in.Remark != nil {
			pref.Remark = strings.TrimSpace(*in.Remark)
			if !validText(pref.Remark, 80) {
				return Invalid
			}
		}
		if in.Blocked != nil {
			if m.Role != RoleCustomer || a.CustomerID == m.CustomerID {
				return Forbidden
			}
			pref.OrderBlocked = *in.Blocked
			note = "恢复下单"
			if *in.Blocked {
				note = "限制下单"
			}
		}
		if err = tx.Save(&pref).Error; err != nil {
			return err
		}
		return entry(tx, a, Entry{Category: "team", Kind: "member", Member: m.Code, Note: note, CreatedAt: s.Now().UnixMilli()})
	})
}
