package guard

// Order checks use the database transaction. Request quotas use Redis.
type Limits struct {
	OrdersPerMinute int
	OpenOrders      int
	CancelDay       int
	Barrels         int
	ReviewFen       int
	LoginPerMinute  int
	UserPerMinute   int
	QuotesPerMinute int
	PhonePerMinute  int
	VisitDays       int
}

func Defaults() Limits {
	return Limits{OrdersPerMinute: 10, OpenOrders: 10, CancelDay: 10, Barrels: 24, ReviewFen: 100000,
		LoginPerMinute: 60, UserPerMinute: 300, QuotesPerMinute: 60, PhonePerMinute: 6, VisitDays: 180}
}
