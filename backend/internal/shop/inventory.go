package shop

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	StockShortage = &Problem{"insufficient_stock", "商品库存不足，请调整数量"}
	StockChanged  = &Problem{"stock_changed", "库存已变化，请刷新后重新确认"}
	OrderBlocked  = &Problem{"ordering_blocked", "该账号暂时无法下单，请联系水站"}
	imageDigest   = regexp.MustCompile("^[a-f0-9]{64}$")
)

const maxStock = 99999999

// Staff see prepared counts even while tracking is off. Customer responses
// omit stock entirely for an unlimited SKU or a station with tracking off.
func decorateProducts(db *gorm.DB, products []Product, staff bool) (bool, error) {
	var state StationSettings
	if err := db.First(&state, 1).Error; err != nil {
		return false, err
	}
	ids := make([]string, len(products))
	for i, p := range products {
		ids[i] = p.ID
	}
	var options []ProductOptions
	if len(ids) > 0 {
		if err := db.Where("product_id IN ?", ids).Find(&options).Error; err != nil {
			return false, err
		}
	}
	byID := make(map[string]ProductOptions, len(options))
	for _, opt := range options {
		byID[opt.ProductID] = opt
	}
	for i := range products {
		p := &products[i]
		opt := byID[p.ID]
		if opt.ImageKey != "" {
			p.ImageKey = &opt.ImageKey
		}
		if opt.Tracked && (staff || state.InventoryEnabled) {
			p.Stock = &opt.Quantity
		}
		if staff {
			p.StockVersion = opt.Version
		}
	}
	return state.InventoryEnabled, nil
}

func (s *Service) ManagedCatalog(ctx context.Context) ([]Product, bool, error) {
	db := s.DB.WithContext(ctx)
	var rows []Product
	if err := db.Order("position, id").Find(&rows).Error; err != nil {
		return nil, false, err
	}
	enabled, err := decorateProducts(db, rows, true)
	return rows, enabled, err
}

func (s *Service) SetInventory(ctx context.Context, a Scope, enabled bool) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		auth, err := a.verify(tx, true)
		if err != nil {
			return err
		}
		var state StationSettings
		if err = locked(tx).First(&state, 1).Error; err != nil {
			return err
		}
		if state.InventoryEnabled == enabled {
			return nil
		}
		if err = tx.Model(&state).Update("inventory_enabled", enabled).Error; err != nil {
			return err
		}
		note := "关闭库存管理"
		if enabled {
			note = "开启库存管理"
		}
		return entry(tx, auth, Entry{Category: "inventory", Kind: "inventory", Note: note, CreatedAt: s.Now().UnixMilli()})
	})
}

// Product rows are locked first, so even a SKU with no options yet has a
// stable lock for its first stock adjustment or photo change.
func productOptions(tx *gorm.DB, id string) (ProductOptions, error) {
	var opt ProductOptions
	err := locked(tx).Where("product_id = ?", id).Take(&opt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ProductOptions{ProductID: id}, nil
	}
	return opt, err
}

type StockInput struct {
	Tracked  *bool   `json:"tracked"`
	Quantity *int64  `json:"quantity"`
	Version  *uint64 `json:"version"`
}

func (s *Service) SetStock(ctx context.Context, a Scope, id string, in StockInput) error {
	if !productCode.MatchString(id) || in.Tracked == nil || in.Version == nil || *in.Tracked != (in.Quantity != nil) ||
		(in.Quantity != nil && (*in.Quantity < 0 || *in.Quantity > maxStock)) {
		return Invalid
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		auth, err := a.verify(tx, true)
		if err != nil {
			return err
		}
		var p Product
		if err = locked(tx).Where("id = ?", id).Take(&p).Error; err != nil {
			return notFound(err)
		}
		opt, err := productOptions(tx, id)
		if err != nil {
			return err
		}
		if opt.Version != *in.Version {
			return StockChanged
		}
		return countProduct(tx, auth, p, &opt, in.Quantity, s.Now().UnixMilli())
	})
}

