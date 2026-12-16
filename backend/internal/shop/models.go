package shop

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/CodeMarker0/water_delivery/backend/internal/guard"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	Limits guard.Limits
	DB     *gorm.DB
	Now    func() time.Time
}

func New(db *gorm.DB) *Service { return &Service{DB: db, Now: time.Now, Limits: guard.Defaults()} }

func randomID(prefix string) string {
	var bytes [12]byte
	rand.Read(bytes[:])
	return prefix + hex.EncodeToString(bytes[:])
}

type Customer struct {
	ID               uint64 `gorm:"primaryKey"`
	Subject          string `gorm:"size:64;uniqueIndex;not null"`
	DefaultAddressID string `gorm:"size:32;not null"`
	CreatedAt        int64  `gorm:"autoCreateTime:milli"`
}

type Contact struct {
	Location *MapPoint `json:"location,omitempty" gorm:"-"`
	Name     string    `json:"name" gorm:"size:30;not null"`
	Phone    string    `json:"phone" gorm:"size:16;not null"`
	Area     string    `json:"area" gorm:"size:80;not null"`
	Room     string    `json:"room" gorm:"size:120;not null"`
	Tag      string    `json:"tag" gorm:"size:16;not null"`
}

type Address struct {
	ID         string `json:"id" gorm:"primaryKey;size:32"`
	CustomerID uint64 `json:"-" gorm:"index;not null"`
	Contact    `gorm:"embedded"`
	IsDefault  bool  `json:"isDefault" gorm:"-"`
	CreatedAt  int64 `json:"-" gorm:"autoCreateTime:milli"`
}

// Integer prices are always fen, including totals and container deposits.
type Product struct {
	ID           string  `json:"id" gorm:"primaryKey;size:32"`
	Name         string  `json:"name" gorm:"size:96;not null"`
	Category     string  `json:"category" gorm:"size:32;not null"`
	Unit         string  `json:"unit" gorm:"size:8;not null"`
	Spec         string  `json:"spec" gorm:"size:64;not null"`
	Feature      string  `json:"feature" gorm:"size:64;not null"`
	Description  string  `json:"description" gorm:"size:512;not null"`
	Price        int64   `json:"price" gorm:"not null"`
	Returnable   bool    `json:"returnable" gorm:"not null"`
	Position     int     `json:"position" gorm:"not null"`
	Active       bool    `json:"active" gorm:"not null"`
	ImageKey     *string `json:"imageKey,omitempty" gorm:"-"`
	ImageURL     string  `json:"imageUrl,omitempty" gorm:"-"`
	Stock        *int64  `json:"stock,omitempty" gorm:"-"`
	StockVersion uint64  `json:"stockVersion,omitempty" gorm:"-"`
}

type Amounts struct {
	Subtotal int64 `json:"subtotal" gorm:"not null"`
	Returned int   `json:"returns" gorm:"not null"`
	Deposit  int64 `json:"deposit" gorm:"not null"`
	Total    int64 `json:"total" gorm:"not null"`
}

// An order contains snapshots. Address and product changes never rewrite old receipts.
type Order struct {
	ID               string    `json:"id" gorm:"size:32;primaryKey"`
	CustomerID       uint64    `json:"-" gorm:"uniqueIndex:uq_attempt;index:idx_history;not null"`
	RequestKey       string    `json:"-" gorm:"size:64;uniqueIndex:uq_attempt;not null"`
	RequestHash      string    `json:"-" gorm:"size:64;not null"`
	Ticket           string    `json:"ticket,omitempty" gorm:"-"`
	DeliveryLocation *MapPoint `json:"deliveryLocation,omitempty" gorm:"-"`
	ReviewReason     string    `json:"reviewReason,omitempty" gorm:"-"`
	State            string    `json:"state" gorm:"size:16;index;not null"`
	Address          Contact   `json:"address" gorm:"embedded;embeddedPrefix:delivery_"`
	SlotID           string    `json:"slotId" gorm:"size:20;not null"`
	StartsAt         int64     `json:"startsAt" gorm:"not null"`
	EndsAt           int64     `json:"endsAt" gorm:"not null"`
	Note             string    `json:"note" gorm:"size:160;not null"`
	Amounts          `gorm:"embedded"`
	Extra            *OrderInfo  `json:"extra,omitempty" gorm:"-"`
	Lines            []OrderLine `json:"lines" gorm:"foreignKey:OrderID"`
	CreatedAt        int64       `json:"createdAt" gorm:"autoCreateTime:milli;index:idx_history"`
	UpdatedAt        int64       `json:"updatedAt" gorm:"autoUpdateTime:milli"`
	FinishedAt       int64       `json:"finishedAt"`
}

type OrderLine struct {
	ID         uint64 `json:"-" gorm:"primaryKey"`
	OrderID    string `json:"-" gorm:"size:32;index;not null"`
	Unit       string `json:"-" gorm:"-"`
	ProductID  string `json:"id" gorm:"size:32;not null"`
	Name       string `json:"name" gorm:"size:96;not null"`
	Spec       string `json:"spec" gorm:"size:64;not null"`
	Feature    string `json:"feature" gorm:"size:64;not null"`
	Returnable bool   `json:"returnable" gorm:"not null"`
	Price      int64  `json:"price" gorm:"not null"`
	Qty        int    `json:"qty" gorm:"not null"`
}

func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&Customer{}, &Address{}, &Product{}, &Order{}, &OrderLine{}); err != nil {
		return err
	}
	return InstallStation(db)
}

func Seed(db *gorm.DB) error {
	products := seedProducts()
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&products).Error
}
