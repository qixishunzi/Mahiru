package desired

import (
	"encoding/json"
	"strings"
)

var bundleSecretKeys = map[string]bool{
	"password": true, "uuid": true, "private_key": true, "privatekey": true,
	"secret_key": true, "secretkey": true, "key_pem": true,
	"pre_shared_key": true, "preshared_key": true, "presharedkey": true,
	"credential": true, "pass": true, "obfs_password": true, "auth": true,
}

// Redact masks credentials inside a decoded bundle (including core configs)
// for display. Xray user/client "id" fields are masked only inside credential
// objects (e.g. inbound clients, legacy vnext/users, or outbound settings),
// leaving non-secret resource IDs intact.
func Redact(v any) any {
	return redact(v, "")
}

func redact(v any, parentKey string) any {
	switch t := v.(type) {
	case map[string]any:
		_, hasEmail := t["email"]
		isCredObj := hasEmail || parentKey == "settings" || parentKey == "users" || parentKey == "clients"
		out := make(map[string]any, len(t))
		for k, val := range t {
			lk := strings.ToLower(k)
			if bundleSecretKeys[lk] || (lk == "id" && isCredObj) {
				if s, ok := val.(string); ok && s != "" {
					out[k] = "******"
					continue
				}
			}
			if lk == "config" {
				if s, ok := val.(string); ok && strings.HasPrefix(strings.TrimSpace(s), "{") {
					var inner map[string]any
					if json.Unmarshal([]byte(s), &inner) == nil {
						if b, err := json.Marshal(redact(inner, lk)); err == nil {
							out[k] = string(b)
							continue
						}
					}
				}
			}
			out[k] = redact(val, lk)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = redact(e, parentKey)
		}
		return out
	}
	return v
}
