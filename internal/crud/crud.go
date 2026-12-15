// Package crud is a generic, metadata driven CRUD engine for GORM models.
// It provides whitelisted search/filter/sort/pagination, partial updates that
// never clobber unspecified or secret fields, validation hooks, reference
// checks before delete, audit logging, batch actions and change events.
package crud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	"mahiru/internal/audit"
	"mahiru/internal/auth"
	"mahiru/internal/events"
	"mahiru/internal/httpx"
	"mahiru/pkg/secret"
)

// Field types understood by the frontend.
const (
	TString   = "string"
	TText     = "text"
	TInt      = "int"
	TFloat    = "float"
	TBool     = "bool"
	TEnum     = "enum"
	TRef      = "ref"
	TRefs     = "refs"
	TTags     = "tags"
	TJSON     = "json"
	TTime     = "datetime"
	TBytes    = "bytes"
	TBps      = "bps"
	TSecret   = "secret"
	TCode     = "code"
	TCIDRList = "cidrs"
)

// Field describes one API field of a resource.
type Field struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Enum      []string `json:"enum,omitempty"`
	Ref       string   `json:"ref,omitempty"` // referenced resource name
	Required  bool     `json:"required,omitempty"`
	List      bool     `json:"list,omitempty"`
	Filter    bool     `json:"filter,omitempty"`
	Search    bool     `json:"search,omitempty"`
	Sort      bool     `json:"sort,omitempty"`
	ReadOnly  bool     `json:"read_only,omitempty"`
	Immutable bool     `json:"immutable,omitempty"` // settable on create only
	Hidden    bool     `json:"hidden,omitempty"`    // not shown in generic forms
	Group     string   `json:"group,omitempty"`
	Min       *int64   `json:"min,omitempty"`
	Max       *int64   `json:"max,omitempty"`
	Default   any      `json:"default,omitempty"`
	// NotEnforced marks a setting that is stored and shown but not yet
	// enforced by the data plane (see docs/ROADMAP.md "已知问题"); forms warn
	// about it so that nothing pretends to be in effect.
	NotEnforced bool `json:"not_enforced,omitempty"`
}

// Ctx is passed to hooks.
type Ctx struct {
	Gin *gin.Context
	DB  *gorm.DB
	P   *auth.Principal
}

// Context returns the request context.
func (c *Ctx) Context() context.Context { return c.Gin.Request.Context() }

// Resource configures CRUD for model T.
type Resource[T any] struct {
	Name        string // URL segment, e.g. "server-groups"
	Perm        string // permission resource, e.g. "servers"
	Fields      []Field
	DefaultSort string
	ReadOnly    bool
	NoCreate    bool
	NoDelete    bool

	Defaults     func(c *Ctx, obj *T)
	Validate     func(c *Ctx, obj *T, old *T) error // old == nil on create
	BeforeSave   func(c *Ctx, tx *gorm.DB, obj *T, old *T) error
	AfterSave    func(c *Ctx, tx *gorm.DB, obj *T, old *T) error
	PreDelete    func(c *Ctx, obj *T) error
	BeforeDelete func(c *Ctx, tx *gorm.DB, obj *T) error
	References   func(db *gorm.DB, id string) ([]httpx.Reference, error)
	Scope        func(c *Ctx, q *gorm.DB) *gorm.DB
	Present      func(c *Ctx, obj *T) any
	PresentMany  func(c *Ctx, items []T) []any
	Batch        map[string]func(c *Ctx, ids []string, payload json.RawMessage) (any, error)
	Summary      func(obj *T) string
}

// Deps are shared dependencies.
type Deps struct {
	DB  *gorm.DB
	Bus *events.Bus
}

// Meta is the published metadata of a resource.
type Meta struct {
	Name         string   `json:"name"`
	Perm         string   `json:"perm"`
	Fields       []Field  `json:"fields"`
	DefaultSort  string   `json:"default_sort"`
	CanCreate    bool     `json:"can_create"`
	CanUpdate    bool     `json:"can_update"`
	CanDelete    bool     `json:"can_delete"`
	BatchActions []string `json:"batch_actions"`
}

