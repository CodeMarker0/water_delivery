package shop

import (
	"testing"
	"time"
)

func TestPricesAndValidation(t *testing.T) {
	products := seedProducts()
	for _, tt := range []struct {
		name     string
		items    map[string]int
		returned int
		total    int64
		problem  *Problem
	}{
		{"two-one", map[string]int{"island": 2}, 1, 6600, nil},
		{"mixed", map[string]int{"island": 2, "spring": 1, "pure": 1, "pump": 1}, 1, 13700, nil},
		{"no-deposit", map[string]int{"island-small": 2}, 0, 3000, nil},
		{"negative", map[string]int{"spring": -1}, 0, 0, Invalid},
		{"too-many", map[string]int{"spring": 100}, 0, 0, Invalid},
		{"unrecognized", map[string]int{"spring": 1, "foo": 1}, 0, 0, Unavailable},
		{"empty", nil, 0, 0, Invalid},
		{"nonreturnable", map[string]int{"pure": 2}, 1, 0, InvalidReturns},
		{"too-many-returns", map[string]int{"island": 1}, 2, 0, InvalidReturns},
		{"negative-returns", map[string]int{"island": 2}, -1, 0, InvalidReturns},
	} {
		t.Run(tt.name, func(t *testing.T) {
			q, err := price(tt.items, tt.returned, products)
			if tt.problem != nil {
				if err != tt.problem {
					t.Fatalf("got %v want %v", err, tt.problem)
				}
				return
			}
			if err != nil || q.Total != tt.total || q.Subtotal+q.Deposit != q.Total {
				t.Fatalf("bad quote: %+v %v", q, err)
			}
		})
	}
	products[0].Active = false
	if _, err := price(map[string]int{"island": 1}, 0, products); err != Unavailable {
		t.Fatal("disabled product accepted")
	}
}

func TestShanghaiSlots(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 30, 0, 0, time.UTC)
	slots := Slots(now)
	if slots[0].ID != "soon" || slots[0].EndsAt != now.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("missing last immediate slot: %v", slots)
	}
	after := Slots(now.Add(time.Second))
	if len(after) != 26 || after[0].StartsAt != time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatalf("bad year rollover %v", after)
	}
	if _, err := makeQuote(nil, Purchase{Items: map[string]int{"island": 1}, SlotID: "soon"}, now.Add(time.Minute)); err != InvalidTime {
		t.Fatal("accepted expired slot")
	}
	before := Slots(time.Date(2026, 12, 12, 23, 15, 0, 0, time.UTC))
	if before[0].ID == "soon" {
		t.Fatal("immediate order allowed before opening")
	}
}

func TestTransitionPermissions(t *testing.T) {
	now := time.Now()
	o := Order{State: "pending", SlotID: "soon"}
	for _, action := range []string{"accept", "dispatch", "complete", "receive"} {
		if _, err := transition(o, false, action, now); err != Conflict {
			t.Fatalf("unauthorized %s", action)
		}
	}
	o.State = "delivering"
	if _, err := transition(o, false, "cancel", now); err != Conflict {
		t.Fatal("customer cancelled after dispatch")
	}
	if state, err := transition(o, true, "complete", now); err != nil || state != "done" {
		t.Fatal("merchant completion failed")
	}
	for _, state := range []string{"done", "cancelled"} {
		o.State = state
		for _, action := range []string{"accept", "dispatch", "complete", "cancel", "receive"} {
			for _, role := range []bool{true, false} {
				if _, err := transition(o, role, action, now); err != Conflict {
					t.Fatalf("changed final state %s", state)
				}
			}
		}
	}
}
