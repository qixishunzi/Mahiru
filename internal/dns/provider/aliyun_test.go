package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Known-answer test from Alibaba Cloud's RPC signature documentation
// (AccessKeyId "testid", AccessKeySecret "testsecret", DescribeDedicatedHosts).
func TestAliyunSignatureDocVector(t *testing.T) {
	params := map[string]string{
		"AccessKeyId":      "testid",
		"Action":           "DescribeDedicatedHosts",
		"Format":           "JSON",
		"RegionId":         "cn-beijing",
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   "edb2b34af0af9a6d14deaf7c1a5315eb",
		"SignatureVersion": "1.0",
		"Timestamp":        "2023-03-13T08:34:30Z",
		"Version":          "2014-05-26",
	}
	const wantCQ = "AccessKeyId=testid&Action=DescribeDedicatedHosts&Format=JSON&RegionId=cn-beijing&SignatureMethod=HMAC-SHA1&SignatureNonce=edb2b34af0af9a6d14deaf7c1a5315eb&SignatureVersion=1.0&Timestamp=2023-03-13T08%3A34%3A30Z&Version=2014-05-26"
	const wantSTS = "GET&%2F&AccessKeyId%3Dtestid%26Action%3DDescribeDedicatedHosts%26Format%3DJSON%26RegionId%3Dcn-beijing%26SignatureMethod%3DHMAC-SHA1%26SignatureNonce%3Dedb2b34af0af9a6d14deaf7c1a5315eb%26SignatureVersion%3D1.0%26Timestamp%3D2023-03-13T08%253A34%253A30Z%26Version%3D2014-05-26"
	cq := aliyunCanonicalQuery(params)
	if cq != wantCQ {
		t.Fatalf("canonical query\n got %s\nwant %s", cq, wantCQ)
	}
	sts := aliyunStringToSign("GET", cq)
	if sts != wantSTS {
		t.Fatalf("string to sign\n got %s\nwant %s", sts, wantSTS)
	}
	if sig := aliyunSignature("testsecret", sts); sig != "9NaGiOspFP5UPcwX8Iwt2YJXXuk=" {
		t.Fatalf("signature = %s", sig)
	}
}

// independentAliyunSignature recomputes the v1 signature with a different code
// path (url.Values.Encode + documented fix-ups) to cross-check the adapter.
func independentAliyunSignature(secret string, q url.Values) string {
	v := url.Values{}
	for k, vs := range q {
		if k != "Signature" {
			v[k] = vs
		}
	}
	fix := strings.NewReplacer("+", "%20", "*", "%2A", "%7E", "~")
	canonical := fix.Replace(v.Encode()) // Encode sorts by key
	sts := "GET&" + fix.Replace(url.QueryEscape("/")) + "&" + fix.Replace(url.QueryEscape(canonical))
	m := hmac.New(sha1.New, []byte(secret+"&"))
	m.Write([]byte(sts))
	return base64.StdEncoding.EncodeToString(m.Sum(nil))
}

func TestAliyunSignedQueryKnownAnswer(t *testing.T) {
	q := aliyunSignedQuery("LTAIexampleid", "exampleSecret/+=", "DescribeDomainRecords",
		map[string]string{"DomainName": "example.com", "RRKeyWord": "a b*c~"}, fixedNow, fixedNonce)
	parsed, err := url.ParseQuery(q)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Get("Timestamp") != "2026-11-30T08:09:10Z" || parsed.Get("SignatureNonce") != fixedNonce {
		t.Fatalf("timestamp/nonce = %q %q", parsed.Get("Timestamp"), parsed.Get("SignatureNonce"))
	}
	if strings.Contains(q, "+") || !strings.Contains(q, "RRKeyWord=a%20b%2Ac~") {
		t.Errorf("query not RFC 3986 encoded: %s", q)
	}
	want := independentAliyunSignature("exampleSecret/+=", parsed)
	if got := parsed.Get("Signature"); got != want {
		t.Fatalf("signature = %s, independent = %s", got, want)
	}
}

