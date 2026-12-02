package access

import (
	"testing"
	"time"

	"mahiru/internal/model"
)

// TestAdminAccountNodes: an administrator's own account may use every
// enabled public node without limits; other users' nodes, disabled and
// external nodes are not included.
func TestAdminAccountNodes(t *testing.T) {
	owner := "usr_owner"
	s := &Snapshot{Now: time.Now(), Users: map[string]*model.User{}, Entitlements: map[string][]*model.UserEntitlement{},
		Nodes: map[string]*model.Node{}, Groups: map[string]*model.NodeGroup{}, Inbounds: map[string]*model.Inbound{},
		groupCache: map[string]map[string]bool{}}
	admin := &model.User{Username: "admin", AdminID: model.Ptr("adm_1")}
	admin.ID = "usr_admin"
	plain := &model.User{Username: "bob"}
	plain.ID = "usr_bob"
	s.Users[admin.ID], s.Users[plain.ID] = admin, plain
	add := func(id string, enabled bool, typ string, owner *string) {
		n := &model.Node{Enabled: enabled, Type: typ, OwnerUserID: owner}
		n.ID = id
		s.Nodes[id] = n
	}
	add("nod_a", true, "", nil)
	add("nod_b", true, "", nil)
	add("nod_off", false, "", nil)
	add("nod_ext", true, model.NodeExternal, nil)
	add("nod_owned", true, "", &owner)

	g := s.UserNodes(admin.ID)
	if len(g) != 2 || g["nod_a"] == nil || g["nod_b"] == nil {
		t.Fatalf("admin grants: %v", g)
	}
	if !g["nod_a"].Unlimited || g["nod_a"].ExpireAt != nil {
		t.Fatalf("admin grant not unlimited / permanent: %+v", g["nod_a"])
	}
	if n := len(s.UserNodes(plain.ID)); n != 0 {
		t.Fatalf("a user without entitlements got %d nodes", n)
	}
}
