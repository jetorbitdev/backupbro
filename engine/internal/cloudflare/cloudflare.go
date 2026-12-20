// Package cloudflare is a small client for the parts of the Cloudflare API
// BackupBro needs to set up an R2 destination from a one-time setup token:
// accounts, R2 buckets, bucket lock rules, and account-owned API tokens.
// The setup token is held in memory for one request and never stored.
package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the Cloudflare API v4 root.
const DefaultBaseURL = "https://api.cloudflare.com/client/v4"

// Client calls the Cloudflare API with a bearer token.
type Client struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
}

// New returns a client for the public API.
func New(token string) *Client {
	return &Client{Token: strings.TrimSpace(token), BaseURL: DefaultBaseURL, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// APIError is a failed Cloudflare API call.
type APIError struct {
	Status  int
	Code    int
	Message string
}

func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("Cloudflare menolak permintaan: %s (kode %d)", e.Message, e.Code)
	}
	return fmt.Sprintf("Cloudflare menolak permintaan: %s (HTTP %d)", e.Message, e.Status)
}

// Unauthorized reports whether the token is invalid or lacks a permission.
func (e *APIError) Unauthorized() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden || e.Code == 10000 || e.Code == 9109
}

type envelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo struct {
		Cursor     string `json:"cursor"`
		Page       int    `json:"page"`
		TotalPages int    `json:"total_pages"`
	} `json:"result_info"`
}

// do performs one call. jurisdiction sets cf-r2-jurisdiction when not default.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, jurisdiction string, body, out any) (*envelope, error) {
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if jurisdiction != "" && jurisdiction != "default" {
		req.Header.Set("cf-r2-jurisdiction", jurisdiction)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("API Cloudflare tidak bisa dihubungi: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, &APIError{Status: resp.StatusCode, Message: "jawaban API tidak terbaca"}
	}
	if resp.StatusCode >= 300 || !env.Success {
		e := &APIError{Status: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
		if len(env.Errors) > 0 {
			e.Code, e.Message = env.Errors[0].Code, env.Errors[0].Message
		}
		return nil, e
	}
	if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return nil, fmt.Errorf("jawaban API Cloudflare tidak terbaca: %v", err)
		}
	}
	return &env, nil
}

// Account is a Cloudflare account the token can reach.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Accounts lists the accounts visible to the token (first 50).
func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	var out []Account
	_, err := c.do(ctx, http.MethodGet, "/accounts", url.Values{"per_page": {"50"}}, "", nil, &out)
	if out == nil {
		out = []Account{} // JSON [] for the panel, never null
	}
	return out, err
}

// Bucket is an R2 bucket.
type Bucket struct {
	Name         string `json:"name"`
	CreationDate string `json:"creation_date,omitempty"`
	Location     string `json:"location,omitempty"`
	Jurisdiction string `json:"jurisdiction,omitempty"`
}