func TestAliyun(t *testing.T) {
	withFixedNonce(t)
	const keyID, secret = "LTAI5tKeyId0001", "aliyunSecretValue"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		q := r.URL.Query()
		for k, want := range map[string]string{
			"Format": "JSON", "Version": "2015-01-09", "AccessKeyId": keyID, "SignatureMethod": "HMAC-SHA1",
			"SignatureVersion": "1.0", "SignatureNonce": fixedNonce, "Timestamp": "2026-11-30T08:09:10Z",
		} {
			if q.Get(k) != want {
				t.Errorf("%s = %q, want %q", k, q.Get(k), want)
			}
		}
		if got, want := q.Get("Signature"), independentAliyunSignature(secret, q); got != want {
			t.Errorf("%s: Signature = %s, want %s", q.Get("Action"), got, want)
		}
		switch q.Get("Action") {
		case "DescribeDomains":
			if q.Get("PageSize") == "1" {
				writeJSON(w, 200, map[string]any{"RequestId": "x", "TotalCount": 0, "Domains": map[string]any{"Domain": []any{}}})
				return
			}
			writeJSON(w, 200, map[string]any{"RequestId": "x", "TotalCount": 2, "PageNumber": 1, "PageSize": 100,
				"Domains": map[string]any{"Domain": []map[string]any{
					{"DomainId": "00efa5a1-aaaa", "DomainName": "example.com"},
					{"DomainId": "00efa5a1-bbbb", "DomainName": "b.example.com"},
				}}})
		case "DescribeDomainRecords":
			if q.Get("DomainName") != "example.com" || q.Get("PageSize") != "500" {
				t.Errorf("DescribeDomainRecords query = %v", q)
			}
			if q.Get("RRKeyWord") == "" && q.Get("TypeKeyWord") == "" { // unfiltered
				writeJSON(w, 200, map[string]any{"TotalCount": 3, "DomainRecords": map[string]any{"Record": []map[string]any{
					{"RecordId": "1001", "RR": "@", "Type": "A", "Value": "192.0.2.1", "TTL": 600},
					{"RecordId": "1002", "RR": "www", "Type": "CNAME", "Value": "example.net", "TTL": 600},
					{"RecordId": "1003", "RR": "@", "Type": "MX", "Value": "mx.example.com", "TTL": 600},
				}}})
				return
			}
			if q.Get("RRKeyWord") != "@" || q.Get("TypeKeyWord") != "A" {
				t.Errorf("filters = %q %q", q.Get("RRKeyWord"), q.Get("TypeKeyWord"))
			}
			writeJSON(w, 200, map[string]any{"TotalCount": 2, "DomainRecords": map[string]any{"Record": []map[string]any{
				{"RecordId": "1001", "RR": "@", "Type": "A", "Value": "192.0.2.1", "TTL": 600},
				{"RecordId": "1004", "RR": "@.x", "Type": "A", "Value": "192.0.2.9", "TTL": 600}, // fuzzy match noise
			}}})
		case "AddDomainRecord":
			if q.Get("DomainName") != "example.com" || q.Get("RR") != "_acme-challenge.sub" || q.Get("Type") != "TXT" ||
				q.Get("Value") != "v=abc def" || q.Get("TTL") != "600" {
				t.Errorf("AddDomainRecord query = %v", q)
			}
			writeJSON(w, 200, map[string]any{"RequestId": "x", "RecordId": "2001"})
		case "UpdateDomainRecord":
			if q.Get("RecordId") != "1001" || q.Get("RR") != "@" || q.Get("Type") != "A" || q.Get("Value") != "198.51.100.7" || q.Get("TTL") != "1200" {
				t.Errorf("UpdateDomainRecord query = %v", q)
			}
			writeJSON(w, 200, map[string]any{"RequestId": "x", "RecordId": "1001"})
		case "DeleteDomainRecord":
			if q.Get("RecordId") == "9999" {
				writeJSON(w, 400, map[string]any{"RequestId": "x", "Code": "DomainRecordNotBelongToUser",
					"Message": "The DNS record does not belong to " + keyID})
				return
			}
			if q.Get("RecordId") != "1001" {
				t.Errorf("DeleteDomainRecord RecordId = %q", q.Get("RecordId"))
			}
			writeJSON(w, 200, map[string]any{"RequestId": "x", "RecordId": "1001"})
		default:
			t.Errorf("unexpected action %q", q.Get("Action"))
		}
	}))
	defer srv.Close()

	p, err := New(KindAliyun, map[string]string{"access_key_id": keyID, "access_key_secret": secret},
		Options{BaseURL: srv.URL, HTTPClient: srv.Client(), Now: fixedClock})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := p.Verify(ctx); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	z, err := p.FindZone(ctx, "_acme-challenge.sub.example.com")
	if err != nil || z.ID != "00efa5a1-aaaa" || z.Name != "example.com" {
		t.Fatalf("FindZone = %+v, %v", z, err)
	}
	all, err := p.ListRecords(ctx, z, "", "")
	if err != nil || len(all) != 2 {
		t.Fatalf("ListRecords(all) = %+v, %v", all, err)
	}
	if all[0] != (Record{ID: "1001", Name: "example.com", Type: "A", Content: "192.0.2.1", TTL: 600}) ||
		all[1] != (Record{ID: "1002", Name: "www.example.com", Type: "CNAME", Content: "example.net", TTL: 600}) {
		t.Errorf("ListRecords(all) = %+v", all)
	}
	apex, err := p.ListRecords(ctx, z, "example.com", "A")
	if err != nil || len(apex) != 1 || apex[0].ID != "1001" {
		t.Fatalf("ListRecords(apex) = %+v, %v", apex, err)
	}
	rec, err := p.CreateRecord(ctx, z, Record{Name: "_acme-challenge.sub.example.com", Type: "TXT", Content: "v=abc def"})
	if err != nil || rec.ID != "2001" || rec.TTL != 600 || rec.Name != "_acme-challenge.sub.example.com" {
		t.Fatalf("CreateRecord = %+v, %v", rec, err)
	}
	rec, err = p.UpdateRecord(ctx, z, Record{ID: "1001", Name: "example.com", Type: "A", Content: "198.51.100.7", TTL: 1200})
	if err != nil || rec.ID != "1001" || rec.Content != "198.51.100.7" {
		t.Fatalf("UpdateRecord = %+v, %v", rec, err)
	}
	if err := p.DeleteRecord(ctx, z, "1001"); err != nil {
		t.Fatalf("DeleteRecord: %v", err)
	}
	err = p.DeleteRecord(ctx, z, "9999")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "DomainRecordNotBelongToUser" || apiErr.HTTPStatus != 400 {
		t.Fatalf("DeleteRecord(9999) err = %v", err)
	}
	assertNoSecrets(t, err, keyID, secret)
}

