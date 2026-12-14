package api

import (
	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

// The 0.2.0 client still adds the two components itself. New mini programs
// opt in to a totals-only representation on the same v1 customer routes.
// The header never selects the caller's scope or changes the amount charged.
func totalWallet(c *gin.Context) bool {
	return c.GetHeader("X-Wallet-View") == "total" && !scope(c).Merchant
}

func walletOverview(c *gin.Context, b shop.Benefits) (member, offer any) {
	if !totalWallet(c) {
		return b.Member, b.Offer
	}
	m, o := b.Member, b.Offer
	return gin.H{"code": m.Code, "role": m.Role, "name": m.Name, "subscriptions": m.Subscriptions,
			"balance": m.Principal + m.Gift},
		gin.H{"recharge": o.Recharge, "credit": o.Recharge + o.Bonus}
}

func walletEntries(c *gin.Context, entries []shop.Entry) any {
	if !totalWallet(c) {
		return entries
	}
	out := make([]gin.H, 0, len(entries))
	for _, e := range entries {
		out = append(out, gin.H{"id": e.ID, "kind": e.Kind, "amount": e.Amount,
			"balance": e.Balance, "reference": e.Reference, "createdAt": e.CreatedAt})
	}
	return out
}

func rechargeView(c *gin.Context, r shop.Recharge) any {
	if !totalWallet(c) {
		return r
	}
	return gin.H{"id": r.ID, "state": r.State, "amount": r.Amount, "credit": r.Amount + r.Bonus,
		"createdAt": r.CreatedAt, "paidAt": r.PaidAt}
}

// Override only "extra" on the serialized customer copy. The saved allocation
// is still needed for refunds, merchant reports and idempotent replays.
func costView(x *shop.OrderInfo) gin.H {
	if x == nil {
		return nil
	}
	return gin.H{"discount": x.Discount, "couponId": x.CouponID, "walletPaid": x.PrincipalPaid + x.GiftPaid,
		"cashDue": x.CashDue, "collectedAt": x.CollectedAt, "settledAt": x.SettledAt, "legacy": x.Legacy}
}

func quoteView(c *gin.Context, q shop.Quote) any {
	if !totalWallet(c) {
		return q
	}
	return struct {
		shop.Quote
		Extra gin.H `json:"extra,omitempty"`
	}{q, costView(q.Extra)}
}

type customerOrder struct {
	shop.Order
	Extra gin.H `json:"extra,omitempty"`
}

func orderView(c *gin.Context, o shop.Order) any {
	if !totalWallet(c) {
		return o
	}
	return customerOrder{o, costView(o.Extra)}
}

func orderViews(c *gin.Context, orders []shop.Order) any {
	if !totalWallet(c) {
		return orders
	}
	out := make([]customerOrder, 0, len(orders))
	for _, o := range orders {
		out = append(out, customerOrder{o, costView(o.Extra)})
	}
	return out
}
