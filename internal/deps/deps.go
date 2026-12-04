// Package deps holds the shared dependencies handed to every domain module.
package deps

import (
	"context"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/internal/agenthub"
	"mahiru/internal/auth"
	"mahiru/internal/config"
	"mahiru/internal/crud"
	"mahiru/internal/desired"
	"mahiru/internal/events"
	"mahiru/internal/geodata"
	"mahiru/internal/settings"
)

// Deps are shared panel dependencies.
type Deps struct {
	Cfg      config.Panel
	DB       *gorm.DB
	Bus      *events.Bus
	Auth     *auth.Service
	Settings *settings.Service
	Hub      *agenthub.Hub
	Desired  *desired.Builder
	// Admin is /api/v1/admin (authenticated admin or API token).
	Admin *gin.RouterGroup
	// User is /api/v1/user (authenticated end user).
	User *gin.RouterGroup
	// Public is /api/v1 (no authentication).
	Public *gin.RouterGroup
	// Root is the engine root (subscriptions, agent API).
	Root *gin.Engine
	// Background registers a loop started with the panel.
	Background func(fn func(ctx context.Context))
	// Geo keeps geosite.dat / geoip.dat (for agents, the routing simulator
	// and the geo rule lists clients fetch).
	Geo *geodata.Store
}

// CRUD returns crud dependencies.
func (d *Deps) CRUD() *crud.Deps { return &crud.Deps{DB: d.DB, Bus: d.Bus} }
