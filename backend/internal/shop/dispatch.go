package shop

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A reserved actor name, never a valid employee code. Automated acceptance
// routes a task to the station, without granting delivery access to anyone.
const SystemReceiver = "SYSTEM"

type DispatchSettings struct {
	ID              uint     `gorm:"primaryKey" json:"-"`
	AutoAccept      bool     `gorm:"not null" json:"autoAccept"`
	CenterLatitude  *float64 `json:"-"`
	CenterLongitude *float64 `json:"-"`
	Version         uint64   `gorm:"not null" json:"version"`
}

// A missing center is serialized as null so clients can choose a delivery region.
func (d DispatchSettings) Center() *MapPoint {
	if d.CenterLatitude == nil || d.CenterLongitude == nil {
		return nil
	}
	point := MapPoint{Latitude: *d.CenterLatitude, Longitude: *d.CenterLongitude}
	if !point.valid() {
		return nil
	}
	return &point
}

type DispatchChange struct {
	AutoAccept  *bool     `json:"autoAccept"`
	Center      *MapPoint `json:"center"`
	ClearCenter bool      `json:"clearCenter"`
	Version     *uint64   `json:"version"`
}

func (s *Service) Dispatch(ctx context.Context) (DispatchSettings, error) {
	var settings DispatchSettings
	err := s.DB.WithContext(ctx).First(&settings, 1).Error
	return settings, err
}

var DispatchChanged = &Problem{"settings_changed", "设置已被其他老板更新，请刷新后重试"}

func (s *Service) ConfigureDispatch(ctx context.Context, actor Scope, in DispatchChange) (DispatchSettings, error) {
	var settings DispatchSettings
	if !actor.owner() {
		return settings, Forbidden
	}
	// Each confirmation is scoped to one setting.
	if in.Version == nil || (in.AutoAccept != nil) == (in.Center != nil || in.ClearCenter) || (in.Center != nil && (in.ClearCenter || !in.Center.valid())) {
		return settings, Invalid
	}
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		a, err := actor.verify(tx, true)
		if err != nil {
			return err
		}
		if err = locked(tx).First(&settings, 1).Error; err != nil {
			return err
		}
		if *in.Version != settings.Version {
			return DispatchChanged
		}
		changes := map[string]any{"version": settings.Version + 1}
		note := "移除默认地图中心"
		if in.AutoAccept != nil {
			changes["auto_accept"] = *in.AutoAccept
			note = "关闭自动接单"
			if *in.AutoAccept {
				note = "开启自动接单"
			}
		} else if in.ClearCenter {
			changes["center_latitude"] = nil
			changes["center_longitude"] = nil
		} else {
			point := in.Center.rounded()
			changes["center_latitude"], changes["center_longitude"] = point.Latitude, point.Longitude
			note = "调整配送地图中心"
		}
		if err = tx.Model(&DispatchSettings{}).Where("id = ?", 1).Updates(changes).Error; err != nil {
			return err
		}
		settings = DispatchSettings{}
		if err = tx.First(&settings, 1).Error; err != nil {
			return err
		}
		return entry(tx, a, Entry{Kind: "dispatch_settings", Category: "team", Note: note, CreatedAt: s.Now().UnixMilli()})
	})
	return settings, err
}

// Read the switch in the order transaction, also after manual review.
// Existing pending orders are not affected by a later settings change.
func prepareDispatch(tx *gorm.DB, order *Order, x *OrderInfo, now time.Time) (string, error) {
	var config DispatchSettings
	if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id", "auto_accept").First(&config, 1).Error; err != nil {
		return "", err
	}
	if !config.AutoAccept {
		return "new", nil
	}
	state, err := transition(*order, true, "accept", now)
	if err != nil {
		return "", err
	}
	order.State = state
	x.AcceptedBy = SystemReceiver
	x.AcceptedName = "系统自动接单"
	return "auto", nil
}
func publishDispatch(tx *gorm.DB, o Order, m Member, kind string, ms int64) error {
	if kind == "auto" {
		if err := entry(tx, Scope{}, Entry{Category: "orders", Kind: "auto_accept", Reference: o.ID, Member: m.Code, CreatedAt: ms}); err != nil {
			return err
		}
	}
	return queueNotices(tx, o.ID, kind, "", ms)
}

