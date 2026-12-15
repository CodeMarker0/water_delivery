package api

import (
	"strconv"
	"strings"

	"github.com/CodeMarker0/water_delivery/backend/internal/shop"
	"github.com/gin-gonic/gin"
)

func pageBounds(c *gin.Context) (offset, limit int, ok bool) {
	offset, err1 := strconv.Atoi(c.DefaultQuery("offset", "0"))
	limit, err2 := strconv.Atoi(c.DefaultQuery("limit", "25"))
	if err1 != nil || err2 != nil || limit < 1 || limit > 100 || offset < 0 {
		fail(c, shop.Invalid)
		return 0, 0, false
	}
	return offset, limit, true
}

func (a *API) setInventory(c *gin.Context) {
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !bind(c, &in) {
		return
	}
	if in.Enabled == nil {
		fail(c, shop.Invalid)
		return
	}
	if err := a.shop.SetInventory(c.Request.Context(), scope(c), *in.Enabled); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}
func (a *API) setStock(c *gin.Context) {
	var in shop.StockInput
	if !bind(c, &in) {
		return
	}
	if err := a.shop.SetStock(c.Request.Context(), scope(c), c.Param("id"), in); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}
func (a *API) stockHistory(c *gin.Context) {
	offset, limit, ok := pageBounds(c)
	if !ok {
		return
	}
	rows, err := a.shop.StockHistory(c.Request.Context(), scope(c), c.Param("id"), offset, limit)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"movements": rows, "offset": offset, "limit": limit})
}
func filterText(c *gin.Context, key string) (string, bool) {
	if c.Request.Method == "POST" {
		var in struct {
			Query string `json:"query"`
		}
		if !bind(c, &in) {
			return "", false
		}
		return in.Query, true
	}
	// Previous trial clients can still complete a search during the rollout.
	return c.Query(key), true
}

func (a *API) members(c *gin.Context) {
	offset, limit, ok := pageBounds(c)
	if !ok {
		return
	}
	q, ok := filterText(c, "q")
	if !ok {
		return
	}
	rows, total, err := a.shop.Members(c.Request.Context(), scope(c), q, c.Query("role"), offset, limit)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"members": rows, "offset": offset, "limit": limit, "total": total})
}
func (a *API) memberDetail(c *gin.Context) {
	row, err := a.shop.MemberDetail(c.Request.Context(), scope(c), strings.ToUpper(c.Param("code")))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, row)
}
func (a *API) manageMember(c *gin.Context) {
	var in shop.MemberEdit
	if !bind(c, &in) {
		return
	}
	if err := a.shop.ManageMember(c.Request.Context(), scope(c), strings.ToUpper(c.Param("code")), in); err != nil {
		fail(c, err)
		return
	}
	c.Status(204)
}
func (a *API) report(c *gin.Context) {
	p, err := shop.Range(c.Query("from"), c.Query("to"))
	if err != nil {
		fail(c, err)
		return
	}
	data, err := a.shop.Report(c.Request.Context(), scope(c), p)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, data)
}
