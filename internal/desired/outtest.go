package desired

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"time"

	"mahiru/internal/access"
	"mahiru/internal/core"
	"mahiru/internal/model"
	"mahiru/internal/protocol"
	"mahiru/internal/routing"
)

// OutboundTestConfig compiles a throw-away core configuration: a loopback,
// anonymous SOCKS inbound whose only route is the outbound under test (plus
// its dependencies). The agent runs it briefly and measures a real request.
func (b *Builder) OutboundTestConfig(ctx context.Context, serverID, outboundID string) (string, map[string]any, int, error) {
	db := b.DB.WithContext(ctx)
	bc := &buildCtx{db: db, now: time.Now().UTC(), site: b.Settings.Site(), certs: map[string]*model.Certificate{}, outbounds: map[string]*model.Outbound{}}
	if err := db.Where("id = ?", serverID).Take(&bc.server).Error; err != nil {
		return "", nil, 0, err
	}
	snap, err := access.Load(db, bc.now)
	if err != nil {
		return "", nil, 0, err
	}
	bc.snap = snap
	var outs []*model.Outbound
	db.Where("server_id IS NULL OR server_id = ?", serverID).Find(&outs)
	for _, o := range outs {
		bc.outbounds[o.ID] = o
	}
	target, ok := bc.outbounds[outboundID]
	if !ok {
		return "", nil, 0, fmt.Errorf("outbound is not available on this server")
	}
	var inputs []core.OutboundInput
	added := map[string]bool{}
	var add func(id string) error
	add = func(id string) error {
		if added[id] {
			return nil
		}
		o, ok := bc.outbounds[id]
		if !ok {
			return fmt.Errorf("outbound %s not found", id)
		}
		added[id] = true
		if v := model.Deref(o.ViaOutboundID); v != "" {
			if err := add(v); err != nil {
				return err
			}
		}
		for _, m := range o.Members.V {
			if err := add(m); err != nil {
				return err
			}
		}
		if f := model.Deref(o.FallbackID); f != "" {
			if err := add(f); err != nil {
				return err
			}
		}
		oi, err := bc.outboundInput(o)
		if err != nil {
			return err
		}
		inputs = append(inputs, oi)
		return nil
	}
	if err := add(outboundID); err != nil {
		return "", nil, 0, err
	}
	// every outbound involved must be available in Xray
	kind := protocol.CoreXray
	for _, oi := range inputs {
		if oi.Proxy != nil && oi.Proxy.Protocol != "wireguard" {
			if p, found := protocol.Lookup(oi.Proxy.Protocol); !found || !p.Cores[kind].Outbound {
				return "", nil, 0, fmt.Errorf("protocol %s is not available as an Xray outbound", oi.Proxy.Protocol)
			}
		}
	}
	port := 40000 + rand.IntN(20000)
	inb := model.Inbound{Name: "test", Tag: "in-test", Protocol: "socks", Listen: "127.0.0.1", Port: port, AllowAnonymous: true,
		Transport: model.J(model.TransportSpec{Type: "raw"}), Security: model.J(model.SecuritySpec{Type: "none"}), Settings: model.J(map[string]any{"udp": false})}
	ad, err := core.Get(kind)
	if err != nil {
		return "", nil, 0, err
	}
	all := append([]core.OutboundInput{{Tag: "direct", Kind: model.OutboundDirect}, {Tag: "block", Kind: model.OutboundBlock}}, inputs...)
	out, err := ad.Compile(&core.CompileInput{Instance: model.CoreInstance{Kind: kind}, Inbounds: []core.InboundInput{{Inbound: inb}},
		Outbounds: all, FinalTag: routing.OutboundTag(target)})
	if err != nil {
		return "", nil, 0, err
	}
	var cfg map[string]any
	if err := json.Unmarshal(out.Config, &cfg); err != nil {
		return "", nil, 0, err
	}
	return kind, cfg, port, nil
}