var (
	metaMu   sync.RWMutex
	registry = map[string]Meta{}
)

// Metas returns all registered resource metadata sorted by name.
func Metas() []Meta {
	metaMu.RLock()
	defer metaMu.RUnlock()
	out := make([]Meta, 0, len(registry))
	for _, m := range registry {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

type fieldInfo struct {
	f      Field
	sf     *schema.Field
	column string
	secret bool
}

type engine[T any] struct {
	r      *Resource[T]
	deps   *Deps
	fields map[string]*fieldInfo // by json name
	sch    *schema.Schema
	idKind reflect.Kind
}

func isIntKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

func isUintKind(k reflect.Kind) bool {
	switch k {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	}
	return false
}

// Register mounts CRUD routes for r on g and records its metadata.
func Register[T any](g *gin.RouterGroup, deps *Deps, r *Resource[T]) {
	sch, err := schema.Parse(new(T), &sync.Map{}, deps.DB.NamingStrategy)
	if err != nil {
		panic(fmt.Sprintf("crud: parse %s: %v", r.Name, err))
	}
	var idKind reflect.Kind
	if idField := sch.LookUpField("ID"); idField != nil {
		idKind = idField.FieldType.Kind()
	} else if sch.PrioritizedPrimaryField != nil {
		idKind = sch.PrioritizedPrimaryField.FieldType.Kind()
	}
	e := &engine[T]{r: r, deps: deps, fields: map[string]*fieldInfo{}, sch: sch, idKind: idKind}
	byJSON := map[string]*schema.Field{}
	for _, sf := range sch.Fields {
		name := strings.Split(sf.StructField.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		byJSON[name] = sf
	}
	for _, f := range r.Fields {
		sf, ok := byJSON[f.Name]
		if !ok {
			panic(fmt.Sprintf("crud: %s: field %q has no model column", r.Name, f.Name))
		}
		_, isSecret := sf.StructField.Type.MethodByName("Plain")
		if sf.StructField.Type == reflect.TypeOf(secret.String("")) {
			isSecret = true
		}
		e.fields[f.Name] = &fieldInfo{f: f, sf: sf, column: sf.DBName, secret: isSecret}
	}
	if r.DefaultSort == "" {
		r.DefaultSort = "created_at desc"
	}
	read := auth.Perm(r.Perm + ":read")
	write := auth.Perm(r.Perm + ":write")
	base := "/" + r.Name
	g.GET(base, read, httpx.Handler(e.list))
	g.GET(base+"/:id", read, httpx.Handler(e.get))
	g.GET(base+"/:id/references", read, httpx.Handler(e.refs))
	if !r.ReadOnly {
		if !r.NoCreate {
			g.POST(base, write, httpx.Handler(e.create))
		}
		g.PATCH(base+"/:id", write, httpx.Handler(e.update))
		if !r.NoDelete {
			g.DELETE(base+"/:id", write, httpx.Handler(e.delete))
		}
		g.POST(base+"/batch", write, httpx.Handler(e.batch))
	}
	actions := []string{}
	if !r.ReadOnly {
		actions = append(actions, "update")
		if !r.NoDelete {
			actions = append(actions, "delete")
		}
	}
	for k := range r.Batch {
		actions = append(actions, k)
	}
	sort.Strings(actions)
	metaMu.Lock()
	registry[r.Name] = Meta{Name: r.Name, Perm: r.Perm, Fields: r.Fields, DefaultSort: r.DefaultSort,
		CanCreate: !r.ReadOnly && !r.NoCreate, CanUpdate: !r.ReadOnly, CanDelete: !r.ReadOnly && !r.NoDelete, BatchActions: actions}
	metaMu.Unlock()
}

func (e *engine[T]) ctx(c *gin.Context) *Ctx {
	return &Ctx{Gin: c, DB: e.deps.DB.WithContext(c.Request.Context()), P: auth.FromGin(c)}
}

func (e *engine[T]) scoped(cx *Ctx) *gorm.DB {
	q := cx.DB.Model(new(T))
	if e.r.Scope != nil {
		q = e.r.Scope(cx, q)
	}
	return q
}

func (e *engine[T]) present(cx *Ctx, obj *T) any {
	if e.r.Present != nil {
		return e.r.Present(cx, obj)
	}
	return obj
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (e *engine[T]) list(c *gin.Context) error {
	cx := e.ctx(c)
	q := e.scoped(cx)
	if s := strings.TrimSpace(c.Query("q")); s != "" {
		var conds []string
		var args []any
		pat := "%" + escapeLike(strings.ToLower(s)) + "%"
		for _, fi := range e.fields {
			if fi.f.Search && !fi.secret {
				conds = append(conds, "lower("+quote(fi.column)+") LIKE ? ESCAPE '\\'")
				args = append(args, pat)
			}
		}
		switch {
		case e.idKind == reflect.String && strings.Contains(s, "_"): // looks like a prefixed string id
			conds = append(conds, "id = ?")
			args = append(args, s)
		case isIntKind(e.idKind):
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && (!isUintKind(e.idKind) || n >= 0) {
				conds = append(conds, "id = ?")
				args = append(args, n)
			}
		}
		if len(conds) > 0 {
			q = q.Where("("+strings.Join(conds, " OR ")+")", args...)
		}
	}
	for name, fi := range e.fields {
		if !fi.f.Filter {
			continue
		}
		v, ok := c.GetQuery(name)
		if !ok || v == "" {
			continue
		}
		col := quote(fi.column)
		switch fi.f.Type {
		case TBool:
			q = q.Where(col+" = ?", v == "true" || v == "1")
		case TInt, TBytes, TBps:
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return httpx.InvalidField(name, "must be an integer")
			}
			q = q.Where(col+" = ?", n)
		case TTags, TRefs:
			pat := "%" + escapeLike(strconv.Quote(v)) + "%"
			if cx.DB.Dialector.Name() == "postgres" {
				q = q.Where(col+"::text LIKE ? ESCAPE '\\'", pat)
			} else {
				q = q.Where(col+" LIKE ? ESCAPE '\\'", pat)
			}
		default:
			if v == "null" {
				q = q.Where(col + " IS NULL")
			} else if strings.Contains(v, ",") {
				q = q.Where(col+" IN ?", strings.Split(v, ","))
			} else {
				q = q.Where(col+" = ?", v)
			}
		}
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return err
	}
	order := e.r.DefaultSort
	if s := c.Query("sort"); s != "" {
		fi, ok := e.fields[s]
		if !ok || !fi.f.Sort {
			if s != "created_at" && s != "updated_at" {
				return httpx.InvalidField("sort", "field is not sortable")
			}
			order = s
		} else {
			order = quote(fi.column)
		}
		if strings.EqualFold(c.Query("order"), "asc") {
			order += " asc"
		} else {
			order += " desc"
		}
	}
	page, size := httpx.Page(c)
	var items []T
	if err := q.Order(order).Offset((page - 1) * size).Limit(size).Find(&items).Error; err != nil {
		return err
	}
	var out []any
	if e.r.PresentMany != nil {
		out = e.r.PresentMany(cx, items)
		if out == nil {
			out = []any{}
		}
	} else {
		out = make([]any, len(items))
		for i := range items {
			out[i] = e.present(cx, &items[i])
		}
	}
	httpx.List(c, out, httpx.Meta{Page: page, PageSize: size, Total: total})
	return nil
}

func quote(col string) string { return `"` + strings.ReplaceAll(col, `"`, ``) + `"` }

func (e *engine[T]) load(cx *Ctx, id string) (*T, error) {
	obj := new(T)
	var idArg any = id
	if isIntKind(e.idKind) {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || (isUintKind(e.idKind) && n < 0) {
			return nil, gorm.ErrRecordNotFound
		}
		idArg = n
	}
	if err := e.scoped(cx).Where("id = ?", idArg).Take(obj).Error; err != nil {
		return nil, err
	}
	return obj, nil
}

func (e *engine[T]) get(c *gin.Context) error {
	cx := e.ctx(c)
	obj, err := e.load(cx, c.Param("id"))
	if err != nil {
		return err
	}
	httpx.OK(c, e.present(cx, obj))
	return nil
}

// readPatch reads the body as an object and validates its keys.
func (e *engine[T]) readPatch(c *gin.Context, create bool) (map[string]json.RawMessage, error) {
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return nil, httpx.BadRequest("invalid JSON body")
	}
	return e.checkPatch(raw, create)
}

func (e *engine[T]) checkPatch(raw map[string]json.RawMessage, create bool) (map[string]json.RawMessage, error) {
	for k, v := range raw {
		fi, ok := e.fields[k]
		if !ok {
			if k == "id" || k == "created_at" || k == "updated_at" {
				delete(raw, k)
				continue
			}
			return nil, httpx.InvalidField(k, "unknown or non-writable field")
		}
		if fi.f.ReadOnly || (fi.f.Immutable && !create) {
			delete(raw, k)
			continue
		}
		if fi.secret && (bytes.Equal(v, []byte(`"`+secret.Masked+`"`))) {
			delete(raw, k) // unchanged secret
		}
	}
	return raw, nil
}

func (e *engine[T]) validateFields(obj *T, raw map[string]json.RawMessage, create bool) error {
	rv := reflect.ValueOf(obj).Elem()
	var errs []httpx.FieldError
	for name, fi := range e.fields {
		_, present := raw[name]
		fv, _ := fi.sf.ValueOf(context.Background(), rv)
		if fi.f.Required && (create || present) && isZero(fv) {
			errs = append(errs, httpx.FieldError{Field: name, Message: "is required"})
			continue
		}
		if !present && !create {
			continue
		}
		if len(fi.f.Enum) > 0 {
			if s, ok := fv.(string); ok && s != "" {
				found := false
				for _, opt := range fi.f.Enum {
					if opt == s {
						found = true
						break
					}
				}
				if !found {
					errs = append(errs, httpx.FieldError{Field: name, Message: "must be one of " + strings.Join(fi.f.Enum, ", ")})
				}
			}
		}
		if fi.f.Min != nil || fi.f.Max != nil {
			if n, ok := toInt64(fv); ok && (n != 0 || fi.f.Required) { // 0 means "auto / unset" for optional fields
				if fi.f.Min != nil && n < *fi.f.Min {
					errs = append(errs, httpx.FieldError{Field: name, Message: fmt.Sprintf("must be >= %d", *fi.f.Min)})
				}
				if fi.f.Max != nil && n > *fi.f.Max {
					errs = append(errs, httpx.FieldError{Field: name, Message: fmt.Sprintf("must be <= %d", *fi.f.Max)})
				}
			}
		}
	}
	if len(errs) > 0 {
		sort.Slice(errs, func(i, j int) bool { return errs[i].Field < errs[j].Field })
		return httpx.Invalid(errs...)
	}
	return nil
}

func isZero(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil() || (rv.Elem().Kind() == reflect.String && rv.Elem().Len() == 0)
	case reflect.String, reflect.Slice, reflect.Map:
		return rv.Len() == 0
	}
	return rv.IsZero()
}

func toInt64(v any) (int64, bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint()), true
	}
	return 0, false
}

