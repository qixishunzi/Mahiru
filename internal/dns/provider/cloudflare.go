package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Cloudflare API v4 (https://developers.cloudflare.com/api/).
// Auth: "Authorization: Bearer <api token>". Every response is wrapped in
// {"success":bool,"errors":[{"code","message"}],"result":...,"result_info":{...}}.

const cloudflareDefaultBase = "https://api.cloudflare.com/client/v4"

const (
	cfZonesPerPage   = 50
	cfRecordsPerPage = 100
)

type cloudflare struct {
	base
	api   string
	token string
}

func newCloudflare(creds map[string]string, opt Options) (Provider, error) {
	api := cloudflareDefaultBase
	if opt.BaseURL != "" {
		api = strings.TrimRight(opt.BaseURL, "/")
	}
	tok := creds["api_token"]
	return &cloudflare{base: newBase(KindCloudflare, opt, tok), api: api, token: tok}, nil
}

type cfMessage struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cfResultInfo struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	TotalPages int `json:"total_pages"`
	Count      int `json:"count"`
	TotalCount int `json:"total_count"`
}

type cfResponse struct {
	Success    bool            `json:"success"`
	Errors     []cfMessage     `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo *cfResultInfo   `json:"result_info"`
}

type cfZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type cfRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied *bool  `json:"proxied,omitempty"`
}

func (c *cloudflare) call(ctx context.Context, method, path string, q url.Values, in, out any) (*cfResultInfo, error) {
	u := c.api + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, fmt.Errorf("cloudflare: building request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	status, data, err := c.roundTrip(req)
	if err != nil {
		return nil, err
	}
	var env cfResponse
	if err := json.Unmarshal(data, &env); err != nil {
		if status < 200 || status > 299 {
			return nil, c.apiError(status, "", c.bodySnippet(data))
		}
		return nil, c.decodeError(err)
	}
	if !env.Success || status < 200 || status > 299 {
		code, msgs := "", make([]string, 0, len(env.Errors))
		for i, e := range env.Errors {
			if i == 0 && e.Code != 0 {
				code = strconv.Itoa(e.Code)
			}
			msgs = append(msgs, e.Message)
		}
		msg := strings.Join(msgs, "; ")
		if msg == "" {
			msg = http.StatusText(status)
		}
		return nil, c.apiError(status, code, msg)
	}
	if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return nil, c.decodeError(err)
		}
	}
	return env.ResultInfo, nil
}

// Verify lists one page of zones: this proves the token is valid and has
// Zone:Read, which every other operation needs. (/user/tokens/verify is not
// used because it rejects account-owned tokens.)
func (c *cloudflare) Verify(ctx context.Context) error {
	_, err := c.call(ctx, http.MethodGet, "/zones", url.Values{"per_page": {"5"}}, nil, nil)
	return err
}

func (c *cloudflare) ListZones(ctx context.Context) ([]Zone, error) {
	var zones []Zone
	for page := 1; page <= maxPages; page++ {
		q := url.Values{"page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(cfZonesPerPage)}}
		var batch []cfZone
		info, err := c.call(ctx, http.MethodGet, "/zones", q, nil, &batch)
		if err != nil {
			return nil, err
		}
		for _, z := range batch {
			zones = append(zones, Zone{ID: z.ID, Name: strings.ToLower(strings.TrimSuffix(z.Name, "."))})
		}
		if len(batch) == 0 || info == nil || page >= info.TotalPages {
			break
		}
	}
	return zones, nil
}

func (c *cloudflare) FindZone(ctx context.Context, fqdn string) (Zone, error) {
	return findZone(ctx, c, fqdn)
}

func (c *cloudflare) recordsPath(z Zone) string {
	return "/zones/" + url.PathEscape(z.ID) + "/dns_records"
}

func (c *cloudflare) toRecord(r cfRecord) Record {
	typ := strings.ToUpper(r.Type)
	return Record{
		ID:      r.ID,
		Name:    strings.ToLower(strings.TrimSuffix(r.Name, ".")),
		Type:    typ,
		Content: readContent(typ, r.Content),
		TTL:     r.TTL,
		Proxied: r.Proxied != nil && *r.Proxied,
	}
}

func (c *cloudflare) ListRecords(ctx context.Context, z Zone, name, typ string) ([]Record, error) {
	_, fname, ftyp, err := normalizeFilter(z, name, typ)
	if err != nil {
		return nil, err
	}
	var out []Record
	for page := 1; page <= maxPages; page++ {
		q := url.Values{"page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(cfRecordsPerPage)}}
		if fname != "" {
			q.Set("name", fname)
		}
		if ftyp != "" {
			q.Set("type", ftyp)
		}
		var batch []cfRecord
		info, err := c.call(ctx, http.MethodGet, c.recordsPath(z), q, nil, &batch)
		if err != nil {
			return nil, err
		}
		for _, r := range batch {
			if rec := c.toRecord(r); keepRecord(rec, fname, ftyp) {
				out = append(out, rec)
			}
		}
		if len(batch) == 0 || info == nil || page >= info.TotalPages {
			break
		}
	}
	return out, nil
}

func (c *cloudflare) payload(z Zone, r Record) (cfRecord, error) {
	r, err := normalizeRecord(z, r)
	if err != nil {
		return cfRecord{}, err
	}
	p := cfRecord{Type: r.Type, Name: r.Name, Content: r.Content, TTL: r.TTL}
	if r.Type == "TXT" {
		if r.Proxied {
			return cfRecord{}, fmt.Errorf("%w: TXT records cannot be proxied", ErrInvalidRecord)
		}
	} else {
		proxied := r.Proxied
		p.Proxied = &proxied
	}
	if p.TTL == 0 || r.Proxied {
		p.TTL = 1 // automatic; proxied records always use automatic TTL
	}
	return p, nil
}

func (c *cloudflare) CreateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	p, err := c.payload(z, r)
	if err != nil {
		return Record{}, err
	}
	var res cfRecord
	if _, err := c.call(ctx, http.MethodPost, c.recordsPath(z), nil, p, &res); err != nil {
		return Record{}, err
	}
	return c.toRecord(res), nil
}

func (c *cloudflare) UpdateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	if err := requireID(r.ID); err != nil {
		return Record{}, err
	}
	p, err := c.payload(z, r)
	if err != nil {
		return Record{}, err
	}
	var res cfRecord
	if _, err := c.call(ctx, http.MethodPut, c.recordsPath(z)+"/"+url.PathEscape(r.ID), nil, p, &res); err != nil {
		return Record{}, err
	}
	return c.toRecord(res), nil
}

func (c *cloudflare) DeleteRecord(ctx context.Context, z Zone, id string) error {
	if err := requireID(id); err != nil {
		return err
	}
	_, err := c.call(ctx, http.MethodDelete, c.recordsPath(z)+"/"+url.PathEscape(id), nil, nil, nil)
	return err
}
