package api

import (
	"embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

// Only the static shell is public. Reading and changing orders always uses merchant middleware.
//
//go:embed desk/*
var deskFiles embed.FS

func registerDesk(router *gin.Engine, imageOrigin string) {
	imgSrc := "img-src 'self' blob:"
	if imageOrigin != "" {
		imgSrc += " " + imageOrigin
	}
	router.GET("/merchant", func(c *gin.Context) { c.Redirect(http.StatusFound, "/merchant/") })
	for path, mime := range map[string]string{
		"index.html":  "text/html; charset=utf-8",
		"security.js": "text/javascript; charset=utf-8",
		"app.js":      "text/javascript; charset=utf-8",
		"style.css":   "text/css; charset=utf-8",
	} {
		body, err := deskFiles.ReadFile("desk/" + path)
		if err != nil {
			panic(err)
		}
		route := "/merchant/" + path
		if path == "index.html" {
			route = "/merchant/"
		}
		router.GET(route, func(c *gin.Context) {
			c.Header("Content-Security-Policy", "default-src 'self'; "+imgSrc+"; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
			c.Header("Referrer-Policy", "no-referrer")
			c.Data(http.StatusOK, mime, body)
		})
	}
}
