package shop

import (
	"context"
	"time"
)

type DaySummary struct {
	Date     string `json:"date"`
	Orders   int64  `json:"orders"`
	Sales    int64  `json:"sales"`
	Visitors int64  `json:"visitors"`
}
type RankedProduct struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Spec     string `json:"spec"`
	Quantity int64  `json:"quantity"`
	Gross    int64  `json:"gross"`
}
type CourierResult struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Orders   int64  `json:"orders"`
	Units    int64  `json:"units"`
	Returned int64  `json:"returned"`
}
type Report struct {
	Summary          Summary         `json:"summary"`
	Days             []DaySummary    `json:"days"`
	Products         []RankedProduct `json:"products"`
	Couriers         []CourierResult `json:"couriers"`
	Customers        int64           `json:"customers"`
	Visitors         int64           `json:"visitors"`
	OrderingVisitors int64           `json:"orderingVisitors"`
	NewMembers       int64           `json:"newMembers"`
	Cancelled        int64           `json:"cancelled"`
	Delivered        int64           `json:"delivered"`
	Discount         int64           `json:"discount"`
	WalletPaid       int64           `json:"walletPaid"`
	CollectedOnSales int64           `json:"collectedOnSales"`
	Units            int64           `json:"units"`
}

const dayMillis int64 = 86400000

// Orders are grouped by creation, deliveries by completion, and sales by
// settlement. Never count a recharge as a second sale. Group local calendar
// days in Go to avoid driver time zone and SQL date-function differences.
func (s *Service) Report(ctx context.Context, actor Scope, p Period) (Report, error) {
	var r Report
	if !actor.owner() {
		return r, Forbidden
	}
	if p.From <= 0 || p.Until <= p.From || p.Until-p.From > dayMillis*93 {
		return r, Invalid
	}
	db := s.DB.WithContext(ctx)
	var err error
	if r.Summary, err = s.Summary(ctx, p); err != nil {
		return r, err
	}
	for t := p.From; t < p.Until; t += dayMillis {
		r.Days = append(r.Days, DaySummary{Date: time.UnixMilli(t).In(location).Format("2006-01-02")})
	}
	if err = p.query(db.Model(&Member{})).Count(&r.NewMembers).Error; err != nil {
		return r, err
	}
	// The conversion numerator is a subset of visitors, even if a period
	// contains legacy orders from before the first visit record.
	// Take both counts in one snapshot so a concurrent order or sign-in
	// cannot make the rate exceed 100%.
	ordered := p.query(db.Model(&Order{})).Where("state <> ?", "cancelled").Distinct("customer_id")
	var counts struct{ Visitors, OrderingVisitors int64 }
	if err = db.Table("member_visits AS v").Where("v.visit_day >= ? AND v.visit_day < ?", p.From, p.Until).
		Joins("LEFT JOIN (?) AS buyers ON buyers.customer_id = v.customer_id", ordered).
		Select("COUNT(DISTINCT v.customer_id) AS visitors, COUNT(DISTINCT buyers.customer_id) AS ordering_visitors").
		Scan(&counts).Error; err != nil {
		return r, err
	}
	r.Visitors, r.OrderingVisitors = counts.Visitors, counts.OrderingVisitors
	var daily []struct{ VisitDay, Visitors int64 }
	if err = db.Model(&MemberVisit{}).Where("visit_day >= ? AND visit_day < ?", p.From, p.Until).
		Select("visit_day, COUNT(*) AS visitors").Group("visit_day").Scan(&daily).Error; err != nil {
		return r, err
	}
	for _, d := range daily {
		r.Days[(d.VisitDay-p.From)/dayMillis].Visitors = d.Visitors
	}
	if err = p.query(db.Model(&Order{})).Distinct("customer_id").Count(&r.Customers).Error; err != nil {
		return r, err
	}
	if err = p.query(db.Model(&Order{})).Where("state = ?", "cancelled").Count(&r.Cancelled).Error; err != nil {
		return r, err
	}
	rows, err := p.query(db.Model(&Order{})).Select("created_at").Rows()
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var at int64
		if err = rows.Scan(&at); err != nil {
			rows.Close()
			return r, err
		}
		r.Days[(at-p.From)/dayMillis].Orders++
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return r, err
	}
	rows, err = p.query(db.Model(&Entry{})).Where("kind = ?", "sale").Select("created_at,amount").Rows()
	if err != nil {
		return r, err
	}
	for rows.Next() {
		var at, amount int64
		if err = rows.Scan(&at, &amount); err != nil {
			rows.Close()
			return r, err
		}
		r.Days[(at-p.From)/dayMillis].Sales += amount
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return r, err
	}
	where, args := "oi.settled_at >= ? AND oi.settled_at < ?", []any{p.From, p.Until}
	var amounts struct{ Discount, WalletPaid, Collected int64 }
	if err = db.Table("order_infos AS oi").Where(where, args...).Select(`COALESCE(SUM(oi.discount),0) AS discount,
		COALESCE(SUM(oi.principal_paid+oi.gift_paid),0) AS wallet_paid, COALESCE(SUM(oi.cash_due),0) AS collected`).Scan(&amounts).Error; err != nil {
		return r, err
	}
	r.Discount, r.WalletPaid, r.CollectedOnSales = amounts.Discount, amounts.WalletPaid, amounts.Collected
	r.Products = []RankedProduct{}
	if err = db.Table("order_lines AS ol").Joins("JOIN order_infos oi ON oi.order_id=ol.order_id").Where(where, args...).
		Select("ol.product_id AS id,ol.name,ol.spec,SUM(ol.qty) AS quantity,SUM(ol.qty*ol.price) AS gross").
		Group("ol.product_id,ol.name,ol.spec").Order("quantity DESC, gross DESC, ol.product_id,ol.name,ol.spec").Scan(&r.Products).Error; err != nil {
		return r, err
	}
	for _, product := range r.Products {
		r.Units += product.Quantity
	}
	if len(r.Products) > 20 {
		r.Products = r.Products[:20]
	}
	r.Couriers = []CourierResult{}
	err = db.Table("orders AS o").Joins("LEFT JOIN order_infos oi ON oi.order_id=o.id").
		Joins("JOIN (SELECT order_id, SUM(qty) AS units FROM order_lines GROUP BY order_id) items ON items.order_id=o.id").
		Where("o.state = ? AND o.finished_at >= ? AND o.finished_at < ?", "done", p.From, p.Until).
		Select(`COALESCE(oi.courier,'') AS code,COALESCE(oi.courier_name,'') AS name,COUNT(*) AS orders,SUM(items.units) AS units,SUM(o.returned) AS returned`).
		Group("oi.courier,oi.courier_name").Order("orders DESC,oi.courier").Scan(&r.Couriers).Error
	if err != nil {
		return r, err
	}
	for _, courier := range r.Couriers {
		r.Delivered += courier.Orders
	}
	return r, nil
}
