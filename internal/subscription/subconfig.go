package subscription

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/subscription/format"
)

// A subscription's own Mihomo / Clash config (编辑配置 / 编辑节点): a file
// template bound to that one subscription, used before any other template for
// clients that read Clash configs. The panel still writes the nodes into it,
// so new nodes appear without editing it again.

// ownConfig is the subscription's own config template (nil when it has none).
func (s *Service) ownConfig(sub *model.Subscription) *model.SubscriptionTemplate {
	var t model.SubscriptionTemplate
	if s.d.DB.Where("subscription_id = ? AND kind = ? AND format = ?", sub.ID, model.TemplateFile, format.FileClash).Take(&t).Error != nil {
		return nil
	}
	return &t
}

// SubConfig is the config the subscription renders for Mihomo, as a
// template: its own one, else the file template in use, else one made from
// what it renders now (groups that list every node become include-all).
func (s *Service) SubConfig(sub *model.Subscription) (content string, own bool, err error) {
	if t := s.ownConfig(sub); t != nil {
		return t.Content, true, nil
	}
	nodes, info, tplPlan, err := s.collect(sub)
	if err != nil {
		return "", false, err
	}
	if t := s.resolveTemplate(sub, "mihomo", tplPlan); t != nil && t.Kind == model.TemplateFile {
		return t.Content, false, nil
	}
	opt, tpl, err := s.options(sub, "mihomo", tplPlan, nodes)
	if err != nil {
		return "", false, err
	}
	opt.Userinfo = info
	out, err := s.generate("mihomo", nodes, opt, tpl)
	if err != nil {
		return "", false, err
	}
	body, err := templateFromRendered(out.Body)
	if err != nil {
		return "", false, err
	}
	return string(body), false, nil
}

// SaveSubConfig stores the subscription's own config after checking that it
// renders with the subscription's nodes.
func (s *Service) SaveSubConfig(sub *model.Subscription, content string) error {
	if len(content) > format.MaxFileTemplate {
		return httpx.InvalidField("content", "larger than 512 KB")
	}
	nodes, _, _, err := s.collect(sub)
	if err != nil {
		return err
	}
	if _, err := format.GenerateFile("mihomo", []byte(content), nodes, format.Options{}); err != nil {
		return httpx.InvalidField("content", err.Error())
	}
	t := s.ownConfig(sub)
	if t == nil {
		t = &model.SubscriptionTemplate{Kind: model.TemplateFile, Format: format.FileClash, Client: "any", Scope: "global",
			SubscriptionID: &sub.ID, Version: 1}
		if sub.OwnerKind == "user" {
			t.OwnerUserID = &sub.OwnerID
		}
	} else {
		t.Version++
	}
	t.Name = strings.TrimSpace(sub.Name + " 的配置")
	t.Content = content
	if err := s.d.DB.Save(t).Error; err != nil {
		return err
	}
	s.gen.Add(1)
	return nil
}

// ResetSubConfig drops the subscription's own config (it renders with its
// templates again).
func (s *Service) ResetSubConfig(sub *model.Subscription) error {
	err := s.d.DB.Where("subscription_id = ?", sub.ID).Delete(&model.SubscriptionTemplate{}).Error
	s.gen.Add(1)
	return err
}

// GroupView is one proxy group of a subscription's config (编辑节点).
type GroupView struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	Proxies    []string `json:"proxies"`
	IncludeAll bool     `json:"include_all"`
	// Filter: the group also picks nodes by name (filter / exclude-filter /
	// include-type); kept as it is
	Filter string `json:"filter,omitempty"`
}

// SubGroups lists the proxy groups of the subscription's config and the
// names a group may list: the subscription's nodes.
func (s *Service) SubGroups(sub *model.Subscription) (groups []GroupView, nodes []string, err error) {
	content, _, err := s.SubConfig(sub)
	if err != nil {
		return nil, nil, err
	}
	doc, list, err := groupsNode([]byte(content))
	if err != nil {
		return nil, nil, err
	}
	_ = doc
	for _, g := range list {
		v := GroupView{Name: mapStr(g, "name"), Type: mapStr(g, "type"), IncludeAll: mapStr(g, "include-all") == "true" ||
			mapStr(g, "include-all-proxies") == "true"}
		if p := mapGet(g, "proxies"); p != nil && p.Kind == yaml.SequenceNode {
			for _, it := range p.Content {
				if it.Value == "__PROXY_NODES__" {
					v.IncludeAll = true
					continue
				}
				v.Proxies = append(v.Proxies, it.Value)
			}
		}
		var f []string
		for _, k := range []string{"filter", "exclude-filter", "include-type", "exclude-type"} {
			if x := mapStr(g, k); x != "" {
				f = append(f, k+": "+x)
			}
		}
		v.Filter = strings.Join(f, " · ")
		if v.Proxies == nil {
			v.Proxies = []string{}
		}
		groups = append(groups, v)
	}
	all, _, _, err := s.collect(sub)
	if err != nil {
		return nil, nil, err
	}
	for _, n := range all {
		nodes = append(nodes, n.Name)
	}
	if groups == nil {
		groups = []GroupView{}
	}
	if nodes == nil {
		nodes = []string{}
	}
	return groups, nodes, nil
}

