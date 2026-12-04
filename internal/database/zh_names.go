package database

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// zhNames rewrites the English names and notes that earlier versions stored
// (generated rule and certificate names, ledger notes, audit summaries, alert
// texts, revision reasons) into the Chinese the panel writes today. Ids that
// the old texts carried are replaced by names. Text people typed themselves
// is never matched: every rule below matches a whole generated string.
func zhNames(tx *gorm.DB) error {
	n := &namer{tx: tx, cache: map[string]string{}}
	if err := n.chainRules(); err != nil {
		return err
	}
	if err := n.auditLogs(); err != nil {
		return fmt.Errorf("audit_logs: %w", err)
	}
	steps := []struct {
		table, col string
		fn         func(string) (string, bool)
	}{
		{"certificates", "name", func(s string) (string, bool) {
			if strings.HasSuffix(s, " (self-signed)") {
				return strings.TrimSuffix(s, " (self-signed)") + "（自签名）", true
			}
			return s, false
		}},
		{"traffic_ledgers", "note", n.ledgerNote},
		{"nodes", "remark", func(s string) (string, bool) {
			if s == "unmanaged: traffic and status of this node cannot be measured" {
				return "外部节点：流量和状态无法测量", true
			}
			return s, false
		}},
		{"resource_versions", "note", n.apply(versionNotes)},
		{"config_revisions", "reason", n.apply(revisionReasons)},
		{"speedtest_tasks", "name", n.apply(speedtestNames)},
		{"alert_events", "subject", n.apply(alertTexts)},
		{"alert_events", "message", n.apply(alertTexts)},
		{"in_app_notifications", "title", n.notificationTitle},
		{"in_app_notifications", "body", n.apply(alertTexts)},
		{"roles", "description", n.apply(roleDescriptions)},
	}
	for _, s := range steps {
		if err := rewrite(tx, s.table, s.col, s.fn); err != nil {
			return fmt.Errorf("%s.%s: %w", s.table, s.col, err)
		}
	}
	return nil
}

