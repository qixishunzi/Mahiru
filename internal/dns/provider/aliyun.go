package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Alibaba Cloud DNS (Alidns) RPC API, version 2015-01-09, signature v1.0
// (HMAC-SHA1). https://help.aliyun.com/document_detail/29747.html
//
// Signing:
//  1. Collect common + action parameters (without Signature).
//  2. Sort by parameter name (byte order); percent-encode name and value with
//     RFC 3986 rules (unreserved A-Z a-z 0-9 - _ . ~ kept, space -> %20,
//     upper-case hex); join as name=value with "&" -> CanonicalizedQueryString.
//  3. StringToSign = "GET" + "&" + enc("/") + "&" + enc(CanonicalizedQueryString).
//  4. Signature = Base64(HMAC-SHA1(key = AccessKeySecret + "&", StringToSign)),
//     sent as the (percent-encoded) Signature parameter.
//
// Record names are relative (RR); "@" is the zone apex.

const (
	aliyunDefaultEndpoint = "https://alidns.aliyuncs.com"
	aliyunAPIVersion      = "2015-01-09"
	aliyunTimeFormat      = "2006-01-02T15:04:05Z"
	aliyunDefaultTTL      = 600
	aliyunZonesPerPage    = 100 // DescribeDomains PageSize max 100
	aliyunRecordsPerPage  = 500 // DescribeDomainRecords PageSize max 500
)

type aliyun struct {
	base
	endpoint string
	keyID    string
	secret   string
}

func newAliyun(creds map[string]string, opt Options) (Provider, error) {
	ep := aliyunDefaultEndpoint
	if opt.BaseURL != "" {
		ep = strings.TrimRight(opt.BaseURL, "/")
	}
	return &aliyun{
		base:     newBase(KindAliyun, opt, creds["access_key_id"], creds["access_key_secret"]),
		endpoint: ep,
		keyID:    creds["access_key_id"],
		secret:   creds["access_key_secret"],
	}, nil
}

// aliyunCanonicalQuery builds the sorted, RFC 3986 encoded query string.
func aliyunCanonicalQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = rfc3986Escape(k) + "=" + rfc3986Escape(params[k])
	}
	return strings.Join(parts, "&")
}

func aliyunStringToSign(method, canonicalQuery string) string {
	return method + "&" + rfc3986Escape("/") + "&" + rfc3986Escape(canonicalQuery)
}

func aliyunSignature(secret, stringToSign string) string {
	m := hmac.New(sha1.New, []byte(secret+"&"))
	m.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(m.Sum(nil))
}

// aliyunSignedQuery returns the full, signed query string for a GET request.
func aliyunSignedQuery(keyID, secret, action string, params map[string]string, now time.Time, nonce string) string {
	all := map[string]string{
		"Format":           "JSON",
		"Version":          aliyunAPIVersion,
		"AccessKeyId":      keyID,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureVersion": "1.0",
		"SignatureNonce":   nonce,
		"Timestamp":        now.UTC().Format(aliyunTimeFormat),
		"Action":           action,
	}
	for k, v := range params {
		all[k] = v
	}
	cq := aliyunCanonicalQuery(all)
	sig := aliyunSignature(secret, aliyunStringToSign(http.MethodGet, cq))
	return cq + "&Signature=" + rfc3986Escape(sig)
}

func (a *aliyun) call(ctx context.Context, action string, params map[string]string, out any) error {
	q := aliyunSignedQuery(a.keyID, a.secret, action, params, a.now(), nonceFunc())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.endpoint+"/?"+q, nil)
	if err != nil {
		return fmt.Errorf("aliyun: building request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	status, data, err := a.roundTrip(req)
	if err != nil {
		return err
	}
	var e struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	jerr := json.Unmarshal(data, &e)
	if status < 200 || status > 299 || e.Code != "" {
		msg := e.Message
		if jerr != nil || (e.Code == "" && msg == "") {
			msg = a.bodySnippet(data)
		}
		return a.apiError(status, e.Code, msg)
	}
	if jerr != nil {
		return a.decodeError(jerr)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return a.decodeError(err)
		}
	}
	return nil
}

type aliyunDomain struct {
	DomainID   flexString `json:"DomainId"`
	DomainName string     `json:"DomainName"`
}

type aliyunDomainsResp struct {
	TotalCount int64 `json:"TotalCount"`
	Domains    struct {
		Domain []aliyunDomain `json:"Domain"`
	} `json:"Domains"`
}

type aliyunRecord struct {
	RecordID flexString `json:"RecordId"`
	RR       string     `json:"RR"`
	Type     string     `json:"Type"`
	Value    string     `json:"Value"`
	TTL      int        `json:"TTL"`
}

type aliyunRecordsResp struct {
	TotalCount    int64 `json:"TotalCount"`
	DomainRecords struct {
		Record []aliyunRecord `json:"Record"`
	} `json:"DomainRecords"`
}

type aliyunIDResp struct {
	RecordID flexString `json:"RecordId"`
}

