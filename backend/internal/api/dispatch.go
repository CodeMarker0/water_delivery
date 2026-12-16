package api

import (
	"strconv"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func (a *API) dispatchSettings(c *gin.Context) {
	var settings shop.DispatchSettings
	var err error
	if c.Request.Method == "PUT" {
		var change shop.DispatchChange
		if !bind(c, &change) {
			return
		}
		settings, err = a.shop.ConfigureDispatch(c.Request.Context(), scope(c), change)
	} else {
		settings, err = a.shop.Dispatch(c.Request.Context())
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"autoAccept": settings.AutoAccept, "center": settings.Center(), "version": settings.Version,
		"notificationsEnabled": a.cfg.TemplateID != "" && a.cfg.AuthMode == "wechat"})
}

func (a *API) signals(c *gin.Context) {
	signals, err := a.shop.Signals(c.Request.Context(), scope(c))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"signals": signals})
}

func (a *API) destinations(c *gin.Context) {
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil {
		fail(c, shop.Invalid)
		return
	}
	actor := scope(c)
	stops, more, err := a.shop.Destinations(c.Request.Context(), actor, offset)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"stops": stops, "owner": actor.Role == shop.RoleOwner, "more": more, "limit": shop.MapPageSize})
}
func (a *API) setDestination(c *gin.Context) {
	var in struct {
		Version  int64         `json:"version"`
		Location shop.MapPoint `json:"location"`
	}
	if !bind(c, &in) {
		return
	}
	if err := a.shop.SetDestination(c.Request.Context(), scope(c), c.Param("id"), in.Version, in.Location); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}
