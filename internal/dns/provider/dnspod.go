package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Tencent Cloud DNSPod API 3.0, version 2021-03-23, TC3-HMAC-SHA256 signing.
// https://cloud.tencent.com/document/api/1427/56193 (signature v3)
//
// Signing (POST, Content-Type application/json; charset=utf-8):
//
//	CanonicalRequest = "POST\n/\n\n" +
//	    "content-type:application/json; charset=utf-8\nhost:<host>\n\n" +
//	    "content-type;host\n" + hex(sha256(payload))
//	CredentialScope  = <UTC date YYYY-MM-DD of X-TC-Timestamp> + "/dnspod/tc3_request"
//	StringToSign     = "TC3-HMAC-SHA256\n" + <timestamp> + "\n" + CredentialScope + "\n" +
//	    hex(sha256(CanonicalRequest))
//	kDate = HMAC("TC3"+SecretKey, date); kService = HMAC(kDate, "dnspod");
//	kSigning = HMAC(kService, "tc3_request"); Signature = hex(HMAC(kSigning, StringToSign))
//	Authorization = "TC3-HMAC-SHA256 Credential=<SecretId>/<CredentialScope>,
//	    SignedHeaders=content-type;host, Signature=<Signature>"
//
// Responses are {"Response":{...,"Error":{"Code","Message"},"RequestId"}} and
// errors are usually reported with HTTP 200.

const (
	dnspodDefaultEndpoint = "https://dnspod.tencentcloudapi.com"
	dnspodAPIVersion      = "2021-03-23"
	dnspodService         = "dnspod"
	dnspodDefaultLine     = "默认"
	dnspodDefaultTTL      = 600
	dnspodZonesPerPage    = 100
	dnspodRecordsPerPage  = 500

	tc3Algorithm     = "TC3-HMAC-SHA256"
	tc3ContentType   = "application/json; charset=utf-8"
	tc3SignedHeaders = "content-type;host"
)

// Error codes that mean "empty result" rather than failure (list calls only).
var dnspodEmptyCodes = map[string]bool{
	"ResourceNotFound.NoDataOfRecord": true,
	"ResourceNotFound.NoDataOfDomain": true,
}

type dnspod struct {
	base
	endpoint  string
	host      string
	secretID  string
	secretKey string
}

func newDNSPod(creds map[string]string, opt Options) (Provider, error) {
	ep := dnspodDefaultEndpoint
	if opt.BaseURL != "" {
		ep = strings.TrimRight(opt.BaseURL, "/")
	}
	u, err := url.Parse(ep)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("dnspod: invalid endpoint")
	}
	return &dnspod{
		base:      newBase(KindDNSPod, opt, creds["secret_id"], creds["secret_key"]),
		endpoint:  ep,
		host:      u.Host,
		secretID:  creds["secret_id"],
		secretKey: creds["secret_key"],
	}, nil
}

func tc3CanonicalRequest(host string, payload []byte) string {
	return "POST\n/\n\n" +
		"content-type:" + tc3ContentType + "\n" +
		"host:" + host + "\n" +
		"\n" +
		tc3SignedHeaders + "\n" +
		sha256Hex(payload)
}

func tc3StringToSign(ts int64, scope, canonicalRequest string) string {
	return tc3Algorithm + "\n" + strconv.FormatInt(ts, 10) + "\n" + scope + "\n" + sha256Hex([]byte(canonicalRequest))
}

// tc3Authorization returns the Authorization header value.
func tc3Authorization(secretID, secretKey, host, service string, ts int64, payload []byte) string {
	date := time.Unix(ts, 0).UTC().Format("2006-01-02")
	scope := date + "/" + service + "/tc3_request"
	sts := tc3StringToSign(ts, scope, tc3CanonicalRequest(host, payload))
	kDate := hmacSHA256([]byte("TC3"+secretKey), date)
	kService := hmacSHA256(kDate, service)
	kSigning := hmacSHA256(kService, "tc3_request")
	sig := fmt.Sprintf("%x", hmacSHA256(kSigning, sts))
	return tc3Algorithm + " Credential=" + secretID + "/" + scope + ", SignedHeaders=" + tc3SignedHeaders + ", Signature=" + sig
}

