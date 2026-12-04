package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSendDocument(t *testing.T) {
	var got struct{ chat, name, data, path string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.chat = r.FormValue("chat_id")
		f, h, err := r.FormFile("document")
		if err == nil {
			b, _ := io.ReadAll(f)
			got.name, got.data = h.Filename, string(b)
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	old := apiBase
	apiBase = srv.URL
	defer func() { apiBase = old }()
	if err := sendDocument(context.Background(), srv.Client(), "TOKEN", 42, "b.tar.gz", []byte("DATA"), "c"); err != nil {
		t.Fatal(err)
	}
	if got.path != "/botTOKEN/sendDocument" || got.chat != "42" || got.name != "b.tar.gz" || got.data != "DATA" {
		t.Fatalf("request: %+v", got)
	}
}