// Buckets lists all R2 buckets of an account in one jurisdiction.
func (c *Client) Buckets(ctx context.Context, account, jurisdiction string) ([]Bucket, error) {
	all := []Bucket{} // an account without buckets is JSON [], never null
	cursor := ""
	for range 20 {
		q := url.Values{"per_page": {"1000"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var res struct {
			Buckets []Bucket `json:"buckets"`
		}
		env, err := c.do(ctx, http.MethodGet, "/accounts/"+url.PathEscape(account)+"/r2/buckets", q, jurisdiction, nil, &res)
		if err != nil {
			return nil, err
		}
		all = append(all, res.Buckets...)
		if env.ResultInfo.Cursor == "" || env.ResultInfo.Cursor == cursor || len(res.Buckets) == 0 {
			break
		}
		cursor = env.ResultInfo.Cursor
	}
	return all, nil
}

// CreateBucket creates an R2 bucket. locationHint may be empty.
func (c *Client) CreateBucket(ctx context.Context, account, jurisdiction, name, locationHint string) (Bucket, error) {
	body := map[string]string{"name": name}
	if locationHint != "" {
		body["locationHint"] = locationHint
	}
	var b Bucket
	_, err := c.do(ctx, http.MethodPost, "/accounts/"+url.PathEscape(account)+"/r2/buckets", nil, jurisdiction, body, &b)
	return b, err
}

// LockRule is one R2 bucket lock rule.
type LockRule struct {
	ID        string        `json:"id"`
	Enabled   bool          `json:"enabled"`
	Prefix    string        `json:"prefix,omitempty"`
	Condition LockCondition `json:"condition"`
}

// LockCondition is Age (maxAgeSeconds), Date (date) or Indefinite.
type LockCondition struct {
	Type          string `json:"type"`
	MaxAgeSeconds int64  `json:"maxAgeSeconds,omitempty"`
	Date          string `json:"date,omitempty"`
}

func lockPath(account, bucket string) string {
	return "/accounts/" + url.PathEscape(account) + "/r2/buckets/" + url.PathEscape(bucket) + "/lock"
}

// LockRules returns the bucket's current lock rules.
func (c *Client) LockRules(ctx context.Context, account, jurisdiction, bucket string) ([]LockRule, error) {
	var res struct {
		Rules []LockRule `json:"rules"`
	}
	_, err := c.do(ctx, http.MethodGet, lockPath(account, bucket), nil, jurisdiction, nil, &res)
	return res.Rules, err
}

// PutLockRules replaces all lock rules of the bucket.
func (c *Client) PutLockRules(ctx context.Context, account, jurisdiction, bucket string, rules []LockRule) error {
	if rules == nil {
		rules = []LockRule{}
	}
	_, err := c.do(ctx, http.MethodPut, lockPath(account, bucket), nil, jurisdiction, map[string]any{"rules": rules}, nil)
	return err
}

// PermissionGroup is an API token permission group.
type PermissionGroup struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

// PermissionGroupID finds the id of the named permission group that applies
// to the given scope (for example com.cloudflare.edge.r2.bucket).
func (c *Client) PermissionGroupID(ctx context.Context, account, name, scope string) (string, error) {
	var groups []PermissionGroup
	if _, err := c.do(ctx, http.MethodGet, "/accounts/"+url.PathEscape(account)+"/tokens/permission_groups", url.Values{"name": {name}}, "", nil, &groups); err != nil {
		return "", err
	}
	for _, g := range groups {
		if !strings.EqualFold(g.Name, name) {
			continue
		}
		if scope == "" {
			return g.ID, nil
		}
		for _, s := range g.Scopes {
			if s == scope {
				return g.ID, nil
			}
		}
	}
	return "", fmt.Errorf("permission %q tidak ditemukan di akun Cloudflare ini", name)
}

// Policy is one API token policy.
type Policy struct {
	Effect           string            `json:"effect"`
	Resources        map[string]string `json:"resources"`
	PermissionGroups []struct {
		ID string `json:"id"`
	} `json:"permission_groups"`
}

// NewPolicy returns an allow policy for the given permission group ids.
func NewPolicy(resources map[string]string, groupIDs ...string) Policy {
	p := Policy{Effect: "allow", Resources: resources}
	for _, id := range groupIDs {
		p.PermissionGroups = append(p.PermissionGroups, struct {
			ID string `json:"id"`
		}{id})
	}
	return p
}

// Token is a newly created API token. Value is only returned once.
type Token struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// CreateAccountToken creates an account-owned API token.
func (c *Client) CreateAccountToken(ctx context.Context, account, name string, policies []Policy) (Token, error) {
	var t Token
	_, err := c.do(ctx, http.MethodPost, "/accounts/"+url.PathEscape(account)+"/tokens", nil, "", map[string]any{"name": name, "policies": policies}, &t)
	if err == nil && (t.ID == "" || t.Value == "") {
		err = fmt.Errorf("Cloudflare tidak mengembalikan token baru")
	}
	return t, err
}
