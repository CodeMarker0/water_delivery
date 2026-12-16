package shop

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"

	"gorm.io/gorm"
)

// Manually selected GCJ-02 delivery point. This is not the device's location.
type MapPoint struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

func (p *MapPoint) UnmarshalJSON(data []byte) error {
	var raw struct {
		Lat *float64 `json:"latitude"`
		Lng *float64 `json:"longitude"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	if raw.Lat == nil || raw.Lng == nil {
		return Invalid
	}
	*p = MapPoint{Latitude: *raw.Lat, Longitude: *raw.Lng}
	if !p.valid() {
		return Invalid
	}
	return nil
}
func (p MapPoint) valid() bool {
	return math.Abs(p.Latitude) <= 90 && math.Abs(p.Longitude) <= 180 && !(math.Abs(p.Latitude) < 0.000001 && math.Abs(p.Longitude) < 0.000001)
}
func (p MapPoint) rounded() MapPoint {
	return MapPoint{Latitude: math.Round(p.Latitude*1e6) / 1e6, Longitude: math.Round(p.Longitude*1e6) / 1e6}
}

// Independent of the existing address/order tables so production upgrades
// are additive. An order keeps its original destination until it closes.
type DeliveryPoint struct {
	Reference string `gorm:"primaryKey;size:40"`
	MapPoint  `gorm:"embedded"`
}

func putPoint(tx *gorm.DB, ref string, p *MapPoint) error {
	if p == nil {
		return tx.Where("reference = ?", ref).Delete(&DeliveryPoint{}).Error
	}
	if !p.valid() {
		return Invalid
	}
	return tx.Save(&DeliveryPoint{Reference: ref, MapPoint: p.rounded()}).Error
}
func getPoint(tx *gorm.DB, ref string) (*MapPoint, error) {
	var row DeliveryPoint
	err := tx.Where("reference = ?", ref).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row.MapPoint, nil
}
func loadPoints(tx *gorm.DB, targets map[string]*Contact) error {
	if len(targets) == 0 {
		return nil
	}
	refs := make([]string, 0, len(targets))
	for ref := range targets {
		refs = append(refs, ref)
	}
	var points []DeliveryPoint
	if err := tx.Where("reference IN ?", refs).Find(&points).Error; err != nil {
		return err
	}
	for i := range points {
		p := &points[i]
		if destination := targets[p.Reference]; destination != nil {
			destination.Location = &p.MapPoint
		}
	}
	return nil
}
