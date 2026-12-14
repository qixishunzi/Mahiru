package backup

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// S3 (and R2) and WebDAV requests: upload, delete, list and download.

// readBody reads at most MaxUpload bytes of a response.
func readBody(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxUpload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxUpload {
		return nil, errors.New("the file is too large")
	}
	return b, nil
}

// --- WebDAV ---------------------------------------------------------------------

func putWebDAV(ctx context.Context, cfg map[string]string, name string, data []byte) error {
	return webdavDo(ctx, cfg, http.MethodPut, name, data)
}

func webdavDo(ctx context.Context, cfg map[string]string, method, name string, data []byte) error {
	_, err := webdavRequest(ctx, cfg, method, name, data, nil)
	return err
}

func webdavRequest(ctx context.Context, cfg map[string]string, method, name string, data []byte, hdr map[string]string) ([]byte, error) {
	base := strings.TrimSuffix(cfg["url"], "/")
	if !strings.HasPrefix(base, "https://") && !strings.HasPrefix(base, "http://") {
		return nil, errors.New("webdav url must be http(s)")
	}
	target := base + "/"
	if name != "" {
		target += url.PathEscape(name)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if cfg["username"] != "" {
		req.SetBasicAuth(cfg["username"], cfg["password"])
	}
	resp, err := remoteHTTP().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return readBody(resp.Body)
}

func webdavList(ctx context.Context, cfg map[string]string) ([]RemoteFile, error) {
	body := []byte(`<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:getcontentlength/><d:getlastmodified/></d:prop></d:propfind>`)
	raw, err := webdavRequest(ctx, cfg, "PROPFIND", "", body, map[string]string{"Depth": "1", "Content-Type": "application/xml"})
	if err != nil {
		return nil, err
	}
	var ms struct {
		Responses []struct {
			Href     string `xml:"href"`
			Propstat []struct {
				Prop struct {
					Length   string `xml:"getcontentlength"`
					Modified string `xml:"getlastmodified"`
				} `xml:"prop"`
			} `xml:"propstat"`
		} `xml:"response"`
	}
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("WebDAV listing: %w", err)
	}
	var out []RemoteFile
	for _, r := range ms.Responses {
		href, err := url.PathUnescape(r.Href)
		if err != nil {
			href = r.Href
		}
		f := RemoteFile{Name: path.Base(strings.TrimSuffix(href, "/"))}
		for _, ps := range r.Propstat {
			if n, err := strconv.ParseInt(ps.Prop.Length, 10, 64); err == nil {
				f.Size = n
			}
			if t, err := http.ParseTime(ps.Prop.Modified); err == nil {
				f.Modified = t.UTC()
			}
		}
		out = append(out, f)
	}
	return out, nil
}

func webdavGet(ctx context.Context, cfg map[string]string, name string) ([]byte, error) {
	return webdavRequest(ctx, cfg, http.MethodGet, name, nil, nil)
}

// --- S3 ---------------------------------------------------------------------------

func hmacSHA256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// putS3 uploads with AWS Signature V4 (path-style; works with S3 compatible stores).
func putS3(ctx context.Context, cfg map[string]string, name string, data []byte) error {
	return s3Do(ctx, cfg, http.MethodPut, name, data)
}

// s3Do sends a signed object request.
func s3Do(ctx context.Context, cfg map[string]string, method, name string, data []byte) error {
	_, err := s3Request(ctx, cfg, method, s3Key(cfg, name), nil, data)
	return err
}

func s3Key(cfg map[string]string, name string) string {
	return strings.TrimPrefix(strings.TrimSuffix(cfg["prefix"], "/")+"/"+name, "/")
}

// s3URIEncode performs strict RFC 3986 / AWS SigV4 URI encoding:
// A-Z, a-z, 0-9, '-', '_', '.', '~' are left unencoded; '/' is left
// unencoded only when encodeSlash is false; every other byte is %XX uppercase.
func s3URIEncode(s string, encodeSlash bool) string {
	const hexUpper = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) + 16)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || ('0' <= c && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' || (c == '/' && !encodeSlash) {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexUpper[c>>4])
			b.WriteByte(hexUpper[c&0x0f])
		}
	}
	return b.String()
}

