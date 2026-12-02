// Package warp adds Cloudflare WARP as an outbound on a server: the panel
// registers a free WARP account for the server (an X25519 key pair; the
// private key never leaves the panel and the agent), keeps its id and token
// encrypted, and creates a WireGuard outbound (tag "warp") on that server.
// Routing rules can then send traffic out through WARP — for example Google
// and Meta, so their services see a Cloudflare address instead of the
// server's ("防止送中"). WARP+ is an optional license key.
package warp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"mahiru/pkg/safehttp"
)

// API is Cloudflare's WARP client API.
var API = "https://api.cloudflareclient.com/v0a2158"

// Registration is what a new WARP account gives the WireGuard outbound.
type Registration struct {
	ID            string
	Token         string
	AccountType   string
	PeerPublicKey string
	Endpoint      string // host or IP (port 2408)
	AddrV4        string
	AddrV6        string
	Reserved      []int
}

type regResponse struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	Account struct {
		AccountType string `json:"account_type"`
	} `json:"account"`
	Config struct {
		ClientID string `json:"client_id"`
		Peers    []struct {
			PublicKey string `json:"public_key"`
			Endpoint  struct {
				V4   string `json:"v4"`
				Host string `json:"host"`
			} `json:"endpoint"`
		} `json:"peers"`
		Interface struct {
			Addresses struct {
				V4 string `json:"v4"`
				V6 string `json:"v6"`
			} `json:"addresses"`
		} `json:"interface"`
	} `json:"config"`
}

type client struct{ hc *safehttp.Client }

func newClient() *client {
	return &client{hc: safehttp.New(safehttp.Options{Timeout: 30 * time.Second, MaxBodyBytes: 1 << 20})}
}

func (c *client) do(ctx context.Context, method, path, token string, body any, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, API+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("User-Agent", "okhttp/3.12.1")
	req.Header.Set("CF-Client-Version", "a-6.30-3596")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := safehttp.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return fmt.Errorf("WARP registration API (Cloudflare) answered HTTP %d %s", resp.StatusCode, msg)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// register creates a WARP account for the public key.
func (c *client) register(ctx context.Context, publicKey string) (*Registration, error) {
	var r regResponse
	body := map[string]any{
		"key": publicKey, "install_id": "", "fcm_token": "", "tos": time.Now().UTC().Format(time.RFC3339Nano),
		"model": "PC", "type": "Android", "locale": "en_US",
	}
	if err := c.do(ctx, http.MethodPost, "/reg", "", body, &r); err != nil {
		return nil, err
	}
	if r.ID == "" || r.Token == "" || len(r.Config.Peers) == 0 || r.Config.Interface.Addresses.V4 == "" {
		return nil, errors.New("incomplete WARP registration from Cloudflare")
	}
	p := r.Config.Peers[0]
	reg := &Registration{ID: r.ID, Token: r.Token, AccountType: r.Account.AccountType, PeerPublicKey: p.PublicKey,
		AddrV4: r.Config.Interface.Addresses.V4, AddrV6: r.Config.Interface.Addresses.V6, Endpoint: "engage.cloudflareclient.com"}
	// the v4 endpoint ("162.159.192.1:0") avoids a DNS lookup on the server
	if h, _, err := net.SplitHostPort(p.Endpoint.V4); err == nil && net.ParseIP(h) != nil {
		reg.Endpoint = h
	}
	// client_id: the 3 "reserved" bytes WARP expects in every WireGuard header
	if b, err := base64.StdEncoding.DecodeString(r.Config.ClientID); err == nil && len(b) == 3 {
		reg.Reserved = []int{int(b[0]), int(b[1]), int(b[2])}
	}
	return reg, nil
}

// setLicense applies a WARP+ key and returns the resulting account type.
func (c *client) setLicense(ctx context.Context, id, token, license string) (string, error) {
	if err := c.do(ctx, http.MethodPut, "/reg/"+id+"/account", token, map[string]string{"license": license}, nil); err != nil {
		return "", err
	}
	var acc struct {
		AccountType string `json:"account_type"`
	}
	if err := c.do(ctx, http.MethodGet, "/reg/"+id+"/account", token, nil, &acc); err != nil {
		return "", err
	}
	return acc.AccountType, nil
}

// deregister deletes the WARP account.
func (c *client) deregister(ctx context.Context, id, token string) error {
	return c.do(ctx, http.MethodDelete, "/reg/"+id, token, nil, nil)
}
