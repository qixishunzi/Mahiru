package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Huawei Cloud DNS API v2 with APIG "SDK-HMAC-SHA256" AK/SK signing.
//
// Endpoint: region empty (default) -> https://dns.myhuaweicloud.com (global
// endpoint serving public zones); region set -> https://dns.<region>.myhuaweicloud.com.
//
// Signing:
//
//	X-Sdk-Date       = UTC time "20060102T150405Z"
//	CanonicalRequest = Method + "\n" + CanonicalURI + "\n" + CanonicalQuery + "\n" +
//	    "host:<host>\nx-sdk-date:<date>\n" + "\n" + "host;x-sdk-date" + "\n" + hex(sha256(body))
//	  CanonicalURI   = each path segment RFC 3986 encoded, always ending in "/"
//	  CanonicalQuery = keys sorted, values sorted, k=v RFC 3986 encoded, joined by "&"
//	StringToSign     = "SDK-HMAC-SHA256\n" + X-Sdk-Date + "\n" + hex(sha256(CanonicalRequest))
//	Signature        = hex(HMAC-SHA256(SecretKey, StringToSign))
//	Authorization    = "SDK-HMAC-SHA256 Access=<AK>, SignedHeaders=host;x-sdk-date, Signature=<sig>"
//
// Record mapping. Huawei stores record sets: one (name, type) with a TTL and a
// list of values. This adapter exposes one Record per value:
//   - Every exposed Record uses composite ID <recordset id>#<first 16 hex chars of sha256(value)>
//     (even when the set currently has 1 value) so that appending a second value
//     later never causes a subsequent UpdateRecord/DeleteRecord on the first
//     record to overwrite or delete the entire multi-value record set.
//   - UpdateRecord/DeleteRecord with a composite ID change/remove only that
//     value (the set is deleted only when its last value goes). With a plain set ID
//     they act on the whole set: Update replaces all values with r.Content,
//     Delete removes the set.
//   - CreateRecord appends to an existing (name, type) set instead of failing,
//     and is idempotent when the value is already present.
//   - TTL is per set: changing it on one value changes it for the set.
//   - Name and type of an existing set cannot be changed via UpdateRecord.
//
// TXT values are stored quoted ("..."), split into 255-byte strings; the
// adapter quotes on write and unquotes on read. CNAME targets are written with
// a trailing dot.

const (
	huaweiGlobalEndpoint = "https://dns.myhuaweicloud.com"
	huaweiAlgorithm      = "SDK-HMAC-SHA256"
	huaweiDateFormat     = "20060102T150405Z"
	huaweiSignedHeaders  = "host;x-sdk-date"
	huaweiDefaultTTL     = 300
	huaweiPageSize       = 500
)

type huaweiCloud struct {
	base
	endpoint string
	ak       string
	sk       string
}

func validHuaweiRegion(r string) bool {
	if len(r) == 0 || len(r) > 40 {
		return false
	}
	for i := 0; i < len(r); i++ {
		c := r[i]
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func newHuaweiCloud(creds map[string]string, opt Options) (Provider, error) {
	region := strings.ToLower(creds["region"])
	if region != "" && !validHuaweiRegion(region) {
		return nil, fmt.Errorf("%w: region", ErrInvalidCredential)
	}
	ep := huaweiGlobalEndpoint
	if region != "" {
		ep = "https://dns." + region + ".myhuaweicloud.com"
	}
	if opt.BaseURL != "" {
		ep = strings.TrimRight(opt.BaseURL, "/")
	}
	return &huaweiCloud{
		base:     newBase(KindHuaweiCloud, opt, creds["access_key"], creds["secret_key"]),
		endpoint: ep,
		ak:       creds["access_key"],
		sk:       creds["secret_key"],
	}, nil
}

func huaweiCanonicalURI(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = rfc3986Escape(s)
	}
	p := strings.Join(segs, "/")
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

func huaweiCanonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, rfc3986Escape(k)+"="+rfc3986Escape(v))
		}
	}
	return strings.Join(parts, "&")
}

// hwHeader is one signed header; name must be lower-case.
type hwHeader struct{ name, value string }

// huaweiCanonicalRequest builds the canonical request for the given signed
// headers (lower-case names, sorted by name).
func huaweiCanonicalRequest(method, path string, q url.Values, headers []hwHeader, payload []byte) string {
	var ch strings.Builder
	names := make([]string, len(headers))
	for i, h := range headers {
		ch.WriteString(h.name + ":" + strings.TrimSpace(h.value) + "\n")
		names[i] = h.name
	}
	return method + "\n" +
		huaweiCanonicalURI(path) + "\n" +
		huaweiCanonicalQuery(q) + "\n" +
		ch.String() + "\n" +
		strings.Join(names, ";") + "\n" +
		sha256Hex(payload)
}

