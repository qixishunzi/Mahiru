package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mahiru/internal/httpx"
	"mahiru/internal/model"
	"mahiru/internal/settings"
)

func TestListAndFetchRemote(t *testing.T) {
	src := openPanel(t, t.TempDir())
	rec, err := src.m.Run(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	archive, _ := os.ReadFile(rec.Path)
	const name = "mahiru-20261201T000000Z.tar.gz"

	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "PROPFIND" && r.Header.Get("Depth") == "1":
			w.WriteHeader(207)
			_, _ = io.WriteString(w, `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">
<D:response><D:href>/dav/bk/</D:href><D:propstat><D:prop/></D:propstat></D:response>
<D:response><D:href>/dav/bk/`+name+`</D:href><D:propstat><D:prop><D:getcontentlength>`+itoa(len(archive))+`</D:getcontentlength><D:getlastmodified>Tue, 01 Dec 2026 00:00:00 GMT</D:getlastmodified></D:prop></D:propstat></D:response>
<D:response><D:href>/dav/bk/notes.txt</D:href><D:propstat><D:prop><D:getcontentlength>3</D:getcontentlength></D:prop></D:propstat></D:response>
</D:multistatus>`)
		case r.Method == http.MethodGet && r.URL.Path == "/dav/bk/"+name:
			_, _ = w.Write(archive)
		default:
			w.WriteHeader(404)
		}
	}))
	defer dav.Close()
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=ak/") {
			w.WriteHeader(403)
			return
		}
		switch {
		case r.URL.Path == "/bkt" && r.URL.Query().Get("list-type") == "2" && r.URL.Query().Get("prefix") == "mh/":
			_, _ = io.WriteString(w, `<ListBucketResult><Contents><Key>mh/`+name+`</Key><Size>9</Size><LastModified>2026-12-01T00:00:00.000Z</LastModified></Contents><Contents><Key>mh/sub/`+name+`</Key></Contents><IsTruncated>false</IsTruncated></ListBucketResult>`)
		case r.URL.Path == "/bkt/mh/"+name:
			_, _ = w.Write(archive)
		default:
			w.WriteHeader(404)
		}
	}))
	defer s3.Close()

	b := settings.Backup{WebDAV: map[string]string{"url": dav.URL + "/dav/bk"},
		S3: map[string]string{"endpoint": s3.URL, "bucket": "bkt", "access_key": "ak", "secret_key": "sk", "prefix": "mh"}}
	for _, target := range []string{"webdav", "s3"} {
		files, err := ListRemote(context.Background(), b, target)
		if err != nil {
			t.Fatalf("%s list: %v", target, err)
		}
		if len(files) != 1 || files[0].Name != name || files[0].Modified.IsZero() {
			t.Fatalf("%s files: %+v", target, files)
		}
		data, err := FetchRemote(context.Background(), b, target, name)
		if err != nil || !bytes.Equal(data, archive) {
			t.Fatalf("%s fetch: %v", target, err)
		}
	}
	if _, err := FetchRemote(context.Background(), b, "webdav", "../secret.key"); err == nil {
		t.Fatal("a path was fetched")
	}

	// 从云端导入: the configured target's backup lands in the list
	p := openPanel(t, t.TempDir())
	b.Storage, b.Targets, b.Keep = "webdav", []string{"webdav"}, 7
	if err := p.m.saveCfg(b); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/remote", httpx.Handler(p.m.remoteList))
	r.POST("/import", httpx.Handler(p.m.remoteImport))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/remote", nil))
	if !strings.Contains(w.Body.String(), name) {
		t.Fatalf("remote list: %s", w.Body.String())
	}
	for i := 0; i < 2; i++ { // the second import finds the first
		req := httptest.NewRequest(http.MethodPost, "/import", strings.NewReader(`{"target":"webdav","name":"`+name+`"}`))
		req.Header.Set("Content-Type", "application/json")
		w = httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 201 && w.Code != 200 {
			t.Fatalf("import: %d %s", w.Code, w.Body.String())
		}
	}
	var recs []model.BackupRecord
	p.db.Find(&recs)
	if len(recs) != 1 || recs[0].Storage != "local,webdav" || recs[0].Size != int64(len(archive)) {
		b, _ := json.Marshal(recs)
		t.Fatalf("imported: %s", b)
	}
	req := httptest.NewRequest(http.MethodPost, "/import", strings.NewReader(`{"target":"s3","name":"`+name+`"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("import from a target that is not configured: %d", w.Code)
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
