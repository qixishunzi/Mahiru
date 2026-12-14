package panel

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"mahiru/internal/config"
	"mahiru/internal/model"
)

func TestSetupRaceAndPostSetupRestoreRejected(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Database.Driver = "sqlite"
	cfg.Database.DSN = filepath.Join(dir, "mahiru.db")

	app, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := app.DB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	rawTok, err := os.ReadFile(SetupTokenPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	tok := string(bytes.TrimSpace(rawTok))

	// 1. Concurrent POST /api/v1/setup requests: exactly ONE succeeds (201), others get 403.
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			body, _ := json.Marshal(map[string]any{
				"token":          tok,
				"site_name":      "Mahiru",
				"public_url":     "https://panel.example.com",
				"admin_username": "admin",
				"admin_password": "Admin-Password-123",
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/setup", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			app.Engine.ServeHTTP(w, req)
			codes[idx] = w.Code
		}(i)
	}
	wg.Wait()

	ok201, err403 := 0, 0
	for _, code := range codes {
		switch code {
		case 201:
			ok201++
		case 403:
			err403++
		default:
			t.Fatalf("unexpected setup status code %d in %v", code, codes)
		}
	}
	if ok201 != 1 || err403 != 3 {
		t.Fatalf("concurrent setup statuses = %v, want one 201 and three 403", codes)
	}
	var adminCount int64
	app.DB.Model(&model.Admin{}).Count(&adminCount)
	if adminCount != 1 {
		t.Fatalf("admin count = %d, want 1", adminCount)
	}

	// 2. Restore endpoints must reject with 403 once initialised, even if token file were recreated.
	_ = os.WriteFile(SetupTokenPath(dir), []byte(tok+"\n"), 0o600)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("token", tok)
	fw, _ := mw.CreateFormFile("file", "backup.tar.gz")
	_, _ = fw.Write([]byte("not-a-backup"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/setup/restore", &mp)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	app.Engine.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("restore after setup returned %d, want 403", w.Code)
	}
}