func huaweiStringToSign(date, canonicalRequest string) string {
	return huaweiAlgorithm + "\n" + date + "\n" + sha256Hex([]byte(canonicalRequest))
}

// huaweiSign sets X-Sdk-Date and Authorization on req, signing host and
// x-sdk-date.
func huaweiSign(req *http.Request, ak, sk string, payload []byte, t time.Time) {
	date := t.UTC().Format(huaweiDateFormat)
	req.Header.Set("X-Sdk-Date", date)
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headers := []hwHeader{{"host", host}, {"x-sdk-date", date}}
	cr := huaweiCanonicalRequest(req.Method, req.URL.Path, req.URL.Query(), headers, payload)
	sig := hex.EncodeToString(hmacSHA256([]byte(sk), huaweiStringToSign(date, cr)))
	req.Header.Set("Authorization", huaweiAlgorithm+" Access="+ak+", SignedHeaders="+huaweiSignedHeaders+", Signature="+sig)
}

func (h *huaweiCloud) call(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var payload []byte
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		payload = b
		body = bytes.NewReader(b)
	}
	u := h.endpoint + path
	if len(q) > 0 {
		u += "?" + huaweiCanonicalQuery(q)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return fmt.Errorf("huaweicloud: building request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	}
	huaweiSign(req, h.ak, h.sk, payload, h.now())
	status, data, err := h.roundTrip(req)
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		var e struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			ErrorCode string `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
			Error     *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil {
			code, msg := e.Code, e.Message
			if code == "" && msg == "" {
				code, msg = e.ErrorCode, e.ErrorMsg
			}
			if code == "" && msg == "" && e.Error != nil {
				code, msg = e.Error.Code, e.Error.Message
			}
			if code != "" || msg != "" {
				return h.apiError(status, code, msg)
			}
		}
		return h.apiError(status, "", h.bodySnippet(data))
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return h.decodeError(err)
		}
	}
	return nil
}

type hwZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type hwMetadata struct {
	TotalCount int `json:"total_count"`
}

type hwZones struct {
	Zones    []hwZone   `json:"zones"`
	Metadata hwMetadata `json:"metadata"`
}

type hwRecordset struct {
	ID      string   `json:"id,omitempty"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	TTL     int      `json:"ttl,omitempty"`
	Records []string `json:"records"`
}

type hwRecordsets struct {
	Recordsets []hwRecordset `json:"recordsets"`
	Metadata   hwMetadata    `json:"metadata"`
}

func (h *huaweiCloud) Verify(ctx context.Context) error {
	return h.call(ctx, http.MethodGet, "/v2/zones", url.Values{"type": {"public"}, "limit": {"1"}}, nil, nil)
}

func (h *huaweiCloud) ListZones(ctx context.Context) ([]Zone, error) {
	var zones []Zone
	for page := 0; page < maxPages; page++ {
		q := url.Values{
			"type":   {"public"},
			"limit":  {strconv.Itoa(huaweiPageSize)},
			"offset": {strconv.Itoa(page * huaweiPageSize)},
		}
		var resp hwZones
		if err := h.call(ctx, http.MethodGet, "/v2/zones", q, nil, &resp); err != nil {
			return nil, err
		}
		for _, z := range resp.Zones {
			zones = append(zones, Zone{ID: z.ID, Name: strings.ToLower(strings.TrimSuffix(z.Name, "."))})
		}
		if len(resp.Zones) < huaweiPageSize || len(zones) >= resp.Metadata.TotalCount {
			break
		}
	}
	return zones, nil
}

func (h *huaweiCloud) FindZone(ctx context.Context, fqdn string) (Zone, error) {
	return findZone(ctx, h, fqdn)
}

func (h *huaweiCloud) setsPath(z Zone) string {
	return "/v2/zones/" + url.PathEscape(z.ID) + "/recordsets"
}

// listSets returns the record sets of z; name/typ are exact filters (the API's
// own name filter is a fuzzy match).
func (h *huaweiCloud) listSets(ctx context.Context, z Zone, name, typ string) ([]hwRecordset, error) {
	var out []hwRecordset
	seen := 0
	for page := 0; page < maxPages; page++ {
		q := url.Values{
			"limit":  {strconv.Itoa(huaweiPageSize)},
			"offset": {strconv.Itoa(page * huaweiPageSize)},
		}
		if name != "" {
			q.Set("name", name+".")
		}
		if typ != "" {
			q.Set("type", typ)
		}
		var resp hwRecordsets
		if err := h.call(ctx, http.MethodGet, h.setsPath(z), q, nil, &resp); err != nil {
			return nil, err
		}
		seen += len(resp.Recordsets)
		for _, rs := range resp.Recordsets {
			rs.Type = strings.ToUpper(rs.Type)
			rs.Name = strings.ToLower(strings.TrimSuffix(rs.Name, "."))
			if name != "" && rs.Name != name || typ != "" && rs.Type != typ {
				continue
			}
			out = append(out, rs)
		}
		if len(resp.Recordsets) < huaweiPageSize || seen >= resp.Metadata.TotalCount {
			break
		}
	}
	return out, nil
}

func (h *huaweiCloud) getSet(ctx context.Context, z Zone, id string) (hwRecordset, error) {
	var rs hwRecordset
	if err := h.call(ctx, http.MethodGet, h.setsPath(z)+"/"+url.PathEscape(id), nil, nil, &rs); err != nil {
		return rs, err
	}
	rs.Type = strings.ToUpper(rs.Type)
	rs.Name = strings.ToLower(strings.TrimSuffix(rs.Name, "."))
	return rs, nil
}

func (h *huaweiCloud) putSet(ctx context.Context, z Zone, id, name, typ string, ttl int, values []string) error {
	body := hwRecordset{Name: name + ".", Type: typ, TTL: ttl, Records: hwEncodeValues(typ, values)}
	return h.call(ctx, http.MethodPut, h.setsPath(z)+"/"+url.PathEscape(id), nil, body, nil)
}

// hwValueKey identifies one value inside a multi-value record set.
func hwValueKey(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:8])
}