func (a *aliyun) Verify(ctx context.Context) error {
	return a.call(ctx, "DescribeDomains", map[string]string{"PageNumber": "1", "PageSize": "1"}, nil)
}

func (a *aliyun) ListZones(ctx context.Context) ([]Zone, error) {
	var zones []Zone
	for page := 1; page <= maxPages; page++ {
		var resp aliyunDomainsResp
		err := a.call(ctx, "DescribeDomains", map[string]string{
			"PageNumber": strconv.Itoa(page),
			"PageSize":   strconv.Itoa(aliyunZonesPerPage),
		}, &resp)
		if err != nil {
			return nil, err
		}
		for _, d := range resp.Domains.Domain {
			zones = append(zones, Zone{ID: string(d.DomainID), Name: strings.ToLower(strings.TrimSuffix(d.DomainName, "."))})
		}
		if len(resp.Domains.Domain) < aliyunZonesPerPage || int64(len(zones)) >= resp.TotalCount {
			break
		}
	}
	return zones, nil
}

func (a *aliyun) FindZone(ctx context.Context, fqdn string) (Zone, error) {
	return findZone(ctx, a, fqdn)
}

func (a *aliyun) toRecord(zone string, r aliyunRecord) Record {
	typ := strings.ToUpper(r.Type)
	return Record{
		ID:      string(r.RecordID),
		Name:    absoluteName(r.RR, zone),
		Type:    typ,
		Content: readContent(typ, r.Value),
		TTL:     r.TTL,
	}
}

func (a *aliyun) ListRecords(ctx context.Context, z Zone, name, typ string) ([]Record, error) {
	zone, fname, ftyp, err := normalizeFilter(z, name, typ)
	if err != nil {
		return nil, err
	}
	var out []Record
	seen := 0
	for page := 1; page <= maxPages; page++ {
		params := map[string]string{
			"DomainName": zone,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   strconv.Itoa(aliyunRecordsPerPage),
		}
		// Server-side keyword filters narrow the result (RRKeyWord is a fuzzy
		// match); exact filtering happens below.
		if fname != "" {
			params["RRKeyWord"] = relativeName(fname, zone)
		}
		if ftyp != "" {
			params["TypeKeyWord"] = ftyp
		}
		var resp aliyunRecordsResp
		if err := a.call(ctx, "DescribeDomainRecords", params, &resp); err != nil {
			return nil, err
		}
		batch := resp.DomainRecords.Record
		seen += len(batch)
		for _, r := range batch {
			if rec := a.toRecord(zone, r); keepRecord(rec, fname, ftyp) {
				out = append(out, rec)
			}
		}
		if len(batch) < aliyunRecordsPerPage || int64(seen) >= resp.TotalCount {
			break
		}
	}
	return out, nil
}

func (a *aliyun) recordParams(zone string, r Record) map[string]string {
	ttl := r.TTL
	if ttl == 0 {
		ttl = aliyunDefaultTTL
	}
	return map[string]string{
		"RR":    relativeName(r.Name, zone),
		"Type":  r.Type,
		"Value": r.Content,
		"TTL":   strconv.Itoa(ttl),
	}
}

func (a *aliyun) CreateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	r, err := normalizeRecord(z, r)
	if err != nil {
		return Record{}, err
	}
	zone, _ := zoneName(z)
	params := a.recordParams(zone, r)
	params["DomainName"] = zone
	var resp aliyunIDResp
	if err := a.call(ctx, "AddDomainRecord", params, &resp); err != nil {
		return Record{}, err
	}
	if resp.RecordID == "" {
		return Record{}, fmt.Errorf("%w: aliyun: AddDomainRecord returned no RecordId", ErrUnexpectedResponse)
	}
	r.ID = string(resp.RecordID)
	r.TTL, _ = strconv.Atoi(params["TTL"])
	r.Proxied = false
	return r, nil
}

func (a *aliyun) UpdateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	if err := requireID(r.ID); err != nil {
		return Record{}, err
	}
	r, err := normalizeRecord(z, r)
	if err != nil {
		return Record{}, err
	}
	zone, _ := zoneName(z)
	params := a.recordParams(zone, r)
	params["RecordId"] = r.ID
	r.TTL, _ = strconv.Atoi(params["TTL"])
	r.Proxied = false
	err = a.call(ctx, "UpdateDomainRecord", params, nil)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code == "DomainRecordDuplicate" {
		// Returned both when the record already holds exactly these values
		// (a no-op update) and when another record has them. Only the first
		// case is success.
		existing, lerr := a.ListRecords(ctx, z, r.Name, r.Type)
		if lerr == nil {
			for _, e := range existing {
				if e.ID == r.ID && e.Content == r.Content && e.TTL == r.TTL {
					return r, nil
				}
			}
		}
	}
	if err != nil {
		return Record{}, err
	}
	return r, nil
}

func (a *aliyun) DeleteRecord(ctx context.Context, z Zone, id string) error {
	if err := requireID(id); err != nil {
		return err
	}
	return a.call(ctx, "DeleteDomainRecord", map[string]string{"RecordId": id}, nil)
}
