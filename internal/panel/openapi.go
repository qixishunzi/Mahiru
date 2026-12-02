package panel

import (
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"mahiru/internal/crud"
	"mahiru/internal/version"
)

func fieldSchema(f crud.Field) map[string]any {
	s := map[string]any{}
	switch f.Type {
	case crud.TInt, crud.TBytes, crud.TBps:
		s["type"] = "integer"
	case crud.TFloat:
		s["type"] = "number"
	case crud.TBool:
		s["type"] = "boolean"
	case crud.TTags, crud.TRefs, crud.TCIDRList:
		s["type"] = "array"
		s["items"] = map[string]any{"type": "string"}
	case crud.TJSON:
		s["type"] = "object"
	case crud.TTime:
		s["type"] = "string"
		s["format"] = "date-time"
	default:
		s["type"] = "string"
	}
	if len(f.Enum) > 0 {
		s["enum"] = f.Enum
	}
	if f.ReadOnly {
		s["readOnly"] = true
	}
	if f.Type == crud.TSecret {
		s["writeOnly"] = true
	}
	if f.Min != nil {
		s["minimum"] = *f.Min
	}
	if f.Max != nil {
		s["maximum"] = *f.Max
	}
	return s
}

// openAPI builds an OpenAPI 3.1 document from the registered routes and the
// resource metadata.
func (a *App) openAPI() map[string]any {
	schemas := map[string]any{
		"Error": map[string]any{"type": "object", "properties": map[string]any{"error": map[string]any{"type": "object", "properties": map[string]any{
			"code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"}, "details": map[string]any{"type": "array"}}}}},
	}
	resourceOf := map[string]string{}
	for _, m := range crud.Metas() {
		props := map[string]any{"id": map[string]any{"type": "string", "readOnly": true},
			"created_at": map[string]any{"type": "string", "format": "date-time", "readOnly": true},
			"updated_at": map[string]any{"type": "string", "format": "date-time", "readOnly": true}}
		var req []string
		for _, f := range m.Fields {
			props[f.Name] = fieldSchema(f)
			if f.Required {
				req = append(req, f.Name)
			}
		}
		name := schemaName(m.Name)
		sc := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			sc["required"] = req
		}
		schemas[name] = sc
		resourceOf["/api/v1/admin/"+m.Name] = name
	}
	paths := map[string]any{}
	routes := a.Engine.Routes()
	sort.Slice(routes, func(i, j int) bool { return routes[i].Path < routes[j].Path })
	for _, r := range routes {
		p := r.Path
		if !strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, a.Cfg.Subscription.PathPrefix) && p != "/healthz" && p != "/readyz" {
			continue
		}
		oaPath, params := convertPath(p)
		item, _ := paths[oaPath].(map[string]any)
		if item == nil {
			item = map[string]any{}
			paths[oaPath] = item
		}
		tag := tagOf(p)
		op := map[string]any{"tags": []string{tag}, "operationId": strings.ToLower(r.Method) + strings.NewReplacer("/", "_", ":", "", "-", "_").Replace(p),
			"responses": map[string]any{
				"200":     map[string]any{"description": "OK"},
				"default": map[string]any{"description": "Error", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}},
			}}
		if len(params) > 0 {
			var ps []any
			for _, n := range params {
				ps = append(ps, map[string]any{"name": n, "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
			op["parameters"] = ps
		}
		base := strings.TrimSuffix(strings.TrimSuffix(p, "/:id"), "/batch")
		if sc, ok := resourceOf[base]; ok {
			ref := map[string]any{"$ref": "#/components/schemas/" + sc}
			switch r.Method {
			case "GET":
				if strings.HasSuffix(p, "/:id") {
					op["responses"].(map[string]any)["200"] = map[string]any{"description": "OK", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{"data": ref}}}}}
				} else if p == base {
					op["parameters"] = []any{
						map[string]any{"name": "page", "in": "query", "schema": map[string]any{"type": "integer"}},
						map[string]any{"name": "page_size", "in": "query", "schema": map[string]any{"type": "integer", "maximum": 200}},
						map[string]any{"name": "q", "in": "query", "schema": map[string]any{"type": "string"}},
						map[string]any{"name": "sort", "in": "query", "schema": map[string]any{"type": "string"}},
						map[string]any{"name": "order", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"asc", "desc"}}},
					}
					op["responses"].(map[string]any)["200"] = map[string]any{"description": "OK", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{
						"data": map[string]any{"type": "array", "items": ref}, "meta": map[string]any{"type": "object"}}}}}}
				}
			case "POST", "PATCH":
				if p == base || strings.HasSuffix(p, "/:id") {
					op["requestBody"] = map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": ref}}}
				}
			}
		}
		if strings.HasPrefix(p, "/api/v1/admin") {
			op["security"] = []any{map[string]any{"adminSession": []string{}, "csrf": []string{}}, map[string]any{"apiToken": []string{}}}
		} else if strings.HasPrefix(p, "/api/v1/user") && !strings.HasPrefix(p, "/api/v1/user/auth") {
			op["security"] = []any{map[string]any{"userSession": []string{}, "csrf": []string{}}}
		} else if strings.HasPrefix(p, "/api/agent") && !strings.HasSuffix(p, "/register") && !strings.Contains(p, "/download/") {
			op["security"] = []any{map[string]any{"agentCredential": []string{}}}
		}
		item[strings.ToLower(r.Method)] = op
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": "Mahiru API", "version": version.Version, "description": "See docs/API.md for conventions."},
		"paths":   paths,
		"components": map[string]any{
			"schemas": schemas,
			"securitySchemes": map[string]any{
				"adminSession":    map[string]any{"type": "apiKey", "in": "cookie", "name": "mahiru_admin"},
				"userSession":     map[string]any{"type": "apiKey", "in": "cookie", "name": "mahiru_user"},
				"csrf":            map[string]any{"type": "apiKey", "in": "header", "name": "X-CSRF-Token"},
				"apiToken":        map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "mht_*"},
				"agentCredential": map[string]any{"type": "apiKey", "in": "header", "name": "Authorization", "description": "Mahiru-Agent <server_id>:<credential>"},
			},
		},
	}
}

func schemaName(res string) string {
	parts := strings.Split(res, "-")
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "")
}

func convertPath(p string) (string, []string) {
	segs := strings.Split(p, "/")
	var params []string
	for i, s := range segs {
		if strings.HasPrefix(s, ":") || strings.HasPrefix(s, "*") {
			params = append(params, s[1:])
			segs[i] = "{" + s[1:] + "}"
		}
	}
	return strings.Join(segs, "/"), params
}

func tagOf(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case strings.HasPrefix(p, "/api/v1/admin/") && len(segs) > 3:
		return segs[3]
	case strings.HasPrefix(p, "/api/v1/user"):
		return "user-center"
	case strings.HasPrefix(p, "/api/agent"):
		return "agent"
	case strings.HasPrefix(p, "/api/v1/"):
		return "public"
	}
	return "system"
}

func (a *App) mountOpenAPI() {
	var cached map[string]any
	a.Engine.GET("/api/openapi.json", func(c *gin.Context) {
		if cached == nil {
			cached = a.openAPI()
		}
		c.JSON(200, cached)
	})
}