func hwRecordID(setID string, _ []string, content string) string {
	return setID + "#" + hwValueKey(content)
}

func hwSplitID(id string) (setID, key string) {
	setID, key, _ = strings.Cut(id, "#")
	return
}

func hwEncodeValues(typ string, values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		switch typ {
		case "TXT":
			out[i] = hwQuoteTXT(v)
		case "CNAME":
			out[i] = v + "."
		default:
			out[i] = v
		}
	}
	return out
}

func hwDecodeValues(typ string, records []string) []string {
	out := make([]string, 0, len(records))
	for _, v := range records {
		if typ == "TXT" {
			v = hwUnquoteTXT(v)
		}
		out = append(out, readContent(typ, v))
	}
	return out
}

// hwQuoteTXT renders a TXT value in presentation format: one or more
// double-quoted <=255-byte strings separated by spaces, with '"' and '\'
// backslash-escaped.
func hwQuoteTXT(s string) string {
	var chunks []string
	for len(s) > 255 {
		cut := 255
		for cut > 0 && (s[cut]&0xC0) == 0x80 { // don't split a UTF-8 sequence
			cut--
		}
		chunks = append(chunks, s[:cut])
		s = s[cut:]
	}
	chunks = append(chunks, s)
	for i, c := range chunks {
		c = strings.ReplaceAll(c, `\`, `\\`)
		c = strings.ReplaceAll(c, `"`, `\"`)
		chunks[i] = `"` + c + `"`
	}
	return strings.Join(chunks, " ")
}

// hwUnquoteTXT reverses hwQuoteTXT; unquoted input is returned unchanged.
func hwUnquoteTXT(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, `"`) {
		return s
	}
	var out strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			in = !in
		case in && c == '\\' && i+1 < len(s):
			i++
			out.WriteByte(s[i])
		case in:
			out.WriteByte(c)
		}
	}
	return out.String()
}

func (h *huaweiCloud) expand(rs hwRecordset) []Record {
	values := hwDecodeValues(rs.Type, rs.Records)
	out := make([]Record, 0, len(values))
	for _, v := range values {
		out = append(out, Record{ID: hwRecordID(rs.ID, values, v), Name: rs.Name, Type: rs.Type, Content: v, TTL: rs.TTL})
	}
	return out
}