type dnspodErr struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
}

// isDNSPodEmpty reports whether err is a "no data" answer to a list call.
func isDNSPodEmpty(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && dnspodEmptyCodes[apiErr.Code]
}

func (d *dnspod) call(ctx context.Context, action string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ts := d.now().Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.endpoint+"/", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("dnspod: building request: %w", err)
	}
	req.Header.Set("Content-Type", tc3ContentType)
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", dnspodAPIVersion)
	req.Header.Set("X-TC-Timestamp", strconv.FormatInt(ts, 10))
	req.Header.Set("Authorization", tc3Authorization(d.secretID, d.secretKey, d.host, dnspodService, ts, body))
	status, data, err := d.roundTrip(req)
	if err != nil {
		return err
	}
	var env struct {
		Response json.RawMessage `json:"Response"`
	}
	if err := json.Unmarshal(data, &env); err != nil || len(env.Response) == 0 {
		if status < 200 || status > 299 {
			return d.apiError(status, "", d.bodySnippet(data))
		}
		if err == nil {
			err = fmt.Errorf("missing Response")
		}
		return d.decodeError(err)
	}
	var head struct {
		Error *dnspodErr `json:"Error"`
	}
	if err := json.Unmarshal(env.Response, &head); err != nil {
		return d.decodeError(err)
	}
	if head.Error != nil && head.Error.Code != "" {
		st := status
		if st == http.StatusOK {
			st = 0
		}
		return d.apiError(st, head.Error.Code, head.Error.Message)
	}
	if status < 200 || status > 299 {
		return d.apiError(status, "", d.bodySnippet(data))
	}
	if out != nil {
		if err := json.Unmarshal(env.Response, out); err != nil {
			return d.decodeError(err)
		}
	}
	return nil
}

type dnspodDomain struct {
	DomainID flexString `json:"DomainId"`
	Name     string     `json:"Name"`
}

type dnspodDomainList struct {
	DomainCountInfo struct {
		AllTotal    int64 `json:"AllTotal"`
		DomainTotal int64 `json:"DomainTotal"`
	} `json:"DomainCountInfo"`
	DomainList []dnspodDomain `json:"DomainList"`
}

type dnspodRecord struct {
	RecordID flexString `json:"RecordId"`
	Name     string     `json:"Name"`
	Type     string     `json:"Type"`
	Value    string     `json:"Value"`
	Line     string     `json:"Line"`
	TTL      int        `json:"TTL"`
}

type dnspodRecordList struct {
	RecordCountInfo struct {
		TotalCount int64 `json:"TotalCount"`
		ListCount  int64 `json:"ListCount"`
	} `json:"RecordCountInfo"`
	RecordList []dnspodRecord `json:"RecordList"`
}

type dnspodRecordID struct {
	RecordID flexString `json:"RecordId"`
}

func (d *dnspod) Verify(ctx context.Context) error {
	// An account without domains answers NoDataOfDomain, which still proves
	// the credentials work.
	err := d.call(ctx, "DescribeDomainList", map[string]any{"Type": "ALL", "Offset": 0, "Limit": 1}, nil)
	if isDNSPodEmpty(err) {
		return nil
	}
	return err
}

