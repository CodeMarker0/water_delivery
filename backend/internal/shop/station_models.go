package shop

import "gorm.io/gorm"

// These tables are independent of the original catalog and order snapshots.
// Settings is a singleton. Never derive bootstrap rights from a missing owner.
type StationSettings struct {
	ID                    uint `gorm:"primaryKey;autoIncrement:false"`
	FirstRegistrationDone bool `gorm:"not null"`
	InventoryEnabled      bool `gorm:"not null"`
}

type ProductOptions struct {
	ProductID string `gorm:"primaryKey;size:32"`
	ImageKey  string `gorm:"size:64;not null"`
	Tracked   bool   `gorm:"not null"`
	Quantity  int64  `gorm:"not null"`
	Version   uint64 `gorm:"not null"`
}

// Older read-only installations have no media directory. Preserve their
// normalized JPEGs across upgrades, independently of the release package.
type StoredImage struct {
	Digest    string `gorm:"primaryKey;size:64"`
	Content   []byte `gorm:"size:5242880;not null"`
	CreatedAt int64  `gorm:"autoCreateTime:milli"`
}

type StockMovement struct {
	ID        uint64 `gorm:"primaryKey" json:"id"`
	ProductID string `gorm:"size:32;index;not null" json:"productId"`
	Kind      string `gorm:"size:16;not null" json:"kind"`
	Reference string `gorm:"size:40;index" json:"reference"`
	Delta     int64  `json:"delta"`
	AfterQty  int64  `json:"afterQty"`
	Tracked   bool   `json:"tracked"`
	Actor     string `gorm:"size:16" json:"actor"`
	Operator  string `gorm:"size:36" json:"operator"`
	CreatedAt int64  `gorm:"autoCreateTime:milli" json:"createdAt"`
}

type MemberPreference struct {
	CustomerID   uint64 `gorm:"primaryKey;autoIncrement:false"`
	OrderBlocked bool   `gorm:"not null"`
	Remark       string `gorm:"size:160"`
}

// One row per account and Shanghai calendar day. Keep no IP, device profile,
// visit trail, phone or referral token.
type MemberVisit struct {
	CustomerID uint64 `gorm:"primaryKey;autoIncrement:false"`
	VisitDay   int64  `gorm:"primaryKey;autoIncrement:false;index"`
	LastSeen   int64  `gorm:"not null"`
}

const (
	RoleCustomer = "customer"
	RoleCourier  = "courier"
	RoleOwner    = "owner"
)

var (
	Forbidden          = &Problem{"forbidden", "没有此操作权限，请刷新身份"}
	CouponUnavailable  = &Problem{"coupon_unavailable", "优惠券不可用，请重新选择"}
	PaymentUnavailable = &Problem{"payment_unavailable", "暂未开放微信充值"}
	InvalidMember      = &Problem{"invalid_member", "未找到该识别码，请核对后再试"}
)

