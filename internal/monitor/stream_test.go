package monitor

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mahiru/internal/auth"
	"mahiru/internal/deps"
	"mahiru/internal/events"
)

func TestAllowStreamTopicPermissions(t *testing.T) {
	mk := func(perms ...string) *auth.Principal {
		return &auth.Principal{Kind: auth.KindAdmin, ID: "adm_1", Perms: auth.NewPermSet(perms)}
	}
	cases := []struct {
		name  string
		p     *auth.Principal
		topic string
		want  bool
	}{
		{"nil principal denied", nil, "server.status", false},
		{"empty perms denied", mk(), "server.status", false},
		{"non-stream topic denied even for super", mk("*"), "settings.site", false},

		{"traffic:monitor gets traffic.live", mk("traffic:monitor"), "traffic.live", true},
		{"traffic:monitor gets traffic.monitor", mk("traffic:monitor"), "traffic.monitor", true},
		{"traffic:monitor gets live_conns", mk("traffic:monitor"), "live_conns", true},
		{"traffic:monitor gets traffic.billed", mk("traffic:monitor"), "traffic.billed", true},
		{"traffic:monitor denied server.status", mk("traffic:monitor"), "server.status", false},

		{"dashboard:read denied traffic.live", mk("dashboard:read"), "traffic.live", false},
		{"dashboard:read denied traffic.monitor", mk("dashboard:read"), "traffic.monitor", false},
		{"dashboard:read denied live_conns", mk("dashboard:read"), "live_conns", false},
		{"dashboard:read gets traffic.billed", mk("dashboard:read"), "traffic.billed", true},
		{"dashboard:read gets server.metrics", mk("dashboard:read"), "server.metrics", true},
		{"dashboard:read gets task.progress", mk("dashboard:read"), "task.progress", true},
		{"dashboard:read gets deploy", mk("dashboard:read"), "deploy", true},
		{"dashboard:read gets deploy.chain", mk("dashboard:read"), "deploy.chain", true},
		{"dashboard:read gets alert", mk("dashboard:read"), "alert", true},
		{"dashboard:read gets access.changed", mk("dashboard:read"), "access.changed", true},

		{"servers:read gets server.status", mk("servers:read"), "server.status", true},
		{"servers:read gets deploy", mk("servers:read"), "deploy", true},
		{"servers:read gets resource.servers", mk("servers:read"), "resource.servers", true},
		{"servers:read denied deploy.chain", mk("servers:read"), "deploy.chain", false},
		{"servers:read denied task.progress", mk("servers:read"), "task.progress", false},
		{"servers:read denied alert", mk("servers:read"), "alert", false},
		{"servers:read denied resource.users", mk("servers:read"), "resource.users", false},

		{"tasks:read gets task.progress", mk("tasks:read"), "task.progress", true},
		{"tasks:read gets task.done", mk("tasks:read"), "task.done", true},
		{"tasks:read denied server.status", mk("tasks:read"), "server.status", false},

		{"chains:read gets deploy", mk("chains:read"), "deploy", true},
		{"chains:read gets deploy.chain", mk("chains:read"), "deploy.chain", true},
		{"chains:read gets chain.status", mk("chains:read"), "chain.status", true},
		{"chains:read gets resource.forward-chains", mk("chains:read"), "resource.forward-chains", true},
		{"chains:read denied server.status", mk("chains:read"), "server.status", false},

		{"alerts:read gets alert", mk("alerts:read"), "alert", true},
		{"alerts:read gets alert.node_unhealthy", mk("alerts:read"), "alert.node_unhealthy", true},
		{"alerts:read gets resource.alert-rules", mk("alerts:read"), "resource.alert-rules", true},
		{"alerts:read denied server.status", mk("alerts:read"), "server.status", false},

		{"users:write implies resource.users", mk("users:write"), "resource.users", true},
		{"users:read denied resource.servers", mk("users:read"), "resource.servers", false},
		{"super gets traffic.live", mk("*"), "traffic.live", true},
	}
	for _, tc := range cases {
		if got := allowStreamTopic(tc.p, tc.topic); got != tc.want {
			t.Errorf("%s (%q): got %v, want %v", tc.name, tc.topic, got, tc.want)
		}
	}
}

// An admin without dashboard:read can still open GET /events/stream and receives
// only the events their permissions cover.
func TestStreamEndpointPerPrincipalScoping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	bus := events.New()
	r := gin.New()
	adm := r.Group("/api/v1/admin", func(c *gin.Context) {
		auth.SetPrincipal(c, &auth.Principal{
			Kind:  auth.KindAdmin,
			ID:    "adm_ops",
			Perms: auth.NewPermSet([]string{"servers:read"}),
		})
		c.Next()
	})
	Register(&deps.Deps{
		Bus:        bus,
		Admin:      adm,
		Background: func(func(context.Context)) {},
	}, NewRing(16))

	srv := httptest.NewServer(r)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/admin/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 without dashboard:read, got %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	// Wait for the initial ": connected" line so subscription is active.
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), ": connected") {
			break
		}
	}

	// Publish disallowed events first, then an allowed event.
	bus.Publish("traffic.live", map[string]any{"secret": true})
	bus.Publish("alert", map[string]any{"id": "al_1"})
	bus.Publish("task.progress", map[string]any{"task_id": "tsk_1"})
	bus.Publish("resource.users", map[string]any{"id": "usr_1"})
	bus.Publish("server.status", map[string]any{"server_id": "srv_1", "status": "online"})

	var received []string
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev struct {
			Topic string `json:"topic"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
			t.Fatalf("bad SSE JSON %q: %v", line, err)
		}
		received = append(received, ev.Topic)
		if ev.Topic == "server.status" {
			cancel()
			break
		}
	}
	if len(received) != 1 || received[0] != "server.status" {
		t.Fatalf("expected only [server.status], got %v", received)
	}
}
