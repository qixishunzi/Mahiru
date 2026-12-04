package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mahiru/internal/deps"
	"mahiru/internal/settings"
	"mahiru/internal/telegram"
)

// Cloud backup targets besides S3 and WebDAV: Cloudflare R2 (S3 API with
// the account's endpoint), Google Drive (OAuth refresh token) and Telegram
// (the panel's bot sends the file to bound administrators).

// remoteStorages are the storage kinds that keep a copy off the panel.
var remoteStorages = map[string]bool{"s3": true, "r2": true, "webdav": true, "gdrive": true, "telegram": true}

var reR2Account = regexp.MustCompile(`^[0-9a-f]{32}$`)

// r2S3 is the S3 configuration of an R2 bucket.
func r2S3(cfg map[string]string) (map[string]string, error) {
	acct := strings.ToLower(strings.TrimSpace(cfg["account_id"]))
	if !reR2Account.MatchString(acct) {
		return nil, errors.New("account_id is the 32 character Cloudflare account ID")
	}
	return map[string]string{"endpoint": "https://" + acct + ".r2.cloudflarestorage.com", "region": "auto", "bucket": cfg["bucket"],
		"access_key": cfg["access_key"], "secret_key": cfg["secret_key"], "prefix": cfg["prefix"]}, nil
}

// targetOrder lists the remote targets in a stable order.
var targetOrder = []string{"s3", "r2", "webdav", "gdrive", "telegram"}

// targets are the remote copies a backup gets: the list, or the single
// storage of older settings.
func targets(b settings.Backup) []string {
	want := map[string]bool{}
	for _, t := range b.Targets {
		want[t] = true
	}
	if len(b.Targets) == 0 && remoteStorages[b.Storage] {
		want[b.Storage] = true
	}
	var out []string
	for _, t := range targetOrder {
		if want[t] {
			out = append(out, t)
		}
	}
	return out
}

// storageTargets are the targets a backup record was stored to.
func storageTargets(storage string) []string {
	var out []string
	for _, t := range strings.Split(storage, ",") {
		if remoteStorages[t] {
			out = append(out, t)
		}
	}
	return out
}

func remotePut(ctx context.Context, d *deps.Deps, b settings.Backup, name string, data []byte) error {
	return putTo(ctx, d, b, b.Storage, name, data)
}

func remoteDelete(ctx context.Context, b settings.Backup, name string) error {
	return deleteFrom(ctx, b, b.Storage, name)
}

func putTo(ctx context.Context, d *deps.Deps, b settings.Backup, target, name string, data []byte) error {
	switch target {
	case "s3":
		return putS3(ctx, b.S3, name, data)
	case "r2":
		c, err := r2S3(b.R2)
		if err != nil {
			return err
		}
		return putS3(ctx, c, name, data)
	case "webdav":
		return putWebDAV(ctx, b.WebDAV, name, data)
	case "gdrive":
		return gdrivePut(ctx, b.GDrive, name, data)
	case "telegram":
		return telegram.SendDocument(ctx, d, name, data, "Mahiru 备份 "+name)
	}
	return nil
}

func deleteFrom(ctx context.Context, b settings.Backup, target, name string) error {
	switch target {
	case "s3":
		return s3Do(ctx, b.S3, http.MethodDelete, name, nil)
	case "r2":
		c, err := r2S3(b.R2)
		if err != nil {
			return err
		}
		return s3Do(ctx, c, http.MethodDelete, name, nil)
	case "webdav":
		return webdavDo(ctx, b.WebDAV, http.MethodDelete, name, nil)
	case "gdrive":
		return gdriveDelete(ctx, b.GDrive, name)
	}
	return nil // Telegram: sent messages stay in the chat
}

// --- Google Drive ----------------------------------------------------------------

var (
	gdriveToken  = "https://oauth2.googleapis.com/token"
	gdriveAPI    = "https://www.googleapis.com/drive/v3"
	gdriveUpload = "https://www.googleapis.com/upload/drive/v3"
)

func gdriveAccess(ctx context.Context, cfg map[string]string) (string, error) {
	if cfg["client_id"] == "" || cfg["client_secret"] == "" || cfg["refresh_token"] == "" {
		return "", errors.New("client_id, client_secret and refresh_token are required")
	}
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {cfg["client_id"]}, "client_secret": {cfg["client_secret"]},
		"refresh_token": {cfg["refresh_token"]}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gdriveToken, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := gdriveJSON(req, &out); err != nil {
		return "", fmt.Errorf("token from Google: %w", err)
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("token from Google: %s %s", out.Error, out.Description)
	}
	return out.AccessToken, nil
}

func gdriveJSON(req *http.Request, out any) error {
	resp, err := remoteHTTP().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error any `json:"error"`
		}
		_ = json.Unmarshal(raw, &e) // the status is reported either way
		if s, ok := e.Error.(string); ok {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, s)
		}
		if m, ok := e.Error.(map[string]any); ok {
			return fmt.Errorf("HTTP %d: %v", resp.StatusCode, m["message"])
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func gdrivePut(ctx context.Context, cfg map[string]string, name string, data []byte) error {
	tok, err := gdriveAccess(ctx, cfg)
	if err != nil {
		return err
	}
	meta := map[string]any{"name": name}
	if f := strings.TrimSpace(cfg["folder_id"]); f != "" {
		meta["parents"] = []string{f}
	}
	mb, _ := json.Marshal(meta)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	pw, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/json; charset=UTF-8"}})
	_, _ = pw.Write(mb) // writes to memory
	fw, _ := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"application/octet-stream"}})
	_, _ = fw.Write(data) // writes to memory
	_ = mw.Close()        // writes to memory
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gdriveUpload+"/files?uploadType=multipart&supportsAllDrives=true", &body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())
	if err := gdriveJSON(req, nil); err != nil {
		return fmt.Errorf("upload to Google Drive: %w", err)
	}
	return nil
}

