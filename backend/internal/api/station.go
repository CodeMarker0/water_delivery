package api

import (
	"strconv"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func (a *API) registerStation(g *gin.RouterGroup) {
	g.GET("/orders", a.orders)
	g.GET("/signals", a.signals)
	g.GET("/orders/:id", a.detail)
	for _, action := range []string{"accept", "claim", "dispatch", "complete", "collect", "cancel"} {
		g.POST("/orders/:id/"+action, a.change(action))
	}
	g.POST("/orders/:id/assign", a.assign)
	g.GET("/team", a.team)
	owner := g.Group("", func(c *gin.Context) {
		s := scope(c)
		if !s.Merchant || (s.CustomerID != 0 && s.Role != shop.RoleOwner) {
			fail(c, shop.Forbidden)
			return
		}
		c.Next()
	})
	owner.POST("/web/inspect", a.inspectApproval)
	owner.POST("/web/decide", a.decideApproval)
	owner.GET("/security/events", a.securityEvents)
	owner.GET("/dispatch-settings", a.dispatchSettings)
	owner.PUT("/dispatch-settings", a.dispatchSettings)
	owner.POST("/orders/:id/approve", a.change("approve"))
	owner.PUT("/team", a.authorize)
	owner.GET("/products", a.products)
	owner.POST("/products", a.saveProduct)
	owner.PUT("/products/:id", a.saveProduct)
	owner.POST("/products/:id/status", a.productStatus)
	owner.PUT("/inventory", a.setInventory)
	owner.PUT("/inventory/:id", a.setStock)
	owner.GET("/inventory/:id/history", a.stockHistory)
	owner.POST("/product-images", a.uploadImage)
	owner.GET("/members", a.members)
	owner.POST("/members/search", a.members)
	owner.POST("/entries/search", a.entries)
	owner.POST("/recharges/search", a.recharges)
	owner.GET("/members/:code", a.memberDetail)
	owner.PUT("/members/:code", a.manageMember)
	owner.GET("/report", a.report)
	owner.GET("/summary", a.summary)
	owner.GET("/entries", a.entries)
	owner.GET("/recharges", a.recharges)
	owner.GET("/offers", a.offers)
	owner.PUT("/offers", a.saveOffer)
	owner.POST("/coupons", a.issue)
}

func (a *API) staff(c *gin.Context) {
	actor, err := a.shop.Staff(c.Request.Context(), scope(c).CustomerID)
	if err != nil {
		fail(c, err)
		return
	}
	if actor.AccessVersion != scope(c).AccessVersion {
		reject(c, 401, "session_rotated", "权限已更新，请重新登录")
		return
	}
	c.Set("scope", actor)
	c.Next()
}

func (a *API) me(c *gin.Context) {
	b, err := a.shop.Benefits(c.Request.Context(), scope(c).CustomerID)
	if err != nil {
		fail(c, err)
		return
	}
	template := ""
	if b.Member.Role == shop.RoleOwner || b.Member.Role == shop.RoleCourier {
		template = a.cfg.TemplateID
	}
	member, offer := walletOverview(c, b)
	c.JSON(200, gin.H{"member": member, "coupons": b.Coupons, "offer": offer, "referral": b.Referral, "paymentEnabled": a.pay != nil, "templateId": template})
}

func (a *API) refer(c *gin.Context) {
	var in struct {
		Token string `json:"token"`
	}
	if !bind(c, &in) {
		return
	}
	if err := a.shop.Refer(c.Request.Context(), scope(c).CustomerID, in.Token); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

func (a *API) team(c *gin.Context) {
	data, err := a.shop.Team(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"team": data})
}

func (a *API) authorize(c *gin.Context) {
	var in shop.Employee
	if !bind(c, &in) {
		return
	}
	if err := a.shop.Authorize(c.Request.Context(), scope(c), in); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

func (a *API) subscribe(c *gin.Context) {
	var in struct {
		Enabled    *bool  `json:"enabled"`
		TemplateID string `json:"templateId"`
	}
	if !bind(c, &in) {
		return
	}
	if in.Enabled == nil || a.cfg.TemplateID == "" || in.TemplateID != a.cfg.TemplateID {
		fail(c, shop.Invalid)
		return
	}
	// Retain an encrypted delivery identifier only after a real staff opt-in.
	var recipient string
	if *in.Enabled {
		id, ok := a.confirmedIdentity(c)
		if !ok {
			return
		}
		encoded, err := a.sealID(id)
		if err != nil {
			fail(c, err)
			return
		}
		recipient = encoded
	}
	if err := a.shop.Subscribe(c.Request.Context(), scope(c), *in.Enabled, recipient); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

func (a *API) assign(c *gin.Context) {
	var in struct {
		Code string `json:"code"`
	}
	if !bind(c, &in) {
		return
	}
	order, err := a.shop.UpdateOrder(c.Request.Context(), scope(c), c.Param("id"), "assign", in.Code)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, order)
}

func (a *API) products(c *gin.Context) {
	rows, enabled, err := a.shop.ManagedCatalog(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	a.attachPhotoURLs(c.Request.Context(), rows)
	c.JSON(200, gin.H{"products": rows, "assetVersion": AssetVersion, "inventoryEnabled": enabled, "imageStorage": a.imageStorage()})
}

func (a *API) saveProduct(c *gin.Context) {
	var in shop.Product
	if !bind(c, &in) {
		return
	}
	id := c.Param("id")
	if id != "" && id != in.ID {
		fail(c, shop.Invalid)
		return
	}
	in.ImageURL = ""
	if in.ImageKey != nil && *in.ImageKey != "" {
		present, err := a.havePhoto(c.Request.Context(), *in.ImageKey)
		if err != nil {
			fail(c, err)
			return
		}
		if !present {
			fail(c, shop.Invalid)
			return
		}
	}
	p, err := a.shop.SaveProduct(c.Request.Context(), scope(c), in, id == "", nil)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, p)
}

func (a *API) productStatus(c *gin.Context) {
	var in struct {
		Active *bool `json:"active"`
	}
	if !bind(c, &in) {
		return
	}
	if in.Active == nil {
		fail(c, shop.Invalid)
		return
	}
	p, err := a.shop.SaveProduct(c.Request.Context(), scope(c), shop.Product{ID: c.Param("id")}, false, in.Active)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, p)
}

func (a *API) summary(c *gin.Context) {
	p, err := shop.Range(c.Query("from"), c.Query("to"))
	if err != nil {
		fail(c, err)
		return
	}
	data, err := a.shop.Summary(c.Request.Context(), p)
	if err != nil {
		fail(c, err)
		return
	}
	settings, err := a.shop.Dispatch(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, struct {
		shop.Summary
		AutoAccept bool `json:"autoAccept"`
	}{data, settings.AutoAccept})
}

func (a *API) entries(c *gin.Context) {
	p, err := shop.Range(c.Query("from"), c.Query("to"))
	if err != nil {
		fail(c, err)
		return
	}
	limit, e1 := strconv.Atoi(c.DefaultQuery("limit", "30"))
	offset, e2 := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if e1 != nil || e2 != nil {
		fail(c, shop.Invalid)
		return
	}
	ref, ok := filterText(c, "ref")
	if !ok {
		return
	}
	rows, err := a.shop.Entries(c.Request.Context(), scope(c), p, c.Query("category"), ref, offset, limit)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"entries": walletEntries(c, rows), "limit": limit, "offset": offset})
}