func s3CanonicalQuery(query url.Values) string {
	if len(query) == 0 {
		return ""
	}
	type kv struct{ k, v string }
	var pairs []kv
	for k, vals := range query {
		ek := s3URIEncode(k, true)
		if len(vals) == 0 {
			pairs = append(pairs, kv{ek, ""})
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, kv{ek, s3URIEncode(v, true)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].k != pairs[j].k {
			return pairs[i].k < pairs[j].k
		}
		return pairs[i].v < pairs[j].v
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = p.k + "=" + p.v
	}
	return strings.Join(parts, "&")
}

// s3Request sends a SigV4 signed, path-style request (key "" = the bucket).
func s3Request(ctx context.Context, cfg map[string]string, method, key string, query url.Values, data []byte) ([]byte, error) {
	endpoint := strings.TrimSuffix(strings.TrimSpace(cfg["endpoint"]), "/")
	bucket, region := cfg["bucket"], cfg["region"]
	if endpoint == "" || bucket == "" || cfg["access_key"] == "" || cfg["secret_key"] == "" {
		return nil, errors.New("endpoint, bucket, access_key and secret_key are required")
	}
	if region == "" {
		region = "us-east-1"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("invalid endpoint")
	}
	basePath := strings.TrimSuffix(u.Path, "/")
	p := basePath + "/" + strings.TrimPrefix(bucket, "/")
	if key != "" {
		p += "/" + strings.TrimPrefix(key, "/")
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	qs := s3CanonicalQuery(query)
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	date := now.Format("20060102")
	sum := sha256.Sum256(data)
	payloadHash := hex.EncodeToString(sum[:])
	escaped := s3URIEncode(p, false)
	canonical := strings.Join([]string{method, escaped, qs,
		"host:" + u.Host, "x-amz-content-sha256:" + payloadHash, "x-amz-date:" + amzDate, "",
		"host;x-amz-content-sha256;x-amz-date", payloadHash}, "\n")
	cs := sha256.Sum256([]byte(canonical))
	scope := date + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(cs[:])
	k := hmacSHA256([]byte("AWS4"+cfg["secret_key"]), date)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, toSign))
	target := u.Scheme + "://" + u.Host + escaped
	if qs != "" {
		target += "?" + qs
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s", cfg["access_key"], scope, sig))
	resp, err := remoteHTTP().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, b)
	}
	return readBody(resp.Body)
}

func s3List(ctx context.Context, cfg map[string]string) ([]RemoteFile, error) {
	prefix := strings.TrimPrefix(strings.TrimSuffix(cfg["prefix"], "/")+"/", "/")
	var out []RemoteFile
	token := ""
	for page := 0; page < 20; page++ {
		q := url.Values{"list-type": {"2"}}
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		raw, err := s3Request(ctx, cfg, http.MethodGet, "", q, nil)
		if err != nil {
			return nil, err
		}
		var res struct {
			Contents []struct {
				Key          string `xml:"Key"`
				Size         int64  `xml:"Size"`
				LastModified string `xml:"LastModified"`
			} `xml:"Contents"`
			Truncated bool   `xml:"IsTruncated"`
			Next      string `xml:"NextContinuationToken"`
		}
		if err := xml.Unmarshal(raw, &res); err != nil {
			return nil, fmt.Errorf("S3 listing: %w", err)
		}
		for _, c := range res.Contents {
			f := RemoteFile{Name: path.Base(c.Key), Size: c.Size}
			if t, err := time.Parse(time.RFC3339, c.LastModified); err == nil {
				f.Modified = t.UTC()
			}
			if strings.TrimPrefix(c.Key, prefix) == f.Name { // not in a sub-folder
				out = append(out, f)
			}
		}
		if !res.Truncated || res.Next == "" {
			break
		}
		token = res.Next
	}
	return out, nil
}

func s3Get(ctx context.Context, cfg map[string]string, name string) ([]byte, error) {
	return s3Request(ctx, cfg, http.MethodGet, s3Key(cfg, name), nil, nil)
}
