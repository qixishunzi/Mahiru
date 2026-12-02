package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Known answers from Tencent Cloud's signature v3 documentation (CVM
// DescribeInstances example, timestamp 1551113065, signed headers
// content-type;host). The documented secret key is masked, so the final HMAC
// chain is checked by independent recomputation instead.
func TestTC3DocVector(t *testing.T) {
	payload := []byte(`{"Limit": 1, "Filters": [{"Values": ["unnamed"], "Name": "instance-name"}]}`)
	if got := sha256Hex(payload); got != "99d58dfbc6745f6747f36bfca17dee5e6881dc0428a0a36f96199342bc5b4907" {
		t.Fatalf("payload hash = %s", got)
	}
	cr := tc3CanonicalRequest("cvm.tencentcloudapi.com", payload)
	wantCR := "POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:cvm.tencentcloudapi.com\n\ncontent-type;host\n" +
		"99d58dfbc6745f6747f36bfca17dee5e6881dc0428a0a36f96199342bc5b4907"
	if cr != wantCR {
		t.Fatalf("canonical request\n got %q\nwant %q", cr, wantCR)
	}
	sts := tc3StringToSign(1551113065, "2019-02-25/cvm/tc3_request", cr)
	wantSTS := "TC3-HMAC-SHA256\n1551113065\n2019-02-25/cvm/tc3_request\n2815843035062fffda5fd6f2a44ea8a34818b0dc46f024b8b3786976a3adda7a"
	if sts != wantSTS {
		t.Fatalf("string to sign\n got %q\nwant %q", sts, wantSTS)
	}
}

// independentTC3 recomputes the Authorization header from the documented
// steps without using the adapter's helpers.
func independentTC3(secretID, secretKey, host string, ts int64, payload []byte) string {
	mac := func(key []byte, msg string) []byte {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(msg))
		return m.Sum(nil)
	}
	ph := sha256.Sum256(payload)
	canonical := strings.Join([]string{
		"POST", "/", "",
		"content-type:application/json; charset=utf-8",
		"host:" + host,
		"",
		"content-type;host",
		hex.EncodeToString(ph[:]),
	}, "\n")
	ch := sha256.Sum256([]byte(canonical))
	date := time.Unix(ts, 0).UTC().Format("2006-01-02")
	scope := fmt.Sprintf("%s/dnspod/tc3_request", date)
	sts := fmt.Sprintf("TC3-HMAC-SHA256\n%d\n%s\n%x", ts, scope, ch)
	key := mac(mac(mac([]byte("TC3"+secretKey), date), "dnspod"), "tc3_request")
	return fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=content-type;host, Signature=%x", secretID, scope, mac(key, sts))
}

