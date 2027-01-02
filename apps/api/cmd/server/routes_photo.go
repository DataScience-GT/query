package main

import (
	"github.com/gin-gonic/gin"

	"github.com/DataScience-GT/query/apps/api/internal/photos"
)

// mountPhotos serves uploaded profile photos at /files/photo/{name}. It takes no
// database pool on purpose: showing a photo must not wake the database.
func mountPhotos(engine *gin.Engine, store photos.Store) {
	getHead(engine, "/files/photo/:name", func(c *gin.Context) {
		photos.Serve(c.Writer, c.Request, store, c.Param("name"))
	})
}
