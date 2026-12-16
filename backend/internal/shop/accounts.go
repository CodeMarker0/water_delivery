package shop

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *Service) Identify(ctx context.Context, subject string) (uint64, error) {
	db := s.DB.WithContext(ctx)
	var c Customer
	err := db.Where("subject = ?", subject).Take(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Both drivers enforce the unique subject, including concurrent first logins.
		err = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&Customer{Subject: subject}).Error
		if err == nil {
			err = db.Where("subject = ?", subject).Take(&c).Error
		}
	}
	return c.ID, err
}

// Register the first customer and assign the optional owner role in the same
// transaction. A pre-existing customer, a disabled option, or an earlier claim
// permanently closes the one-time bootstrap path.
func (s *Service) SignIn(ctx context.Context, subject, recipient string, firstAdmin bool) (uint64, error) {
	var settings StationSettings
	db := s.DB.WithContext(ctx)
	if err := db.First(&settings, 1).Error; err != nil {
		return 0, err
	}
	if settings.FirstRegistrationDone {
		id, err := s.Identify(ctx, subject)
		if err != nil {
			return 0, err
		}
		_, err = s.EnsureMember(ctx, id, recipient)
		return id, err
	}
	var id uint64
	err := db.Transaction(func(tx *gorm.DB) error {
		var state StationSettings
		if err := locked(tx).First(&state, 1).Error; err != nil {
			return err
		}
		var existing int64
		if err := tx.Model(&Customer{}).Count(&existing).Error; err != nil {
			return err
		}
		session := *s
		session.DB = tx
		var err error
		id, err = session.Identify(ctx, subject)
		if err != nil {
			return err
		}
		m, err := session.EnsureMember(ctx, id, recipient)
		if err != nil || state.FirstRegistrationDone {
			return err
		}
		if err = tx.Model(&state).Update("first_registration_done", true).Error; err != nil {
			return err
		}
		if existing != 0 || !firstAdmin {
			return nil
		}
		if err = tx.Model(&m).Updates(map[string]any{"role": RoleOwner, "name": "管理员"}).Error; err != nil {
			return err
		}
		return entry(tx, Scope{}, Entry{Category: "team", Kind: "role", Member: m.Code, Note: "首位用户自动授权为老板", CreatedAt: s.Now().UnixMilli()})
	})
	return id, err
}

func (s *Service) RecordVisit(ctx context.Context, id uint64) error {
	now := s.Now().In(location)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	row := MemberVisit{CustomerID: id, VisitDay: midnight.UnixMilli(), LastSeen: now.UnixMilli()}
	return s.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "customer_id"}, {Name: "visit_day"}},
		DoUpdates: clause.Assignments(map[string]any{
			"last_seen": gorm.Expr("GREATEST(member_visits.last_seen, ?)", row.LastSeen),
		}),
	}).Create(&row).Error
}

func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Missing
	}
	return err
}

func (s *Service) withCustomer(ctx context.Context, id uint64, work func(*gorm.DB, *Customer) error) error {
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var customer Customer
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&customer, id).Error
		if err != nil {
			return notFound(err)
		}
		return work(tx, &customer)
	})
}

func (s *Service) Addresses(ctx context.Context, id uint64) ([]Address, error) {
	var rows []Address
	db := s.DB.WithContext(ctx)
	err := db.Model(&Address{}).
		Select("addresses.*, CASE WHEN customers.default_address_id = addresses.id THEN 1 ELSE 0 END AS current_default").
		Joins("JOIN customers ON customers.id = addresses.customer_id").
		Where("addresses.customer_id = ?", id).
		Order("current_default DESC, addresses.created_at DESC, addresses.id DESC").Find(&rows).Error
	if err == nil && len(rows) > 0 {
		targets := make(map[string]**MapPoint, len(rows))
		for i := range rows {
			targets["a:"+rows[i].ID] = &rows[i].Location
		}
		err = loadPoints(db, targets)
		rows[0].IsDefault = true
	}
	return rows, err
}