// SaveSubGroups writes the groups (their order, members and include-all)
// into the subscription's config; groups left out are removed, new names are
// added. Everything else in the config stays as it was.
func (s *Service) SaveSubGroups(sub *model.Subscription, groups []GroupView, renames map[string]string) error {
	content, _, err := s.SubConfig(sub)
	if err != nil {
		return err
	}
	doc, list, err := groupsNode([]byte(content))
	if err != nil {
		return err
	}
	byName := map[string]*yaml.Node{}
	for _, g := range list {
		byName[mapStr(g, "name")] = g
	}
	wantNames := map[string]bool{}
	for _, v := range groups {
		if n := strings.TrimSpace(v.Name); n != "" {
			wantNames[n] = true
		}
	}
	oldByNew := map[string]string{}
	renamedOld := map[string]bool{}
	for oldName, newName := range renames {
		oldName, newName = strings.TrimSpace(oldName), strings.TrimSpace(newName)
		if oldName != "" && newName != "" && oldName != newName && wantNames[newName] {
			oldByNew[newName] = oldName
			renamedOld[oldName] = true
		}
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	seen := map[string]bool{}
	used := map[*yaml.Node]bool{}
	for _, v := range groups {
		name := strings.TrimSpace(v.Name)
		if name == "" || seen[name] {
			return httpx.InvalidField("groups", fmt.Sprintf("empty or repeated group name %q", name))
		}
		seen[name] = true
		var g *yaml.Node
		if old := oldByNew[name]; old != "" {
			if cand := byName[old]; cand != nil && !used[cand] {
				g = cand
			}
		}
		if g == nil && !renamedOld[name] {
			if cand := byName[name]; cand != nil && !used[cand] {
				g = cand
			}
		}
		if g == nil {
			g = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		} else {
			used[g] = true
		}
		mapSet(g, "name", strNode(name))
		typ := strings.TrimSpace(v.Type)
		if typ == "" {
			typ = "select"
		}
		mapSet(g, "type", strNode(typ))
		proxies := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, p := range v.Proxies {
			if p = strings.TrimSpace(p); p != "" {
				proxies.Content = append(proxies.Content, strNode(p))
			}
		}
		mapDel(g, "include-all-proxies")
		if v.IncludeAll {
			mapSet(g, "include-all", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		} else {
			mapDel(g, "include-all")
		}
		if len(proxies.Content) > 0 || !v.IncludeAll {
			mapSet(g, "proxies", proxies)
		} else {
			mapDel(g, "proxies")
		}
		seq.Content = append(seq.Content, g)
	}
	root := doc.Content[0]
	mapSet(root, "proxy-groups", seq)
	renameRuleTargets(root, renames)
	out, err := format.EncodeYAMLNode(doc)
	if err != nil {
		return err
	}
	return s.SaveSubConfig(sub, string(out))
}

// renameRuleTargets points rules ("TYPE,VALUE,TARGET[,option]", "MATCH,TARGET")
// at a renamed group's new name.
func renameRuleTargets(root *yaml.Node, renames map[string]string) {
	rules := mapGet(root, "rules")
	if rules == nil || rules.Kind != yaml.SequenceNode || len(renames) == 0 {
		return
	}
	for _, r := range rules.Content {
		if r.Kind != yaml.ScalarNode {
			continue
		}
		parts := strings.Split(r.Value, ",")
		for i := 1; i < len(parts); i++ {
			if to, ok := renames[strings.TrimSpace(parts[i])]; ok && to != "" {
				parts[i] = to
			}
		}
		r.Value = strings.Join(parts, ",")
	}
}

// templateFromRendered turns a rendered Mihomo config into a template: the
// node list is left empty (the panel fills it) and a group that lists every
// node takes them with include-all instead, so new nodes join it.
func templateFromRendered(body []byte) ([]byte, error) {
	doc, list, err := groupsNode(body)
	if err != nil {
		return nil, err
	}
	root := doc.Content[0]
	names := map[string]bool{}
	if p := mapGet(root, "proxies"); p != nil {
		for _, n := range p.Content {
			if nm := mapStr(n, "name"); nm != "" {
				names[nm] = true
			}
		}
	}
	mapSet(root, "proxies", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle})
	for _, g := range list {
		p := mapGet(g, "proxies")
		if p == nil || len(names) == 0 {
			continue
		}
		had := 0
		var rest []*yaml.Node
		for _, it := range p.Content {
			if names[it.Value] {
				had++
				continue
			}
			rest = append(rest, it)
		}
		if had == len(names) {
			mapSet(g, "include-all", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
			p.Content = rest
			if len(rest) == 0 {
				mapDel(g, "proxies")
			}
		}
	}
	return format.EncodeYAMLNode(doc)
}

// groupsNode parses a Mihomo config and returns its proxy groups.
func groupsNode(body []byte) (*yaml.Node, []*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return nil, nil, httpx.InvalidField("content", err.Error())
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, httpx.InvalidField("content", errors.New("not a Mihomo / Clash config").Error())
	}
	var list []*yaml.Node
	if g := mapGet(doc.Content[0], "proxy-groups"); g != nil && g.Kind == yaml.SequenceNode {
		for _, it := range g.Content {
			if it.Kind == yaml.MappingNode {
				list = append(list, it)
			}
		}
	}
	return &doc, list, nil
}

func strNode(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func mapStr(m *yaml.Node, key string) string {
	if v := mapGet(m, key); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

func mapSet(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, strNode(key), v)
}

func mapDel(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return
		}
	}
}