func TestAliyunUpdateDuplicateIsNoop(t *testing.T) {
	withFixedNonce(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("Action") {
		case "UpdateDomainRecord":
			writeJSON(w, 400, map[string]any{"Code": "DomainRecordDuplicate", "Message": "The DNS record already exists."})
		case "DescribeDomainRecords":
			writeJSON(w, 200, map[string]any{"TotalCount": 1, "DomainRecords": map[string]any{"Record": []map[string]any{
				{"RecordId": "1001", "RR": "www", "Type": "A", "Value": "192.0.2.1", "TTL": 600},
			}}})
		}
	}))
	defer srv.Close()
	p, _ := New(KindAliyun, map[string]string{"access_key_id": "id12", "access_key_secret": "sec12"}, Options{BaseURL: srv.URL, HTTPClient: srv.Client()})
	z := Zone{ID: "z", Name: "example.com"}
	if _, err := p.UpdateRecord(context.Background(), z, Record{ID: "1001", Name: "www.example.com", Type: "A", Content: "192.0.2.1"}); err != nil {
		t.Fatalf("no-op update: %v", err)
	}
	_, err := p.UpdateRecord(context.Background(), z, Record{ID: "1001", Name: "www.example.com", Type: "A", Content: "192.0.2.2"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "DomainRecordDuplicate" {
		t.Fatalf("conflicting update err = %v", err)
	}
}