func (e *engine[T]) create(c *gin.Context) error {
	cx := e.ctx(c)
	raw, err := e.readPatch(c, true)
	if err != nil {
		return err
	}
	obj, err := e.CreateFromPatch(cx, raw)
	if err != nil {
		return err
	}
	httpx.Created(c, e.present(cx, obj))
	return nil
}

// CreateFromPatch creates an object from a raw JSON object (shared by the
// create endpoint and domain services).
func (e *engine[T]) CreateFromPatch(cx *Ctx, raw map[string]json.RawMessage) (*T, error) {
	obj := new(T)
	if e.r.Defaults != nil {
		e.r.Defaults(cx, obj)
	}
	b, _ := json.Marshal(raw)
	if err := json.Unmarshal(b, obj); err != nil {
		return nil, httpx.BadRequest("invalid field value: " + err.Error())
	}
	setID(obj, "")
	if err := e.validateFields(obj, raw, true); err != nil {
		return nil, err
	}
	if e.r.Validate != nil {
		if err := e.r.Validate(cx, obj, nil); err != nil {
			return nil, err
		}
	}
	err := cx.DB.Transaction(func(tx *gorm.DB) error {
		if e.r.BeforeSave != nil {
			if err := e.r.BeforeSave(cx, tx, obj, nil); err != nil {
				return err
			}
		}
		// GORM omits zero values for columns with DB defaults on INSERT and back-fills
		// the defaults into obj; remember explicitly provided zeros and write them after.
		ctx := context.Background()
		rv := reflect.ValueOf(obj).Elem()
		// Booleans that are false after the hooks are always intentional (every
		// resource sets its true defaults in Defaults); other zero values only when
		// they were provided in the request.
		var zeroFields []*schema.Field
		for _, sf := range e.sch.Fields {
			if !sf.HasDefaultValue || sf.DBName == "" || sf.PrimaryKey {
				continue
			}
			_, zero := sf.ValueOf(ctx, rv)
			if !zero {
				continue
			}
			name := strings.Split(sf.StructField.Tag.Get("json"), ",")[0]
			_, provided := raw[name]
			if sf.FieldType.Kind() == reflect.Bool || provided {
				zeroFields = append(zeroFields, sf)
			}
		}
		if err := tx.Create(obj).Error; err != nil {
			return err
		}
		if len(zeroFields) > 0 {
			var cols []string
			for _, sf := range zeroFields {
				if err := sf.Set(ctx, rv, reflect.Zero(sf.FieldType).Interface()); err != nil {
					return err
				}
				cols = append(cols, sf.DBName)
			}
			if err := tx.Model(obj).Select(cols).Updates(obj).Error; err != nil {
				return err
			}
		}
		if e.r.AfterSave != nil {
			return e.r.AfterSave(cx, tx, obj, nil)
		}
		return nil
	})
	id := getID(obj)
	audit.Record(cx.Context(), cx.DB, audit.Entry{Action: e.r.Name + ".create", ResourceType: e.r.Name, ResourceID: id,
		Summary: e.summary(obj), After: obj, Err: err, RequestID: httpx.RequestID(cx.Gin)})
	if err != nil {
		return nil, err
	}
	e.publish("create", id, nil, obj)
	return obj, nil
}