func (d *dnspod) ListZones(ctx context.Context) ([]Zone, error) {
	var zones []Zone
	for page := 0; page < maxPages; page++ {
		var resp dnspodDomainList
		err := d.call(ctx, "DescribeDomainList", map[string]any{
			"Type":   "ALL",
			"Offset": page * dnspodZonesPerPage,
			"Limit":  dnspodZonesPerPage,
		}, &resp)
		if isDNSPodEmpty(err) {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, dm := range resp.DomainList {
			zones = append(zones, Zone{ID: string(dm.DomainID), Name: strings.ToLower(strings.TrimSuffix(dm.Name, "."))})
		}
		if len(resp.DomainList) < dnspodZonesPerPage {
			break
		}
	}
	return zones, nil
}

func (d *dnspod) FindZone(ctx context.Context, fqdn string) (Zone, error) {
	return findZone(ctx, d, fqdn)
}

func (d *dnspod) ListRecords(ctx context.Context, z Zone, name, typ string) ([]Record, error) {
	zone, fname, ftyp, err := normalizeFilter(z, name, typ)
	if err != nil {
		return nil, err
	}
	var out []Record
	for page := 0; page < maxPages; page++ {
		payload := map[string]any{
			"Domain": zone,
			"Offset": page * dnspodRecordsPerPage,
			"Limit":  dnspodRecordsPerPage,
		}
		if fname != "" {
			payload["SubDomain"] = relativeName(fname, zone)
		}
		if ftyp != "" {
			payload["RecordType"] = ftyp
		}
		var resp dnspodRecordList
		err := d.call(ctx, "DescribeRecordList", payload, &resp)
		if isDNSPodEmpty(err) {
			break
		}
		if err != nil {
			return nil, err
		}
		for _, r := range resp.RecordList {
			t := strings.ToUpper(r.Type)
			rec := Record{
				ID:      string(r.RecordID),
				Name:    absoluteName(r.Name, zone),
				Type:    t,
				Content: readContent(t, r.Value),
				TTL:     r.TTL,
			}
			if keepRecord(rec, fname, ftyp) {
				out = append(out, rec)
			}
		}
		if len(resp.RecordList) < dnspodRecordsPerPage {
			break
		}
	}
	return out, nil
}

func (d *dnspod) recordPayload(zone string, r Record) map[string]any {
	ttl := r.TTL
	if ttl == 0 {
		ttl = dnspodDefaultTTL
	}
	return map[string]any{
		"Domain":     zone,
		"SubDomain":  relativeName(r.Name, zone),
		"RecordType": r.Type,
		"RecordLine": dnspodDefaultLine,
		"Value":      r.Content,
		"TTL":        ttl,
	}
}

func parseDNSPodID(id string) (uint64, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(id), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: dnspod record ID must be numeric", ErrInvalidRecord)
	}
	return n, nil
}

func (d *dnspod) CreateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	r, err := normalizeRecord(z, r)
	if err != nil {
		return Record{}, err
	}
	zone, _ := zoneName(z)
	payload := d.recordPayload(zone, r)
	var resp dnspodRecordID
	if err := d.call(ctx, "CreateRecord", payload, &resp); err != nil {
		return Record{}, err
	}
	if resp.RecordID == "" {
		return Record{}, fmt.Errorf("%w: dnspod: CreateRecord returned no RecordId", ErrUnexpectedResponse)
	}
	r.ID = string(resp.RecordID)
	r.TTL = payload["TTL"].(int)
	r.Proxied = false
	return r, nil
}

func (d *dnspod) UpdateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	if err := requireID(r.ID); err != nil {
		return Record{}, err
	}
	id, err := parseDNSPodID(r.ID)
	if err != nil {
		return Record{}, err
	}
	r, err = normalizeRecord(z, r)
	if err != nil {
		return Record{}, err
	}
	zone, _ := zoneName(z)
	payload := d.recordPayload(zone, r)
	payload["RecordId"] = id
	if err := d.call(ctx, "ModifyRecord", payload, nil); err != nil {
		return Record{}, err
	}
	r.TTL = payload["TTL"].(int)
	r.Proxied = false
	return r, nil
}

func (d *dnspod) DeleteRecord(ctx context.Context, z Zone, id string) error {
	if err := requireID(id); err != nil {
		return err
	}
	n, err := parseDNSPodID(id)
	if err != nil {
		return err
	}
	zone, err := zoneName(z)
	if err != nil {
		return err
	}
	return d.call(ctx, "DeleteRecord", map[string]any{"Domain": zone, "RecordId": n}, nil)
}
