package backup

import (
	"strings"
	"testing"

	"mahiru/internal/settings"
)

func TestMergeMaskedRequiresSameDestination(t *testing.T) {
	old := settings.Backup{Passphrase: "old-passphrase",
		S3:     map[string]string{"endpoint": "https://s3.example.com", "bucket": "b", "access_key": "AK", "secret_key": "SK"},
		WebDAV: map[string]string{"url": "https://dav.example.com/b", "username": "u", "password": "dav-pass"}}

	in := settings.Backup{Passphrase: "******",
		S3:     map[string]string{"endpoint": "https://s3.example.com/", "bucket": "b2", "access_key": "AK", "secret_key": "******"},
		WebDAV: map[string]string{"url": "https://dav.example.com/b", "username": "u2", "password": "******"}}
	if err := mergeMasked(&in, old); err != nil {
		t.Fatal(err)
	}
	if in.Passphrase != "old-passphrase" || in.S3["secret_key"] != "SK" || in.WebDAV["password"] != "dav-pass" {
		t.Fatalf("secrets not restored: %+v", in)
	}

	for name, in := range map[string]settings.Backup{
		"s3 endpoint changed": {S3: map[string]string{"endpoint": "https://evil.example", "access_key": "AK", "secret_key": "******"}},
		"webdav url changed":  {WebDAV: map[string]string{"url": "https://evil.example/dav", "username": "u", "password": "******"}},
		"webdav url removed":  {WebDAV: map[string]string{"password": "******"}},
	} {
		if err := mergeMasked(&in, old); err == nil {
			t.Errorf("%s: masked secret reused: %+v", name, in)
		}
	}

	// re-entered secrets are fine with a new destination
	in = settings.Backup{WebDAV: map[string]string{"url": "https://dav2.example.com", "username": "u", "password": "new"}}
	if err := mergeMasked(&in, old); err != nil || in.WebDAV["password"] != "new" {
		t.Fatalf("err = %v, cfg = %+v", err, in)
	}
}

func TestSplitPGPassword(t *testing.T) {
	for _, tc := range []struct {
		dsn, rest, pass string
	}{
		{"postgres://mahiru:s3cr%40t@db.internal:5432/mahiru?sslmode=require", "postgres://mahiru@db.internal:5432/mahiru?sslmode=require", "s3cr@t"},
		{"postgresql://u@h/db?password=pw&sslmode=disable", "postgresql://u@h/db?sslmode=disable", "pw"},
		{"postgres://u@h/db", "postgres://u@h/db", ""},
		{"host=db user=mahiru password=pa\\ ss dbname=mahiru", "host='db' user='mahiru' dbname='mahiru'", "pa ss"},
		{"host = db password = 'it''s' dbname=x", "", ""}, // '' is not libpq quoting: unparsable
		{"host=db password='a \\'b\\' c' sslmode=disable", "host='db' sslmode='disable'", "a 'b' c"},
	} {
		rest, pass := splitPGPassword(tc.dsn)
		if tc.rest == "" { // unparsable: unchanged, no password extracted
			if rest != tc.dsn || pass != "" {
				t.Errorf("splitPGPassword(%q) = %q, %q", tc.dsn, rest, pass)
			}
			continue
		}
		if rest != tc.rest || pass != tc.pass {
			t.Errorf("splitPGPassword(%q) = %q, %q; want %q, %q", tc.dsn, rest, pass, tc.rest, tc.pass)
		}
		if tc.pass != "" && strings.Contains(rest, tc.pass) {
			t.Errorf("password left in %q", rest)
		}
	}
}