// Codes identify accounts. They are never accepted as authentication credentials.
// The public referral token and the staff authorization code are unrelated.
type Member struct {
	CustomerID    uint64 `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Code          string `gorm:"size:16;uniqueIndex;not null" json:"code"`
	Invite        string `gorm:"size:24;uniqueIndex;not null" json:"-"`
	Role          string `gorm:"size:16;index;not null" json:"role"`
	Name          string `gorm:"size:36" json:"name"`
	Principal     int64  `gorm:"not null" json:"principal"`
	Gift          int64  `gorm:"not null" json:"gift"`
	Referrer      uint64 `json:"-"`
	FirstSale     string `gorm:"size:32" json:"-"`
	Recipient     string `gorm:"size:256" json:"-"`
	Subscriptions int    `json:"subscriptions"`
	CreatedAt     int64  `gorm:"autoCreateTime:milli" json:"-"`
}

type Offer struct {
	ID       uint  `gorm:"primaryKey;autoIncrement:false" json:"-"`
	Recharge int64 `json:"recharge"`
	Bonus    int64 `json:"bonus"`
	Welcome  int64 `json:"welcome"`
	Referral int64 `json:"referral"`
	Minimum  int64 `json:"minimum"`
	Days     int   `json:"days"`
}

type Coupon struct {
	ID         string `gorm:"size:32;primaryKey" json:"id"`
	CustomerID uint64 `gorm:"index;not null" json:"-"`
	Title      string `gorm:"size:60;not null" json:"title"`
	Amount     int64  `json:"amount"`
	Minimum    int64  `json:"minimum"`
	ExpiresAt  int64  `json:"expiresAt"`
	UsedBy     string `gorm:"size:32;index" json:"usedBy"`
	Source     string `gorm:"size:96;uniqueIndex;not null" json:"-"`
	CreatedAt  int64  `gorm:"autoCreateTime:milli" json:"createdAt"`
}

// OrderInfo is a side table. Pre-upgrade orders remain readable without backfill.
type OrderInfo struct {
	Legacy        bool   `gorm:"-" json:"legacy,omitempty"`
	OrderID       string `gorm:"size:32;primaryKey" json:"-"`
	AcceptedBy    string `gorm:"size:16;index" json:"acceptedBy,omitempty"`
	AcceptedName  string `gorm:"size:36" json:"acceptedName,omitempty"`
	Courier       string `gorm:"size:16;index" json:"courier,omitempty"`
	CourierName   string `gorm:"size:36" json:"courierName,omitempty"`
	CouponID      string `gorm:"size:32" json:"couponId,omitempty"`
	Discount      int64  `json:"discount"`
	PrincipalPaid int64  `json:"principalPaid"`
	GiftPaid      int64  `json:"giftPaid"`
	CashDue       int64  `json:"cashDue"`
	CollectedAt   int64  `json:"collectedAt"`
	SettledAt     int64  `json:"settledAt"`
}

type Entry struct {
	ID        uint64 `gorm:"primaryKey" json:"id"`
	Kind      string `gorm:"size:32;index;not null" json:"kind"`
	Category  string `gorm:"size:16;index;not null" json:"category"`
	Actor     string `gorm:"size:16;index" json:"actor,omitempty"`
	Operator  string `gorm:"size:36" json:"operator,omitempty"`
	Member    string `gorm:"size:16;index" json:"member,omitempty"`
	Reference string `gorm:"size:40;index" json:"reference"`
	Note      string `gorm:"size:220" json:"note"`
	Amount    int64  `json:"amount"`
	Cash      int64  `json:"cash"`
	Principal int64  `json:"principal"`
	Gift      int64  `json:"gift"`
	Balance   int64  `json:"balance"`
	CreatedAt int64  `gorm:"index;autoCreateTime:milli" json:"createdAt"`
}

type Recharge struct {
	ID            string  `gorm:"size:32;primaryKey" json:"id"`
	CustomerID    uint64  `gorm:"uniqueIndex:uq_recharge_attempt;index" json:"-"`
	Attempt       string  `gorm:"size:64;uniqueIndex:uq_recharge_attempt" json:"-"`
	Member        string  `gorm:"size:16" json:"member"`
	Amount        int64   `json:"amount"`
	Bonus         int64   `json:"bonus"`
	State         string  `gorm:"size:16;index" json:"state"`
	TransactionID *string `gorm:"size:64;uniqueIndex" json:"transactionId,omitempty"`
	CreatedAt     int64   `gorm:"autoCreateTime:milli" json:"createdAt"`
	PaidAt        int64   `json:"paidAt"`
}

type Notice struct {
	ID        uint64 `gorm:"primaryKey"`
	Member    string `gorm:"size:16;index"`
	OrderID   string `gorm:"size:32;index"`
	Kind      string `gorm:"size:16"`
	State     string `gorm:"size:16;index"`
	DueAt     int64  `gorm:"index"`
	Attempts  int
	CreatedAt int64 `gorm:"autoCreateTime:milli"`
}

// Only creates the new tables and indexes. Safe on an existing station without
// enabling AutoMigrate, altering the five original tables or re-seeding products.
func InstallStation(db *gorm.DB) error {
	for _, model := range []any{&Member{}, &Offer{}, &Coupon{}, &OrderInfo{}, &Entry{}, &Recharge{}, &Notice{}, &StationSettings{}, &ProductOptions{}, &StockMovement{}, &MemberPreference{}, &StoredImage{}, &MemberVisit{}, &OrderReview{}, &StaffAccess{}, &AuditEvent{}, &DispatchSettings{}, &DeliveryPoint{}} {
		if !db.Migrator().HasTable(model) {
			if err := db.Migrator().CreateTable(model); err != nil {
				return err
			}
		}
	}
	if err := db.Where("id = ?", 1).FirstOrCreate(&Offer{ID: 1, Days: 30}).Error; err != nil {
		return err
	}
	if err := db.Where("id = ?", 1).FirstOrCreate(&DispatchSettings{ID: 1, AutoAccept: true}).Error; err != nil {
		return err
	}
	return db.Where("id = ?", 1).FirstOrCreate(&StationSettings{ID: 1}).Error
}