// rewrite applies fn to every non-empty value of table.col and stores the changed ones.
func rewrite(tx *gorm.DB, table, col string, fn func(string) (string, bool)) error {
	if !tx.Migrator().HasTable(table) || !tx.Migrator().HasColumn(table, col) {
		return nil
	}
	type row struct {
		ID  string
		Val string
	}
	var rows []row
	if err := tx.Table(table).Select("id, " + col + " AS val").Where(col + " <> ''").Scan(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		if v, ok := fn(r.Val); ok && v != r.Val {
			if err := tx.Table(table).Where("id = ?", r.ID).UpdateColumn(col, v).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// rule maps one generated English text to Chinese; $1… are the captured
// groups, and {id:N} puts the name behind the id captured as group N.
type rule struct {
	re  *regexp.Regexp
	out string
}

func r(pattern, out string) rule { return rule{regexp.MustCompile("^" + pattern + "$"), out} }

var idInText = regexp.MustCompile(`\{(id|bytes|task|kind|on|sev|metric):(\d)\}`)

func (n *namer) apply(rules []rule) func(string) (string, bool) {
	return func(s string) (string, bool) {
		for _, ru := range rules {
			m := ru.re.FindStringSubmatch(s)
			if m == nil {
				continue
			}
			out := ru.re.ReplaceAllString(s, ru.out)
			out = idInText.ReplaceAllStringFunc(out, func(tok string) string {
				p := idInText.FindStringSubmatch(tok)
				i, _ := strconv.Atoi(p[2])
				v := m[i]
				switch p[1] {
				case "id":
					return n.name(v)
				case "bytes":
					b, _ := strconv.ParseInt(v, 10, 64)
					return humanBytes(b)
				case "task":
					return taskKindName(v)
				case "kind":
					return speedtestKindName(v)
				case "on":
					if v == "true" || v == "on" {
						return "开启"
					}
					return "关闭"
				case "sev":
					return severityName(strings.ToLower(v))
				case "metric":
					return metricName(v)
				}
				return v
			})
			return out, true
		}
		// a whole value that is an id (old "dns withdrawn" messages, entitlement summaries) becomes its name
		if looksLikeID(s) {
			if nm := n.name(s); nm != s {
				return nm, true
			}
		}
		return s, false
	}
}

var versionNotes = []rule{
	r(`restored from version (\d+)`, "从版本 $1 恢复"),
}

var revisionReasons = []rule{
	r(`chain (.+) v(\d+)`, "转发链 $1 版本 $2"),
	r(`change`, "配置变更"),
	r(`manual resync`, "手动重新同步"),
	r(`mcp resync`, "MCP 重新同步"),
	r(`probe credential`, "测速凭据"),
}

var speedtestNames = []rule{
	r(`([a-z_]+) test`, "{kind:1} 测速"),
}

// auditSummaries are keyed by audit action, so only summaries the panel generated are matched.
var auditSummaries = map[string][]rule{
	"auth.login":                  {r(`login`, "登录")},
	"backups.restore":             {r(`staged; applied on next restart`, "已暂存，下次重启时生效")},
	"domains.sync":                {r(`(.+): (\d+) new, (\d+) updated`, "$1：新增 $2，更新 $3")},
	"external-subscriptions.sync": {r(`(\d+) new, (\d+) updated, (\d+) missing`, "新增 $1，更新 $2，缺失 $3")},
	"external-nodes.import":       {r(`(\d+) new, (\d+) updated`, "新增 $1，更新 $2")},
	"outbounds.import":            {r(`(\d+) outbounds`, "$1 个出口")},
	"forward-chains.restore":      {r(`restore version (\d+)`, "恢复到版本 $1")},
	"rule-sets.restore":           {r(`restore v(\d+)`, "恢复到版本 $1")},
	"forward-chains.deploy":       {r(`deploy version (\d+) to (\d+) servers`, "部署版本 $1 到 $2 台服务器")},
	"inbounds.batch_enable":       {r(`enabled=true on (\d+) inbounds`, "启用 $1 个入站"), r(`enabled=false on (\d+) inbounds`, "停用 $1 个入站")},
	"inbounds.clone":              {r(`clone of (.+)`, "复制自 $1")},
	"certificates.self_signed":    {r(`automatic certificate for (.+)`, "自动生成证书：$1")},
	"nodes.migrate":               {r(`(\d+) nodes → (.+)`, "$1 个节点 → $2")},
	"nodes.rename":                {r(`renamed (\d+) nodes with (".*")`, "按模板 $2 重命名 $1 个节点")},
	"nodes.share":                 {r(`share link for (\S+)`, "为用户 {id:1} 生成分享链接")},
	"nodes.sub_node":              {r(`(.+) under (.+)`, "在 $2 下创建 $1")},
	"system.setup":                {r(`initial setup`, "初始化面板")},
	"servers.traffic_monitor":     {r(`traffic monitoring (on|off) on (.+)`, "{on:1}流量监听：$2")},
	"servers.maintenance":         {r(`maintenance=(true|false) on (\d+) servers`, "{on:1}维护模式：$2 台服务器")},
	"servers.rollback":            {r(`rollback to revision (\d+)`, "回滚到版本 $1")},
	"tasks.create":                {r(`([a-z]+\.[a-z_]+) on (\S+)`, "{id:2} · {task:1}")},
	"speedtests.run":              {r(`([a-z_]+): (\d+) jobs`, "{kind:1}：$2 个任务")},
	"updates.agents":              {r(`(\d+) servers`, "$1 台服务器")},
	"users.batch_assign":          {r(`plan (.+) → (\d+) users`, "套餐 $1 → $2 个用户")},
	"plans.sync":                  {r(`synced (\d+) entitlements`, "同步 $1 个用户套餐")},
	"users.rotate_credentials":    {r(`(\d+) credentials`, "$1 个凭据")},
	"users.import":                {r(`(\d+) rows`, "$1 行")},
	"users.export":                {r(`(\d+) users`, "$1 个用户")},
	"users.register":              {r(`(.+) \(invite\)`, "$1（邀请注册）")},
}

// auditLogs rewrites generated audit summaries; entitlement summaries were the bare entitlement id.
func (n *namer) auditLogs() error {
	if !n.tx.Migrator().HasTable("audit_logs") {
		return nil
	}
	var rows []struct{ ID, Action, Summary string }
	if err := n.tx.Table("audit_logs").Select("id, action, summary").Where("summary <> ''").Scan(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		var v string
		var ok bool
		if rules, has := auditSummaries[row.Action]; has {
			v, ok = n.apply(rules)(row.Summary)
		} else if strings.HasPrefix(row.Action, "entitlements.") || row.Action == "tasks.create" {
			v, ok = n.apply(nil)(row.Summary)
		}
		if ok && v != row.Summary {
			if err := n.tx.Table("audit_logs").Where("id = ?", row.ID).UpdateColumn("summary", v).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// alertTexts covers the subjects and messages of every alert the engine fired in English.
var alertTexts = []rule{
	r(`server (.+) is offline`, "服务器 $1 离线"),
	r(`no heartbeat received from (.+)`, "没有收到 $1 的心跳"),
	r(`server (.+) recovered`, "服务器 $1 已恢复"),
	r(`server (.+) expires soon`, "服务器 $1 即将到期"),
	r(`server (.+) used (\d+)% of its monthly traffic`, "服务器 $1 本月流量已用 $2%"),
	r(`(.+) is back online`, "$1 重新上线"),
	r(`([a-z_]+) (\d+)% on server (\S+)`, "服务器 {id:3} {metric:1} $2%"),
	r(`value ([\d.]+) exceeds ([\d.]+)`, "当前 $1，阈值 $2"),
	r(`configuration deployment failed on (\S+)`, "服务器 {id:1} 配置下发失败"),
	r(`forward chain deployment failed`, "转发链部署失败"),
	r(`agent upgrade failed on (\S+)`, "服务器 {id:1} 的 Agent 升级失败"),
	r(`see task (\S+)`, "详见任务记录"),
	r(`certificate issuance failed`, "证书签发失败"),
	r(`certificate (.+) expires soon`, "证书 $1 即将过期"),
	r(`not after (.+)`, "有效期至 $1"),
	r(`rule set (.+) update failed`, "规则集 $1 更新失败"),
	r(`DNS record withdrawn \(server offline\)`, "服务器离线，DNS 记录已撤下"),
	r(`backup failed`, "备份失败"),
	r(`(\S+) is not installed \(install it from the panel: (.+)\)`, "$1 未安装（请在面板 $2 中安装）"),
	r(`node (.+) is unhealthy`, "节点 $1 不健康"),
	r(`repeated failed logins from (.+)`, "来自 $1 的多次登录失败"),
	r(`(\d+) failures in 10 minutes`, "10 分钟内失败 $1 次"),
	r(`plan (.+) of user (\S+) expires soon`, "用户 {id:2} 的套餐 $1 即将到期"),
	r(`user (\S+) has less than (\d+)% traffic left`, "用户 {id:1} 的剩余流量不足 $2%"),
	r(`(\d{4}-\d{2}-\d{2})T[0-9:.]+(Z|[+-]\d{2}:\d{2})`, "$1"),
	r(`Mahiru test notification`, "Mahiru 测试通知"),
	r(`In-app delivery works\.`, "站内通知正常。"),
}

var roleDescriptions = []rule{
	r(`Full access`, "全部权限"),
	r(`Network resources and operations`, "网络资源与运维"),
	r(`Users, plans and subscriptions`, "用户、套餐与订阅"),
	r(`Read-only access \(no secrets\)`, "只读（不含密钥）"),
}

var oldTitle = regexp.MustCompile(`^\[(CRITICAL|WARNING|INFO|RESOLVED)\] (.*)$`)

func (n *namer) notificationTitle(s string) (string, bool) {
	if m := oldTitle.FindStringSubmatch(s); m != nil {
		subject, _ := n.apply(alertTexts)(m[2])
		return "[" + severityName(strings.ToLower(m[1])) + "] " + subject, true
	}
	return n.apply(alertTexts)(s)
}

var (
	planAssigned = regexp.MustCompile(`^plan (.+) assigned \(limit (\d+) bytes\)$`)
	manualReset  = regexp.MustCompile(`^manual reset ?(.*)$`)
	renewed      = regexp.MustCompile(`^renewed \+(\d+) days ?(.*)$`)
	limitChange  = regexp.MustCompile(`^traffic limit ([+-])(\d+) bytes ?(.*)$`)
	ratioNote    = regexp.MustCompile(`^ratio up (\S+) down (\S+)$`)
)

func (n *namer) ledgerNote(s string) (string, bool) {
	switch {
	case s == "periodic reset":
		return "周期重置", true
	case s == "unbilled: user or node no longer exists":
		return "未计费：用户或节点已不存在", true
	case s == "unbilled: node is not a billing point":
		return "未计费：节点不计费", true
	case s == "unbilled: no entitlement covers this node":
		return "未计费：没有覆盖该节点的权益", true
	}
	if m := planAssigned.FindStringSubmatch(s); m != nil {
		b, _ := strconv.ParseInt(m[2], 10, 64)
		if b == 0 {
			return "分配套餐 " + m[1] + "（不限流量）", true
		}
		return "分配套餐 " + m[1] + "（流量 " + humanBytes(b) + "）", true
	}
	if m := manualReset.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace("手动重置 " + m[1]), true
	}
	if m := renewed.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace("续期 " + m[1] + " 天 " + m[2]), true
	}
	if m := limitChange.FindStringSubmatch(s); m != nil {
		b, _ := strconv.ParseInt(m[2], 10, 64)
		return strings.TrimSpace("流量额度 " + m[1] + humanBytes(b) + " " + m[3]), true
	}
	if m := ratioNote.FindStringSubmatch(s); m != nil {
		return "倍率 上行 " + m[1] + " 下行 " + m[2], true
	}
	return s, false
}

// chainRules renames the port forwards a chain generated ("chain:<chain>:<rule>").
func (n *namer) chainRules() error {
	if !n.tx.Migrator().HasTable("forward_rules") || !n.tx.Migrator().HasTable("forward_chains") {
		return nil
	}
	type row struct {
		ID, Name, GroupName, ChainName string
	}
	var rows []row
	if err := n.tx.Table("forward_rules AS f").Select("f.id, f.name, f.group_name, c.name AS chain_name").
		Joins("JOIN forward_chains AS c ON c.id = f.chain_id").Where("f.name LIKE ? OR f.group_name LIKE ?", "chain:%", "chain:%").
		Scan(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		upd := map[string]any{}
		if p := "chain:" + r.ChainName + ":"; strings.HasPrefix(r.Name, p) {
			upd["name"] = "转发链 " + r.ChainName + " · " + strings.TrimPrefix(r.Name, p)
		}
		if r.GroupName == "chain:"+r.ChainName {
			upd["group_name"] = "转发链 " + r.ChainName
		}
		if len(upd) > 0 {
			if err := n.tx.Table("forward_rules").Where("id = ?", r.ID).UpdateColumns(upd).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// namer turns ids into names (cached); unknown ids become "（已删除）".
type namer struct {
	tx    *gorm.DB
	cache map[string]string
}

var idShape = regexp.MustCompile(`^[a-z]{3}_[0-9A-Z]{26}$`)

func looksLikeID(s string) bool { return idShape.MatchString(s) }

func (n *namer) name(id string) string {
	if !looksLikeID(id) {
		return id
	}
	if v, ok := n.cache[id]; ok {
		return v
	}
	table, col := "", "name"
	switch id[:3] {
	case "srv":
		table = "servers"
	case "usr":
		table, col = "users", "username"
	case "nod":
		table = "nodes"
	case "chn":
		table = "forward_chains"
	case "ent":
		var u struct{ Username string }
		v := "（已删除）"
		if n.tx.Table("user_entitlements AS e").Select("u.username").Joins("JOIN users AS u ON u.id = e.user_id").
			Where("e.id = ?", id).Scan(&u).Error == nil && u.Username != "" {
			v = u.Username
		}
		n.cache[id] = v
		return v
	default:
		return id
	}
	var out struct{ V string }
	v := "（已删除）"
	if n.tx.Table(table).Select(col+" AS v").Where("id = ?", id).Scan(&out).Error == nil && out.V != "" {
		v = out.V
	}
	n.cache[id] = v
	return v
}

func humanBytes(b int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	v, i := float64(b), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d %s", int64(v), units[i])
	}
	return fmt.Sprintf("%.2f %s", v, units[i])
}

// The names below mirror server.TaskKindName, speedtest.KindName and
// notification.SeverityName; database sits below those packages.
func taskKindName(k string) string {
	m := map[string]string{
		"core.install": "安装内核", "core.uninstall": "卸载内核", "core.restart": "重启内核", "core.stop": "停止内核", "core.start": "启动内核", "dns.detect": "检测 DNS",
		"service.reload": "重载服务", "nginx.install": "安装 Nginx", "speedtest.run": "测速", "probe.egress": "出口探测",
		"diag.traceroute": "路由追踪", "diag.mtr": "MTR 诊断", "agent.upgrade": "升级 Agent", "logs.tail": "查看日志",
		"outbound.test": "测试出口", "reality.probe": "检测 REALITY 目标",
	}
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

func speedtestKindName(k string) string {
	m := map[string]string{"tcp_ping": "TCP 延迟", "http": "HTTP", "https": "HTTPS", "download": "下载", "proxy": "代理", "egress": "出口",
		"traceroute": "路由追踪", "mtr": "MTR"}
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

func severityName(s string) string {
	switch s {
	case "critical":
		return "严重"
	case "warning":
		return "警告"
	case "info":
		return "提示"
	case "resolved":
		return "已恢复"
	}
	return s
}

func metricName(e string) string {
	switch e {
	case "cpu_high":
		return "CPU"
	case "mem_high":
		return "内存"
	case "disk_high":
		return "磁盘"
	}
	return e
}