func countProduct(tx *gorm.DB, actor Scope, p Product, opt *ProductOptions, qty *int64, now int64) error {
	before := opt.Quantity
	if qty != nil {
		if *qty < 0 || *qty > maxStock {
			return Invalid
		}
		if opt.Tracked && *qty == before {
			return nil
		}
		opt.Quantity = *qty
	} else if !opt.Tracked {
		return nil
	}
	opt.Tracked = qty != nil
	if err := moveStock(tx, actor, opt, opt.Quantity-before, "count", "", now); err != nil {
		return err
	}
	text := "不限量"
	if qty != nil {
		text = strconv.FormatInt(*qty, 10) + p.Unit
	}
	return entry(tx, actor, Entry{Category: "inventory", Kind: "stock", Reference: p.ID, Note: fmt.Sprintf("%s · %s", p.Name, text), CreatedAt: now})
}

func moveStock(tx *gorm.DB, actor Scope, opt *ProductOptions, delta int64, kind, ref string, now int64) error {
	opt.Version++
	if err := tx.Save(opt).Error; err != nil {
		return err
	}
	code, name := actor.operator()
	return tx.Create(&StockMovement{ProductID: opt.ProductID, Kind: kind, Reference: ref, Delta: delta, AfterQty: opt.Quantity,
		Tracked: opt.Tracked, Actor: code, Operator: name, CreatedAt: now}).Error
}

// Re-read the switch and quantities under locks at commit time. The quote
// only informs the UI. No deduction can survive a failed order transaction.
func reserveStock(tx *gorm.DB, o Order, now int64) error {
	var settings StationSettings
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&settings, 1).Error; err != nil {
		return err
	}
	if !settings.InventoryEnabled {
		return nil
	}
	ids := make([]string, 0, len(o.Lines))
	qtys := make(map[string]int64, len(o.Lines))
	for _, line := range o.Lines {
		ids = append(ids, line.ProductID)
		qtys[line.ProductID] = int64(line.Qty)
	}
	var options []ProductOptions
	if err := locked(tx).Where("product_id IN ? AND tracked = ?", ids, true).Order("product_id").Find(&options).Error; err != nil {
		return err
	}
	for i := range options {
		opt := &options[i]
		qty := qtys[opt.ProductID]
		if opt.Quantity < qty {
			return StockShortage
		}
		opt.Quantity -= qty
		if err := moveStock(tx, Scope{CustomerID: o.CustomerID}, opt, -qty, "order", o.ID, now); err != nil {
			return err
		}
	}
	return nil
}

// Only reverse recorded debits. An old or unlimited order never creates
// stock, and disabling the switch after checkout cannot lose a return.
func releaseStock(tx *gorm.DB, o Order, a Scope, now int64) error {
	var debits []StockMovement
	if err := tx.Where("reference = ? AND kind = ?", o.ID, "order").Order("product_id").Find(&debits).Error; err != nil {
		return err
	}
	for _, d := range debits {
		var opt ProductOptions
		if err := locked(tx).Where("product_id = ?", d.ProductID).Take(&opt).Error; err != nil {
			return err
		}
		opt.Quantity -= d.Delta
		if err := moveStock(tx, a, &opt, -d.Delta, "cancel", o.ID, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) StockHistory(ctx context.Context, a Scope, id string, offset, limit int) ([]StockMovement, error) {
	if !a.owner() {
		return nil, Forbidden
	}
	if !productCode.MatchString(id) || offset < 0 || limit < 1 || limit > 100 {
		return nil, Invalid
	}
	var rows []StockMovement
	err := s.DB.WithContext(ctx).Where("product_id = ?", id).Order("id DESC").Offset(offset).Limit(limit).Find(&rows).Error
	return rows, err
}

func saveOptions(tx *gorm.DB, a Scope, p Product, create bool, now int64) error {
	if p.ImageKey == nil && !(create && p.Stock != nil) {
		return nil
	}
	opt, err := productOptions(tx, p.ID)
	if err != nil {
		return err
	}
	if p.ImageKey != nil {
		if *p.ImageKey != "" && !imageDigest.MatchString(*p.ImageKey) {
			return Invalid
		}
		opt.ImageKey = *p.ImageKey
	}
	if create && p.Stock != nil {
		return countProduct(tx, a, p, &opt, p.Stock, now)
	}
	return tx.Save(&opt).Error
}
