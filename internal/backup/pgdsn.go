package backup

import (
	"net/url"
	"strings"
)

// splitPGPassword removes the password from a PostgreSQL connection string
// (URL or key=value form) and returns it separately, for PGPASSWORD. A
// string that cannot be parsed is returned unchanged with no password.
func splitPGPassword(dsn string) (rest, password string) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return dsn, ""
		}
		if u.User != nil {
			if p, ok := u.User.Password(); ok {
				password = p
				u.User = url.User(u.User.Username())
			}
		}
		q := u.Query()
		if p := q.Get("password"); p != "" || q.Has("password") {
			if password == "" {
				password = p
			}
			q.Del("password")
			u.RawQuery = q.Encode()
		}
		return u.String(), password
	}
	pairs, ok := parseConninfo(dsn)
	if !ok {
		return dsn, ""
	}
	var b strings.Builder
	for _, kv := range pairs {
		if kv[0] == "password" {
			password = kv[1]
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(kv[0])
		b.WriteString("='")
		b.WriteString(strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(kv[1]))
		b.WriteByte('\'')
	}
	return b.String(), password
}

// parseConninfo parses libpq "key=value key2='quoted value'" strings.
func parseConninfo(s string) ([][2]string, bool) {
	var out [][2]string
	i, n := 0, len(s)
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
	for {
		for i < n && isSpace(s[i]) {
			i++
		}
		if i >= n {
			return out, true
		}
		start := i
		for i < n && s[i] != '=' && !isSpace(s[i]) {
			i++
		}
		key := s[start:i]
		for i < n && isSpace(s[i]) {
			i++
		}
		if key == "" || i >= n || s[i] != '=' {
			return nil, false
		}
		i++
		for i < n && isSpace(s[i]) {
			i++
		}
		var val strings.Builder
		if i < n && s[i] == '\'' {
			i++
			closed := false
			for i < n {
				c := s[i]
				if c == '\\' && i+1 < n {
					val.WriteByte(s[i+1])
					i += 2
					continue
				}
				i++
				if c == '\'' {
					closed = true
					break
				}
				val.WriteByte(c)
			}
			if !closed {
				return nil, false
			}
		} else {
			for i < n && !isSpace(s[i]) {
				if s[i] == '\\' && i+1 < n {
					i++
				}
				val.WriteByte(s[i])
				i++
			}
		}
		out = append(out, [2]string{key, val.String()})
	}
}