func (e *engine[T]) summary(obj *T) string {
	if e.r.Summary != nil {
		return e.r.Summary(obj)
	}
	rv := reflect.ValueOf(obj).Elem()
	for _, n := range []string{"Name", "Username", "Title"} {
		if f := rv.FieldByName(n); f.IsValid() && f.Kind() == reflect.String {
			return f.String()
		}
	}
	return ""
}

func (e *engine[T]) publish(op, id string, before, after *T) {
	if e.deps.Bus == nil {
		return
	}
	var b, a any
	if before != nil {
		b = before
	}
	if after != nil {
		a = after
	}
	e.deps.Bus.Publish("resource."+e.r.Name, events.ResourceChange{Resource: e.r.Name, Op: op, ID: id, Before: b, After: a})
}

func getID(obj any) string {
	rv := reflect.ValueOf(obj).Elem()
	if f := rv.FieldByName("ID"); f.IsValid() {
		switch f.Kind() {
		case reflect.String:
			return f.String()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return strconv.FormatInt(f.Int(), 10)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return strconv.FormatUint(f.Uint(), 10)
		}
	}
	return ""
}

func setID(obj any, id string) {
	rv := reflect.ValueOf(obj).Elem()
	if f := rv.FieldByName("ID"); f.IsValid() && f.Kind() == reflect.String && f.CanSet() {
		f.SetString(id)
	}
}