func gdriveDelete(ctx context.Context, cfg map[string]string, name string) error {
	tok, err := gdriveAccess(ctx, cfg)
	if err != nil {
		return err
	}
	q := "name = '" + strings.ReplaceAll(name, "'", "") + "' and trashed = false"
	if f := strings.TrimSpace(cfg["folder_id"]); f != "" {
		q += " and '" + strings.ReplaceAll(f, "'", "") + "' in parents"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gdriveAPI+"/files?supportsAllDrives=true&includeItemsFromAllDrives=true&fields=files(id)&q="+url.QueryEscape(q), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	var list struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	if err := gdriveJSON(req, &list); err != nil {
		return fmt.Errorf("search on Google Drive: %w", err)
	}
	for _, f := range list.Files {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, gdriveAPI+"/files/"+url.PathEscape(f.ID)+"?supportsAllDrives=true", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if err := gdriveJSON(req, nil); err != nil {
			return fmt.Errorf("delete on Google Drive: %w", err)
		}
	}
	return nil
}

// RemoteFile is a backup archive found on a remote target.
type RemoteFile struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// listable are the targets whose backups can be listed and downloaded
// (a bot cannot list a Telegram chat).
var listable = map[string]bool{"s3": true, "r2": true, "webdav": true, "gdrive": true}

// ListRemote lists the backup archives on a target, newest first.
func ListRemote(ctx context.Context, b settings.Backup, target string) ([]RemoteFile, error) {
	var files []RemoteFile
	var err error
	switch target {
	case "s3":
		files, err = s3List(ctx, b.S3)
	case "r2":
		var c map[string]string
		if c, err = r2S3(b.R2); err == nil {
			files, err = s3List(ctx, c)
		}
	case "webdav":
		files, err = webdavList(ctx, b.WebDAV)
	case "gdrive":
		files, err = gdriveList(ctx, b.GDrive)
	default:
		return nil, fmt.Errorf("backups on %s cannot be listed", target)
	}
	if err != nil {
		return nil, err
	}
	out := []RemoteFile{}
	for _, f := range files {
		if archiveName.MatchString(f.Name) {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Modified.Equal(out[j].Modified) {
			return out[i].Modified.After(out[j].Modified)
		}
		return out[i].Name > out[j].Name
	})
	return out, nil
}

// FetchRemote downloads one backup archive from a target.
func FetchRemote(ctx context.Context, b settings.Backup, target, name string) ([]byte, error) {
	if !archiveName.MatchString(name) || strings.ContainsAny(name, "/\\") {
		return nil, errors.New("not a backup file name")
	}
	switch target {
	case "s3":
		return s3Get(ctx, b.S3, name)
	case "r2":
		c, err := r2S3(b.R2)
		if err != nil {
			return nil, err
		}
		return s3Get(ctx, c, name)
	case "webdav":
		return webdavGet(ctx, b.WebDAV, name)
	case "gdrive":
		return gdriveGet(ctx, b.GDrive, name)
	}
	return nil, fmt.Errorf("backups on %s cannot be downloaded", target)
}

func gdriveFind(ctx context.Context, cfg map[string]string, tok, q, fields string, out any) error {
	if f := strings.TrimSpace(cfg["folder_id"]); f != "" {
		q += " and '" + strings.ReplaceAll(f, "'", "") + "' in parents"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gdriveAPI+"/files?supportsAllDrives=true&includeItemsFromAllDrives=true&pageSize=200&orderBy=modifiedTime%20desc&fields="+
		url.QueryEscape(fields)+"&q="+url.QueryEscape(q), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	return gdriveJSON(req, out)
}

func gdriveList(ctx context.Context, cfg map[string]string) ([]RemoteFile, error) {
	tok, err := gdriveAccess(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var list struct {
		Files []struct {
			Name     string    `json:"name"`
			Size     string    `json:"size"`
			Modified time.Time `json:"modifiedTime"`
		} `json:"files"`
	}
	if err := gdriveFind(ctx, cfg, tok, "name contains 'mahiru-' and trashed = false", "files(name,size,modifiedTime)", &list); err != nil {
		return nil, fmt.Errorf("list on Google Drive: %w", err)
	}
	var out []RemoteFile
	for _, f := range list.Files {
		n, _ := strconv.ParseInt(f.Size, 10, 64)
		out = append(out, RemoteFile{Name: f.Name, Size: n, Modified: f.Modified.UTC()})
	}
	return out, nil
}

func gdriveGet(ctx context.Context, cfg map[string]string, name string) ([]byte, error) {
	tok, err := gdriveAccess(ctx, cfg)
	if err != nil {
		return nil, err
	}
	var list struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	if err := gdriveFind(ctx, cfg, tok, "name = '"+strings.ReplaceAll(name, "'", "")+"' and trashed = false", "files(id)", &list); err != nil {
		return nil, fmt.Errorf("search on Google Drive: %w", err)
	}
	if len(list.Files) == 0 {
		return nil, errors.New("not found on Google Drive")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gdriveAPI+"/files/"+url.PathEscape(list.Files[0].ID)+"?alt=media&supportsAllDrives=true", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := remoteHTTP().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download from Google Drive: HTTP %d", resp.StatusCode)
	}
	return readBody(resp.Body)
}