func (a *API) recharges(c *gin.Context) {
	p, err := shop.Range(c.Query("from"), c.Query("to"))
	if err != nil {
		fail(c, err)
		return
	}
	limit, e1 := strconv.Atoi(c.DefaultQuery("limit", "30"))
	offset, e2 := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if e1 != nil || e2 != nil {
		fail(c, shop.Invalid)
		return
	}
	ref, ok := filterText(c, "ref")
	if !ok {
		return
	}
	rows, err := a.shop.Recharges(c.Request.Context(), scope(c), p, ref, offset, limit)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"recharges": rows, "limit": limit, "offset": offset})
}

func (a *API) offers(c *gin.Context) {
	o, err := a.shop.Offer(c.Request.Context())
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"offer": o, "paymentEnabled": a.pay != nil, "notificationsEnabled": a.cfg.TemplateID != ""})
}

func (a *API) saveOffer(c *gin.Context) {
	var in shop.Offer
	if !bind(c, &in) {
		return
	}
	if err := a.shop.SaveOffer(c.Request.Context(), scope(c), in); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}

func (a *API) issue(c *gin.Context) {
	var in shop.CouponInput
	if !bind(c, &in) {
		return
	}
	if err := a.shop.Issue(c.Request.Context(), scope(c), c.GetHeader("Idempotency-Key"), in); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}
