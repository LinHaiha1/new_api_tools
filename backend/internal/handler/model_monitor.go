package handler

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/new-api-tools/backend/internal/service"
)

func RegisterMonitorRoutes(r *gin.Engine, api *gin.RouterGroup, m *service.ModelMonitor) {
	fail := func(c *gin.Context) { c.JSON(503, gin.H{"success": false, "message": "模型监控暂不可用"}) }
	config := func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		v, err := m.Config()
		if err != nil {
			fail(c)
			return
		}
		c.JSON(200, gin.H{"success": true, "data": v})
	}
	api.GET("/model-monitor/config", config)
	api.PUT("/model-monitor/config", func(c *gin.Context) {
		var v service.MonitorUpdate
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
		if c.ShouldBindJSON(&v) != nil {
			c.JSON(400, gin.H{"success": false, "message": "配置格式错误"})
			return
		}
		switch err := m.Save(v); err {
		case nil:
		case service.ErrMonitorConfig, service.ErrMonitorAddress, service.ErrMonitorKey:
			c.JSON(400, gin.H{"success": false, "message": err.Error()})
			return
		default:
			fail(c)
			return
		}
		config(c)
	})
	r.GET("/api/public/model-monitor", func(c *gin.Context) {
		v, err := m.Public(time.Now().Unix())
		if err != nil {
			fail(c)
			return
		}
		c.JSON(200, gin.H{"success": true, "data": v})
	})
}