func (e *engine[T]) update(c *gin.Context) error {
	cx := e.ctx(c)
	raw, err := e.readPatch(c, false)
	if err != nil {
		return err
	}
	obj, err := e.UpdateFromPatch(cx, c.Param("id"), raw)
	if err != nil {
		return err
	}
	httpx.OK(c, e.present(cx, obj))
	return nil
}

// UpdateFromPatch applies a partial update.
func (e *engine[T]) UpdateFromPatch(cx *Ctx, id string, raw map[string]json.RawMessage) (*T, error) {
	old, err := e.load(cx, id)
	if err != nil {
		return nil, err
	}
	cur, err := e.load(cx, id) // independent deep copy
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return cur, nil
	}
	b, _ := json.Marshal(raw)
	if err := json.Unmarshal(b, cur); err != nil {
		return nil, httpx.BadRequest("invalid field value: " + err.Error())
	}
	setID(cur, id)
	if err := e.validateFields(cur, raw, false); err != nil {
		return nil, err
	}
	if e.r.Validate != nil {
		if err := e.r.Validate(cx, cur, old); err != nil {
			return nil, err
		}
	}
	cols := []string{"updated_at"}
	seen := map[string]bool{"updated_at": true}
	for name := range raw {
		if c := e.fields[name].column; !seen[c] {
			seen[c] = true
			cols = append(cols, c)
		}
	}
	err = cx.DB.Transaction(func(tx *gorm.DB) error {
		if e.r.BeforeSave != nil {
			if err := e.r.BeforeSave(cx, tx, cur, old); err != nil {
				return err
			}
		}
		// Validate / BeforeSave hooks may derive or normalise fields beyond the
		// patched ones (versions, tags, generated keys): persist those too.
		for _, c := range e.changedColumns(old, cur) {
			if !seen[c] {
				seen[c] = true
				cols = append(cols, c)
			}
		}
		if err := tx.Model(cur).Select(cols).Updates(cur).Error; err != nil {
			return err
		}
		if e.r.AfterSave != nil {
			return e.r.AfterSave(cx, tx, cur, old)
		}
		return nil
	})
	audit.Record(cx.Context(), cx.DB, audit.Entry{Action: e.r.Name + ".update", ResourceType: e.r.Name, ResourceID: id,
		Summary: e.summary(cur), Before: old, After: cur, Err: err, RequestID: httpx.RequestID(cx.Gin)})
	if err != nil {
		return nil, err
	}
	e.publish("update", id, old, cur)
	return cur, nil
}