func TestTC3AuthorizationKnownAnswer(t *testing.T) {
	payload := []byte(`{"Domain":"example.com"}`)
	got := tc3Authorization("AKIDexample", "secretKeyExample", "dnspod.tencentcloudapi.com", "dnspod", fixedNow.Unix(), payload)
	want := independentTC3("AKIDexample", "secretKeyExample", "dnspod.tencentcloudapi.com", fixedNow.Unix(), payload)
	if got != want {
		t.Fatalf("authorization\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(got, "Credential=AKIDexample/2026-11-30/dnspod/tc3_request,") {
		t.Errorf("credential scope wrong: %s", got)
	}
}

func TestDNSPod(t *testing.T) {
	const secretID, secretKey = "AKIDtestsecretid01", "dnspodSecretKey01"
	var host string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if ct := r.Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
			t.Errorf("Content-Type = %q", ct)
		}
		if v := r.Header.Get("X-TC-Version"); v != "2021-03-23" {
			t.Errorf("X-TC-Version = %q", v)
		}
		ts, _ := strconv.ParseInt(r.Header.Get("X-TC-Timestamp"), 10, 64)
		if ts != fixedNow.Unix() {
			t.Errorf("X-TC-Timestamp = %q", r.Header.Get("X-TC-Timestamp"))
		}
		if r.Host != host {
			t.Errorf("Host = %q, want %q", r.Host, host)
		}
		if got, want := r.Header.Get("Authorization"), independentTC3(secretID, secretKey, r.Host, ts, body); got != want {
			t.Errorf("Authorization\n got %s\nwant %s", got, want)
		}
		var in map[string]any
		if err := json.Unmarshal(body, &in); err != nil {
			t.Errorf("body: %v", err)
		}
		resp := func(v map[string]any) {
			v["RequestId"] = "req-1"
			writeJSON(w, 200, map[string]any{"Response": v})
		}
		switch action := r.Header.Get("X-TC-Action"); action {
		case "DescribeDomainList":
			if in["Type"] != "ALL" {
				t.Errorf("DescribeDomainList body = %v", in)
			}
			resp(map[string]any{
				"DomainCountInfo": map[string]any{"AllTotal": 1, "DomainTotal": 1},
				"DomainList":      []map[string]any{{"DomainId": 12345, "Name": "example.com"}},
			})
		case "DescribeRecordList":
			if in["Domain"] != "example.com" || in["Limit"] != float64(500) || in["Offset"] != float64(0) {
				t.Errorf("DescribeRecordList body = %v", in)
			}
			if in["SubDomain"] == "empty" {
				resp(map[string]any{"Error": map[string]any{"Code": "ResourceNotFound.NoDataOfRecord", "Message": "记录列表为空。"}})
				return
			}
			if in["SubDomain"] != "@" || in["RecordType"] != "CNAME" {
				t.Errorf("filters = %v", in)
			}
			resp(map[string]any{
				"RecordCountInfo": map[string]any{"TotalCount": 2, "ListCount": 2, "SubdomainCount": 2},
				"RecordList": []map[string]any{
					{"RecordId": 556507778, "Name": "@", "Type": "CNAME", "Value": "Target.Example.net.", "TTL": 600, "Line": "默认"},
					{"RecordId": 556507779, "Name": "@", "Type": "NS", "Value": "f1g1ns1.dnspod.net.", "TTL": 86400, "Line": "默认"},
				},
			})
		case "CreateRecord":
			want := map[string]any{"Domain": "example.com", "SubDomain": "@", "RecordType": "A", "RecordLine": "默认", "Value": "192.0.2.10", "TTL": float64(600)}
			for k, v := range want {
				if in[k] != v {
					t.Errorf("CreateRecord %s = %v, want %v", k, in[k], v)
				}
			}
			resp(map[string]any{"RecordId": 162})
		case "ModifyRecord":
			if in["RecordId"] != float64(162) || in["SubDomain"] != "www" || in["Value"] != "2001:db8::2" || in["RecordType"] != "AAAA" ||
				in["TTL"] != float64(300) || in["RecordLine"] != "默认" {
				t.Errorf("ModifyRecord body = %v", in)
			}
			resp(map[string]any{"RecordId": 162})
		case "DeleteRecord":
			if in["RecordId"] == float64(404) {
				resp(map[string]any{"Error": map[string]any{"Code": "AuthFailure.SignatureFailure", "Message": "bad signature for " + secretID}})
				return
			}
			if in["RecordId"] != float64(162) || in["Domain"] != "example.com" {
				t.Errorf("DeleteRecord body = %v", in)
			}
			resp(map[string]any{})
		default:
			t.Errorf("unexpected action %q", action)
		}
	}))
	defer srv.Close()
	host = strings.TrimPrefix(srv.URL, "http://")

	p, err := New(KindDNSPod, map[string]string{"secret_id": secretID, "secret_key": secretKey},
		Options{BaseURL: srv.URL, HTTPClient: srv.Client(), Now: fixedClock})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := p.Verify(ctx); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	z, err := p.FindZone(ctx, "www.example.com")
	if err != nil || z != (Zone{ID: "12345", Name: "example.com"}) {
		t.Fatalf("FindZone = %+v, %v", z, err)
	}
	recs, err := p.ListRecords(ctx, z, "example.com", "CNAME")
	if err != nil || len(recs) != 1 || recs[0] != (Record{ID: "556507778", Name: "example.com", Type: "CNAME", Content: "target.example.net", TTL: 600}) {
		t.Fatalf("ListRecords = %+v, %v", recs, err)
	}
	recs, err = p.ListRecords(ctx, z, "empty.example.com", "")
	if err != nil || len(recs) != 0 {
		t.Fatalf("ListRecords(empty) = %+v, %v", recs, err)
	}
	rec, err := p.CreateRecord(ctx, z, Record{Name: "example.com", Type: "A", Content: "192.0.2.10"})
	if err != nil || rec.ID != "162" || rec.TTL != 600 {
		t.Fatalf("CreateRecord = %+v, %v", rec, err)
	}
	rec, err = p.UpdateRecord(ctx, z, Record{ID: "162", Name: "www.example.com", Type: "AAAA", Content: "2001:db8::2", TTL: 300})
	if err != nil || rec.ID != "162" {
		t.Fatalf("UpdateRecord = %+v, %v", rec, err)
	}
	if _, err := p.UpdateRecord(ctx, z, Record{ID: "abc", Name: "www.example.com", Type: "A", Content: "192.0.2.1"}); !errors.Is(err, ErrInvalidRecord) {
		t.Errorf("non-numeric ID err = %v", err)
	}
	if err := p.DeleteRecord(ctx, z, "162"); err != nil {
		t.Fatalf("DeleteRecord: %v", err)
	}
	err = p.DeleteRecord(ctx, z, "404")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "AuthFailure.SignatureFailure" {
		t.Fatalf("DeleteRecord(404) err = %v", err)
	}
	assertNoSecrets(t, err, secretID, secretKey)
}