func (h *huaweiCloud) ListRecords(ctx context.Context, z Zone, name, typ string) ([]Record, error) {
	_, fname, ftyp, err := normalizeFilter(z, name, typ)
	if err != nil {
		return nil, err
	}
	sets, err := h.listSets(ctx, z, fname, ftyp)
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, rs := range sets {
		for _, rec := range h.expand(rs) {
			if keepRecord(rec, fname, ftyp) {
				out = append(out, rec)
			}
		}
	}
	return out, nil
}

func (h *huaweiCloud) CreateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	r, err := normalizeRecord(z, r)
	if err != nil {
		return Record{}, err
	}
	r.Proxied = false
	sets, err := h.listSets(ctx, z, r.Name, r.Type)
	if err != nil {
		return Record{}, err
	}
	if len(sets) > 0 {
		set := sets[0]
		values := hwDecodeValues(set.Type, set.Records)
		ttl := set.TTL
		if r.TTL != 0 {
			ttl = r.TTL
		}
		for _, v := range values {
			if v == r.Content && ttl == set.TTL {
				r.ID, r.TTL = hwRecordID(set.ID, values, v), set.TTL
				return r, nil
			}
		}
		if !containsString(values, r.Content) {
			values = append(values, r.Content)
		}
		if err := h.putSet(ctx, z, set.ID, r.Name, r.Type, ttl, values); err != nil {
			return Record{}, err
		}
		r.ID, r.TTL = hwRecordID(set.ID, values, r.Content), ttl
		return r, nil
	}
	ttl := r.TTL
	if ttl == 0 {
		ttl = huaweiDefaultTTL
	}
	body := hwRecordset{Name: r.Name + ".", Type: r.Type, TTL: ttl, Records: hwEncodeValues(r.Type, []string{r.Content})}
	var created hwRecordset
	if err := h.call(ctx, http.MethodPost, h.setsPath(z), nil, body, &created); err != nil {
		return Record{}, err
	}
	if created.ID == "" {
		return Record{}, fmt.Errorf("%w: huaweicloud: create returned no record set id", ErrUnexpectedResponse)
	}
	r.ID, r.TTL = hwRecordID(created.ID, []string{r.Content}, r.Content), ttl
	return r, nil
}

func (h *huaweiCloud) UpdateRecord(ctx context.Context, z Zone, r Record) (Record, error) {
	if err := requireID(r.ID); err != nil {
		return Record{}, err
	}
	r, err := normalizeRecord(z, r)
	if err != nil {
		return Record{}, err
	}
	r.Proxied = false
	setID, key := hwSplitID(r.ID)
	set, err := h.getSet(ctx, z, setID)
	if err != nil {
		return Record{}, err
	}
	if set.Name != r.Name || set.Type != r.Type {
		return Record{}, fmt.Errorf("%w: huaweicloud cannot change the name or type of a record set; delete and re-create it", ErrInvalidRecord)
	}
	values := hwDecodeValues(set.Type, set.Records)
	var next []string
	if key == "" {
		next = []string{r.Content}
	} else {
		idx := -1
		for i, v := range values {
			if hwValueKey(v) == key {
				idx = i
				break
			}
		}
		if idx < 0 {
			return Record{}, fmt.Errorf("%w: value %s not in record set", ErrRecordNotFound, key)
		}
		for i, v := range values {
			if i == idx {
				v = r.Content
			}
			if !containsString(next, v) {
				next = append(next, v)
			}
		}
	}
	ttl := set.TTL
	if r.TTL != 0 {
		ttl = r.TTL
	}
	if err := h.putSet(ctx, z, setID, r.Name, r.Type, ttl, next); err != nil {
		return Record{}, err
	}
	r.ID, r.TTL = hwRecordID(setID, next, r.Content), ttl
	return r, nil
}

func (h *huaweiCloud) DeleteRecord(ctx context.Context, z Zone, id string) error {
	if err := requireID(id); err != nil {
		return err
	}
	setID, key := hwSplitID(id)
	if key != "" {
		set, err := h.getSet(ctx, z, setID)
		if err != nil {
			return err
		}
		values := hwDecodeValues(set.Type, set.Records)
		var rest []string
		found := false
		for _, v := range values {
			if hwValueKey(v) == key {
				found = true
				continue
			}
			rest = append(rest, v)
		}
		if !found {
			return fmt.Errorf("%w: value %s not in record set", ErrRecordNotFound, key)
		}
		if len(rest) > 0 {
			return h.putSet(ctx, z, setID, set.Name, set.Type, set.TTL, rest)
		}
	}
	return h.call(ctx, http.MethodDelete, h.setsPath(z)+"/"+url.PathEscape(setID), nil, nil, nil)
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