type Signal struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// Independent of the selected workbench filter. Deliberately omit all
// contacts, notes and map coordinates from foreground notification checks.
func (s *Service) Signals(ctx context.Context, a Scope) ([]Signal, error) {
	if !a.Merchant {
		return nil, Forbidden
	}
	type task struct{ ID, State, Courier string }
	var rows []task
	q := s.DB.WithContext(ctx).Table("orders AS o").Joins("LEFT JOIN order_infos AS i ON i.order_id=o.id").
		Select("o.id,o.state,COALESCE(i.courier,'') AS courier")
	queue := "(o.state IN ? AND i.courier = '' AND i.accepted_by = ?)"
	ready := []string{"accepted", "scheduled"}
	states := []string{"pending"}
	if a.owner() {
		states = append(states, "review")
	}
	assigned := []string{"accepted", "scheduled", "delivering"}
	if err := q.Where("o.state IN ? OR "+queue+" OR (o.state IN ? AND i.courier <> '' AND i.courier = ?)", states, ready, SystemReceiver, assigned, a.Code).
		Order("o.updated_at DESC,o.id DESC").Limit(100).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Signal, 0, len(rows))
	for _, r := range rows {
		kind := "new"
		if r.State == "review" {
			kind = "review"
		} else if r.Courier != "" {
			kind = "assign"
		}
		out = append(out, Signal{ID: r.ID, Kind: kind})
	}
	return out, nil
}

// Destination is the entire payload for one stop on the staff map.
// No recipient name, phone, door code from notes or payment details.
type Destination struct {
	ID               string    `json:"id"`
	State            string    `json:"state"`
	SlotID           string    `json:"slotId"`
	StartsAt         int64     `json:"startsAt"`
	EndsAt           int64     `json:"endsAt"`
	Area             string    `json:"area"`
	Room             string    `json:"room"`
	CourierName      string    `json:"courierName"`
	Location         *MapPoint `json:"location,omitempty" gorm:"-"`
	DeliveryLocation *MapPoint `json:"deliveryLocation,omitempty" gorm:"-"`
}

const MapPageSize = 50

func (s *Service) Destinations(ctx context.Context, actor Scope, offset int) ([]Destination, bool, error) {
	if !actor.Merchant || (!actor.owner() && (actor.Role != RoleCourier || actor.Code == "")) {
		return nil, false, Forbidden
	}
	if offset < 0 || offset > 100000 {
		return nil, false, Invalid
	}
	// One query keeps assignment, state and contact data in the same snapshot.
	query := s.DB.WithContext(ctx).Table("orders AS o").
		Joins("JOIN order_infos AS i ON i.order_id=o.id").
		Joins("LEFT JOIN delivery_points AS p ON p.reference=CONCAT('o:',o.id)").
		Joins("LEFT JOIN delivery_points AS d ON d.reference=CONCAT('d:',o.id)").
		Where("o.state IN ?", []string{"accepted", "scheduled", "delivering"})
	if !actor.owner() {
		query = query.Where("i.courier = ?", actor.Code)
	}
	var rows []struct {
		Destination
		Latitude, Longitude float64
		StaffLat, StaffLng  float64
	}
	err := query.Select(`o.id, o.state, o.slot_id, o.starts_at, o.ends_at,
        o.delivery_area AS area, o.delivery_room AS room, i.courier_name,
        COALESCE(p.latitude,0) AS latitude, COALESCE(p.longitude,0) AS longitude,
        COALESCE(d.latitude,0) AS staff_lat, COALESCE(d.longitude,0) AS staff_lng`).
		Order("o.ends_at,o.id").Offset(offset).Limit(MapPageSize + 1).Scan(&rows).Error
	if err != nil {
		return nil, false, err
	}
	more := len(rows) > MapPageSize
	if more {
		rows = rows[:MapPageSize]
	}
	stops := make([]Destination, 0, len(rows))
	for _, r := range rows {
		d := r.Destination
		point := MapPoint{Latitude: r.Latitude, Longitude: r.Longitude}
		staffPoint := MapPoint{Latitude: r.StaffLat, Longitude: r.StaffLng}
		if point.valid() {
			d.Location = &point
		} else if staffPoint.valid() {
			d.DeliveryLocation = &staffPoint
		}
		stops = append(stops, d)
	}
	return stops, more, nil
}