func (e *engine[T]) refs(c *gin.Context) error {
	cx := e.ctx(c)
	if _, err := e.load(cx, c.Param("id")); err != nil {
		return err
	}
	refs := []httpx.Reference{}
	if e.r.References != nil {
		r, err := e.r.References(cx.DB, c.Param("id"))
		if err != nil {
			return err
		}
		refs = append(refs, r...)
	}
	httpx.OK(c, refs)
	return nil
}

func (e *engine[T]) delete(c *gin.Context) error {
	cx := e.ctx(c)
	if err := e.DeleteByID(cx, c.Param("id")); err != nil {
		return err
	}
	httpx.NoContent(c)
	return nil
}

// DeleteByID deletes after reference checks.
func (e *engine[T]) DeleteByID(cx *Ctx, id string) error {
	obj, err := e.load(cx, id)
	if err != nil {
		return err
	}
	if e.r.References != nil {
		refs, err := e.r.References(cx.DB, id)
		if err != nil {
			return err
		}
		if len(refs) > 0 {
			return httpx.InUse("resource is referenced by other resources", refs)
		}
	}
	if e.r.PreDelete != nil {
		if err := e.r.PreDelete(cx, obj); err != nil {
			audit.Record(cx.Context(), cx.DB, audit.Entry{Action: e.r.Name + ".delete", ResourceType: e.r.Name, ResourceID: id,
				Summary: e.summary(obj), Before: obj, Err: err, RequestID: httpx.RequestID(cx.Gin)})
			return err
		}
	}
	err = cx.DB.Transaction(func(tx *gorm.DB) error {
		if e.r.BeforeDelete != nil {
			if err := e.r.BeforeDelete(cx, tx, obj); err != nil {
				return err
			}
		}
		return tx.Delete(obj).Error
	})
	audit.Record(cx.Context(), cx.DB, audit.Entry{Action: e.r.Name + ".delete", ResourceType: e.r.Name, ResourceID: id,
		Summary: e.summary(obj), Before: obj, Err: err, RequestID: httpx.RequestID(cx.Gin)})
	if err != nil {
		return err
	}
	e.publish("delete", id, obj, nil)
	return nil
}