type AddressInput struct {
	Contact
	RemoveLocation bool `json:"removeLocation"`
	IsDefault      bool `json:"isDefault"`
}

var phone = regexp.MustCompile("^1[3-9][0-9]{9}$")

func ValidDeliveryPhone(number string) bool { return phone.MatchString(number) }

func (c *Contact) validate() error {
	c.Name = strings.TrimSpace(c.Name)
	c.Phone = strings.TrimSpace(c.Phone)
	c.Area = strings.TrimSpace(c.Area)
	c.Room = strings.TrimSpace(c.Room)
	if !ValidDeliveryPhone(c.Phone) || c.Name == "" || c.Area == "" || c.Room == "" ||
		!validText(c.Name, 15) || !validText(c.Area, 40) || !validText(c.Room, 60) {
		return Invalid
	}
	switch c.Tag {
	case "", "家", "公司", "学校":
		return nil
	}
	return Invalid
}

func alternative(tx *gorm.DB, owner uint64, exclude string) (string, error) {
	var addr Address
	err := tx.Where("customer_id = ? AND id <> ?", owner, exclude).Order("created_at DESC, id DESC").Take(&addr).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return addr.ID, err
}

func (s *Service) PutAddress(ctx context.Context, owner uint64, id string, input AddressInput) (Address, error) {
	if input.Location != nil && (input.RemoveLocation || !input.Location.valid()) {
		return Address{}, Invalid
	}
	if input.Location != nil {
		p := input.Location.rounded()
		input.Location = &p
	}
	if err := input.Contact.validate(); err != nil {
		return Address{}, err
	}
	var addr Address
	err := s.withCustomer(ctx, owner, func(tx *gorm.DB, c *Customer) error {
		if id == "" {
			var count int64
			if err := tx.Model(&Address{}).Where("customer_id = ?", owner).Count(&count).Error; err != nil {
				return err
			}
			if count >= 30 {
				return AddressLimit
			}
			addr = Address{ID: randomID("a"), CustomerID: owner, Contact: input.Contact}
			if err := tx.Create(&addr).Error; err != nil {
				return err
			}
		} else {
			if err := tx.Where("customer_id = ? AND id = ?", owner, id).Take(&addr).Error; err != nil {
				return notFound(err)
			}
			if input.Location == nil && !input.RemoveLocation && addr.Area == input.Area && addr.Room == input.Room {
				keep, e := getPoint(tx, "a:"+addr.ID)
				if e != nil {
					return e
				}
				input.Location = keep
			}
			addr.Contact = input.Contact
			if err := tx.Model(&addr).Select("Name", "Phone", "Area", "Room", "Tag").Updates(&addr).Error; err != nil {
				return err
			}
		}
		if err := putPoint(tx, "a:"+addr.ID, addr.Location); err != nil {
			return err
		}
		next := c.DefaultAddressID
		if input.IsDefault || next == "" {
			next = addr.ID
		} else if next == addr.ID {
			other, err := alternative(tx, owner, addr.ID)
			if err != nil {
				return err
			}
			if other != "" {
				next = other
			}
		}
		addr.IsDefault = next == addr.ID
		if next != c.DefaultAddressID {
			return tx.Model(c).Update("default_address_id", next).Error
		}
		return nil
	})
	return addr, err
}

func (s *Service) DeleteAddress(ctx context.Context, owner uint64, id string) error {
	return s.withCustomer(ctx, owner, func(tx *gorm.DB, c *Customer) error {
		res := tx.Where("customer_id = ? AND id = ?", owner, id).Delete(&Address{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return Missing
		}
		if err := putPoint(tx, "a:"+id, nil); err != nil {
			return err
		}
		if c.DefaultAddressID != id {
			return nil
		}
		next, err := alternative(tx, owner, id)
		if err != nil {
			return err
		}
		return tx.Model(c).Update("default_address_id", next).Error
	})
}
