package desired

import "strings"

var bundleSecretKeys = map[string]bool{
	"password": true, "uuid": true, "private_key": true, "privatekey": true, "secretkey": true, "key_pem": true,
	"pre_shared_key": true, "presharedkey": true, "credential": true, "pass": true, "obfs_password": true,
}

// Redact masks credentials inside a decoded bundle (including core configs)
// for display. Xray client "id" fields are masked when the object also has an
// "email" (user identity), as they are user UUIDs.
func Redact(v any) any {
	switch t := v.(type) {
	case map[string]any:
		_, hasEmail := t["email"]
		out := make(map[string]any, len(t))
		for k, val := range t {
			lk := strings.ToLower(k)
			if bundleSecretKeys[lk] || (lk == "id" && hasEmail) {
				if s, ok := val.(string); ok && s != "" {
					out[k] = "******"
					continue
				}
			}
			out[k] = Redact(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = Redact(e)
		}
		return out
	}
	return v
}
