package shop

import (
	"math"
	"testing"
)

func TestSplitWallet(t *testing.T) {
	for _, tc := range []struct {
		name                                                   string
		principal, gift, total, goods, wantPrincipal, wantGift int64
	}{
		{"standard", 10000, 2000, 6000, 6000, 5000, 1000},
		{"uneven cents", 5000, 1000, 4300, 1300, 3583, 717},
		{"half cent", 2500, 2500, 1, 1, 0, 1},
		{"below half", 100, 99, 1, 1, 1, 0},
		{"only principal", 2500, 0, 2600, 2000, 2500, 0},
		{"only gift", 0, 2500, 2600, 2000, 0, 2000},
		{"empty", 0, 0, 1000, 1000, 0, 0},
		{"free", 100, 100, 0, 0, 0, 0},
		{"exact depletion", 1021, 379, 1400, 1400, 1021, 379},
		{"less than order", 1021, 379, 1800, 1800, 1021, 379},
		{"no products after coupon", 2000, 2000, 3000, 0, 2000, 0},
		{"deposit capped", 5000, 5000, 3300, 300, 3000, 300},
		{"deposit cash remainder", 1000, 1800, 4300, 1300, 1000, 1300},
		{"product overflows int64", 6_000_000_000_000, 4_000_000_000_000, 50_000_000_001, 50_000_000_001, 30_000_000_001, 20_000_000_000},
		{"near signed limit", math.MaxInt64 - 1, 1, math.MaxInt64, math.MaxInt64, math.MaxInt64 - 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, g := splitWallet(tc.principal, tc.gift, tc.total, tc.goods)
			if p != tc.wantPrincipal || g != tc.wantGift {
				t.Fatalf("debit = %d + %d, want %d + %d", p, g, tc.wantPrincipal, tc.wantGift)
			}
		})
	}
}

func TestSplitWalletConservesEveryCent(t *testing.T) {
	// Exhaust small amounts, including the last cent of each component.
	for p := int64(0); p <= 24; p++ {
		for g := int64(0); g <= 24; g++ {
			for total := int64(0); total <= 50; total++ {
				for goods := int64(0); goods <= total; goods++ {
					a, b := splitWallet(p, g, total, goods)
					paid := min(total, p+g, p+goods)
					if a < 0 || a > p || b < 0 || b > min(g, goods) || a+b != paid {
						t.Fatalf("invalid debit %d+%d from [%d,%d] on %d incl. goods %d", a, b, p, g, total, goods)
					}
					// Uncapped allocations must be within a half-cent of the exact ratio.
					if b < goods {
						distance := 2 * (b*(p+g) - paid*g)
						if distance > p+g || distance < -(p+g) {
							t.Fatalf("incorrect fraction %d+%d from [%d,%d] on %d", a, b, p, g, total)
						}
					}
				}
			}
		}
	}
}

func TestSplitWalletRepeatedSmallPayments(t *testing.T) {
	p, g := int64(100), int64(20)
	for i := 0; i < 120; i++ {
		a, b := splitWallet(p, g, 1, 1)
		if a+b != 1 || a > p || b > g {
			t.Fatalf("unfunded cent at step %d", i)
		}
		p -= a
		g -= b
	}
	if p != 0 || g != 0 {
		t.Fatalf("remaining balance = %d+%d", p, g)
	}
}
