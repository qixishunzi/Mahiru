package subscription

import (
	"context"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/events"
)

// Rendered documents are cached; anything that can change which nodes a
// subscription has must start a new generation — a deployed chain included
// (it creates or moves its relay nodes without a resource event).
func TestCacheGenerationFollowsChanges(t *testing.T) {
	s0 := testService(t)
	gin.SetMode(gin.TestMode)
	e := gin.New()
	d := s0.d
	d.Bus = events.New()
	d.Root, d.Public, d.Admin, d.User = e, e.Group("/api/v1"), e.Group("/api/v1/admin"), e.Group("/api/v1/user")
	d.Background = func(func(context.Context)) {}
	s := Register(d)
	for _, topic := range []string{"deploy.chain", "resource.nodes.created", "access.changed", "settings.site"} {
		before := s.gen.Load()
		d.Bus.Publish(topic, map[string]any{})
		if s.gen.Load() == before {
			t.Errorf("%s does not refresh rendered subscriptions", topic)
		}
	}
	before := s.gen.Load()
	d.Bus.Publish("server.metrics", map[string]any{})
	if s.gen.Load() != before {
		t.Error("unrelated events must keep the cache")
	}
}