type batchReq struct {
	Action  string          `json:"action"`
	IDs     []string        `json:"ids"`
	Payload json.RawMessage `json:"payload"`
}

type batchItem struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error any    `json:"error,omitempty"`
}

func (e *engine[T]) batch(c *gin.Context) error {
	cx := e.ctx(c)
	var req batchReq
	if err := httpx.Bind(c, &req); err != nil {
		return err
	}
	if len(req.IDs) == 0 || len(req.IDs) > 500 {
		return httpx.InvalidField("ids", "between 1 and 500 ids required")
	}
	if fn, ok := e.r.Batch[req.Action]; ok {
		res, err := fn(cx, req.IDs, req.Payload)
		if err != nil {
			return err
		}
		httpx.OK(c, res)
		return nil
	}
	results := make([]batchItem, 0, len(req.IDs))
	for _, id := range req.IDs {
		var err error
		switch req.Action {
		case "delete":
			if e.r.NoDelete {
				return httpx.BadRequest("delete is not allowed")
			}
			err = e.DeleteByID(cx, id)
		case "update":
			var raw map[string]json.RawMessage
			if err = json.Unmarshal(req.Payload, &raw); err != nil {
				return httpx.BadRequest("payload must be an object")
			}
			if raw, err = e.checkPatch(raw, false); err == nil {
				_, err = e.UpdateFromPatch(cx, id, raw)
			}
		default:
			return httpx.InvalidField("action", "unsupported batch action")
		}
		item := batchItem{ID: id, OK: err == nil}
		if err != nil {
			var he *httpx.Error
			if ok := asErr(err, &he); ok {
				item.Error = he
			} else {
				item.Error = map[string]string{"code": "internal", "message": "failed"}
			}
		}
		results = append(results, item)
	}
	httpx.OK(c, results)
	return nil
}

func asErr(err error, target **httpx.Error) bool {
	for err != nil {
		if he, ok := err.(*httpx.Error); ok {
			*target = he
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// Helpers for field declarations.

// I64 returns a pointer to n (for Min/Max).
func I64(n int64) *int64 { return &n }

// changedColumns lists the columns whose values differ between a and b.
func (e *engine[T]) changedColumns(a, b *T) []string {
	av, bv := reflect.ValueOf(a).Elem(), reflect.ValueOf(b).Elem()
	var out []string
	for _, f := range e.sch.Fields {
		if f.DBName == "" || f.PrimaryKey || f.DBName == "created_at" || f.DBName == "updated_at" {
			continue
		}
		x, _ := f.ValueOf(context.Background(), av)
		y, _ := f.ValueOf(context.Background(), bv)
		if !reflect.DeepEqual(x, y) {
			out = append(out, f.DBName)
		}
	}
	return out
}