// ---- HTTP: administrators (any subscription) ----

func (s *Service) subByID(c *gin.Context) (*model.Subscription, error) {
	var sub model.Subscription
	if err := s.d.DB.Where("id = ?", c.Param("id")).Take(&sub).Error; err != nil {
		return nil, httpx.NotFound("subscription")
	}
	return &sub, nil
}

// UserSub is a user's own subscription (the user center's endpoints).
func (s *Service) UserSub(userID, id string) (*model.Subscription, error) {
	var sub model.Subscription
	if err := s.d.DB.Where("id = ? AND owner_kind = ? AND owner_id = ?", id, "user", userID).Take(&sub).Error; err != nil {
		return nil, httpx.NotFound("subscription")
	}
	return &sub, nil
}

// HasOwnConfig tells whether a subscription has its own config.
func (s *Service) HasOwnConfig(subID string) bool {
	var n int64
	s.d.DB.Model(&model.SubscriptionTemplate{}).Where("subscription_id = ?", subID).Count(&n)
	return n > 0
}

// ConfigHandlers are the 编辑配置 / 编辑节点 endpoints for a subscription found by get.
func (s *Service) ConfigHandlers(get func(c *gin.Context) (*model.Subscription, error)) (getCfg, putCfg, delCfg, getGroups, putGroups gin.HandlerFunc) {
	getCfg = httpx.Handler(func(c *gin.Context) error {
		sub, err := get(c)
		if err != nil {
			return err
		}
		content, own, err := s.SubConfig(sub)
		if err != nil {
			return err
		}
		httpx.OK(c, gin.H{"content": content, "own": own})
		return nil
	})
	putCfg = httpx.Handler(func(c *gin.Context) error {
		sub, err := get(c)
		if err != nil {
			return err
		}
		var in struct {
			Content string `json:"content"`
		}
		if err := httpx.Bind(c, &in); err != nil {
			return err
		}
		if err := s.SaveSubConfig(sub, in.Content); err != nil {
			return err
		}
		httpx.OK(c, gin.H{"own": true})
		return nil
	})
	delCfg = httpx.Handler(func(c *gin.Context) error {
		sub, err := get(c)
		if err != nil {
			return err
		}
		if err := s.ResetSubConfig(sub); err != nil {
			return err
		}
		httpx.NoContent(c)
		return nil
	})
	getGroups = httpx.Handler(func(c *gin.Context) error {
		sub, err := get(c)
		if err != nil {
			return err
		}
		groups, nodes, err := s.SubGroups(sub)
		if err != nil {
			return err
		}
		httpx.OK(c, gin.H{"groups": groups, "nodes": nodes})
		return nil
	})
	putGroups = httpx.Handler(func(c *gin.Context) error {
		sub, err := get(c)
		if err != nil {
			return err
		}
		var in struct {
			Groups  []GroupView       `json:"groups"`
			Renames map[string]string `json:"renames"` // old name → new name (rules follow)
		}
		if err := httpx.Bind(c, &in); err != nil {
			return err
		}
		if len(in.Groups) > 200 {
			return httpx.InvalidField("groups", "at most 200 groups")
		}
		if err := s.SaveSubGroups(sub, in.Groups, in.Renames); err != nil {
			return err
		}
		httpx.OK(c, gin.H{"own": true})
		return nil
	})
	return
}
