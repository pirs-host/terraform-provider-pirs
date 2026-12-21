// Package client is a small client of the PIRS public API v1 (https://pirs.host/api/v1).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultEndpoint = "https://pirs.host/api/v1"

// Client talks to the API with a Bearer key. The key is never logged or put into errors.
type Client struct {
	Endpoint   string
	Token      string
	UserAgent  string
	HTTP       *http.Client
	MaxRetries int           // extra attempts after a network error, 429 or 5xx (reads, and writes that carry an Idempotency-Key)
	RetryWait  time.Duration // base wait between attempts (doubles)
}

func New(endpoint, token, userAgent string) *Client {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{
		Endpoint:   strings.TrimRight(endpoint, "/"),
		Token:      token,
		UserAgent:  userAgent,
		HTTP:       &http.Client{Timeout: 60 * time.Second},
		MaxRetries: 3,
		RetryWait:  time.Second,
	}
}

// APIError is an error answer of the API: {"error": code} with an HTTP status.
type APIError struct {
	Status int
	Code   string
	Method string
	Path   string
}

var messages = map[string]string{
	"auth":                 "the API key was not accepted (wrong, revoked, or the account is blocked); create a new key in the PIRS panel, API, Keys",
	"read_only":            "this API key is read-only; create a key with full access to create, change or delete resources",
	"forbidden_role":       "the team member who created this key may not do this; use a key of the account owner or a member with a wider role",
	"too_many":             "rate limit reached (30 changes or 240 reads per minute per key); retry later",
	"not_found":            "not found",
	"bad_plan":             "unknown plan or plan not available for this order; see the pirs_plans data source",
	"bad_order":            "the order was refused: check plan, months, os and region against the pirs_plans data source",
	"sold_out":             "sold out: no capacity or no free IP address for this plan and region right now; try another region or later",
	"no_free_ip":           "no free IP address on the hosts of this region right now; try another region or later",
	"not_enough_balance":   "not enough money on the PIRS balance; top it up in the panel (the API pays from the balance only)",
	"busy":                 "the server is busy with another operation; retry in a minute",
	"suspended":            "the server is suspended (for example after an abuse complaint); contact PIRS support",
	"preorder":             "sales are closed for now (pre-order mode)",
	"idempotency_conflict": "the same Idempotency-Key was already used with a different order",
	"reseller_only":        "client_id is available to approved resellers only",
	"bad_key":              "the SSH public key is not valid (use one line: type, key, optional comment)",
	"key_exists":           "an SSH key with the same fingerprint already exists in the account",
	"too_many_keys":        "limit reached: at most 20 SSH keys (or API keys) per account",
	"ssh_closed":           "the firewall would close SSH (port 22) for everyone or for the address of this request; set confirm_ssh_close = true if that is intended",
	"firewall_unavailable": "this server has no firewall: only cloud servers on PIRS hosts have one",
	"bad_project":          "unknown project id (see the pirs_project resource)",
	"bad_project_name":     "the project name is empty or not valid (1 to 40 printable characters)",
	"bad_color":            "unknown project colour",
	"project_exists":       "a project with this name already exists (names are compared without case)",
	"too_many_projects":    "limit reached: at most 50 projects per account",
	"bad_tag":              "a tag is not valid (letters, digits, _ . : / - only)",
	"too_many_tags":        "at most 10 tags per server",
	"bad_ports":            "ports must look like 22, 80,443 or 8000-8100 (up to 10 items, 1 to 65535)",
	"bad_source":           "a source must be an IPv4 address or network such as 203.0.113.0/24",
	"ipv4_only":            "firewall sources must be IPv4",
	"bad_rule":             "a firewall rule is not valid",
	"bad_proto":            "the protocol must be tcp, udp or both",
	"bad_policy":           "the firewall policy must be open or allowlist",
	"too_many_rules":       "at most 40 firewall rules per server",
	"bad_request":          "the request was malformed",
}

func (e *APIError) Error() string {
	msg, ok := messages[e.Code]
	if !ok {
		msg = "the API returned an error"
	}
	return fmt.Sprintf("PIRS API: %s (%s %s: HTTP %d, error code %q)", msg, e.Method, e.Path, e.Status, e.Code)
}

// IsNotFound reports a 404 from the API.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// ErrorCode returns the API error code of err, or "".
func ErrorCode(err error) string {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return ""
}

func (c *Client) do(ctx context.Context, method, path string, in, out any, idemKey string) error {
	var payload []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		payload = b
	}
	retryable := method == http.MethodGet || method == http.MethodPut || idemKey != ""
	var last error
	for attempt := 0; ; attempt++ {
		var body io.Reader
		if payload != nil {
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.Endpoint+path, body)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Accept", "application/json")
		if c.UserAgent != "" {
			req.Header.Set("User-Agent", c.UserAgent)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if idemKey != "" {
			req.Header.Set("Idempotency-Key", idemKey)
		}
		resp, err := c.HTTP.Do(req)
		var wait time.Duration
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// never print the request (the key is in its headers): the transport error alone
			last = fmt.Errorf("PIRS API: cannot reach %s %s: %w", method, path, stripURL(err))
			wait = c.backoff(attempt)
		} else {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
			resp.Body.Close()
			if resp.StatusCode < 300 {
				if out != nil && len(data) > 0 {
					if err := json.Unmarshal(data, out); err != nil {
						return fmt.Errorf("PIRS API: unexpected answer of %s %s: %w", method, path, err)
					}
				}
				return nil
			}
			var e struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(data, &e)
			apiErr := &APIError{Status: resp.StatusCode, Code: e.Error, Method: method, Path: path}
			if resp.StatusCode != 429 && resp.StatusCode < 500 {
				return apiErr
			}
			last = apiErr
			wait = c.backoff(attempt)
			if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && ra > 0 && ra <= 60 {
				wait = time.Duration(ra) * time.Second
			}
		}
		if !retryable || attempt >= c.MaxRetries {
			return last
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (c *Client) backoff(attempt int) time.Duration {
	return time.Duration(float64(c.RetryWait) * math.Pow(2, float64(attempt)))
}

func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// ---- types

// Int reads a number the API may send as an integer, a float or a string (dedicated plans send disk as text).
type Int int64

func (i *Int) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		*i = 0
		return nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		*i = Int(math.Round(f))
		return nil
	}
	*i = 0 // free text such as "2×960 GB": not a number, shown as 0
	return nil
}

type Server struct {
	Networks      []Membership `json:"networks"`
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Plan          string       `json:"plan"`
	PlanName      string       `json:"plan_name"`
	CPU           Int          `json:"cpu"`
	RAM           Int          `json:"ram"`
	Disk          Int          `json:"disk"`
	OS            string       `json:"os"`
	OSName        string       `json:"os_name"`
	IP            string       `json:"ip"`
	Status        string       `json:"status"`
	Created       string       `json:"created"`
	PaidUntil     string       `json:"paid_until"`
	AutoRenew     bool         `json:"auto_renew"`
	Price         Int          `json:"price"`
	SuspendReason *string      `json:"suspend_reason"`
	Region        string       `json:"region"`
	Subdomain     *string      `json:"subdomain"`
	Project       *Project     `json:"project"`
	Tags          []string     `json:"tags"`
}

type Project struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Color   *string `json:"color"`
	Created string  `json:"created"`
	Servers int     `json:"servers"`
}

type Tag struct {
	Tag     string `json:"tag"`
	Servers int    `json:"servers"`
}

type FirewallRule struct {
	Proto   string   `json:"proto"`
	Ports   string   `json:"ports"`
	Sources []string `json:"sources"`
	Note    string   `json:"note"`
}

type Firewall struct {
	Available bool           `json:"available"`
	Reason    string         `json:"reason"`
	Policy    string         `json:"policy"`
	Rules     []FirewallRule `json:"rules"`
	Ping      bool           `json:"ping"`
	State     string         `json:"state"`
}

type OrderRequest struct {
	Plan      string   `json:"plan"`
	Months    int      `json:"months"`
	OS        string   `json:"os,omitempty"`
	Region    string   `json:"region,omitempty"`
	Name      string   `json:"name,omitempty"`
	ProjectID *int64   `json:"project_id,omitempty"`
	Tags      []string `json:"tags,omitempty"`
}

type RegionPrice struct {
	Name           string `json:"name"`
	PriceMonth     Int    `json:"price_month"`
	TrafficTBMonth *Int   `json:"traffic_tb_month"`
	InStock        bool   `json:"in_stock"`
}

type Plan struct {
	ID       string                 `json:"id"`
	Line     string                 `json:"line"`
	Name     string                 `json:"name"`
	CPU      Int                    `json:"cpu"`
	RAMGB    Int                    `json:"ram_gb"`
	DiskGB   Int                    `json:"disk_gb"`
	PortMbit Int                    `json:"port_mbit"`
	Terms    []int                  `json:"terms"`
	Regions  map[string]RegionPrice `json:"regions"`
}

type Plans struct {
	Currency string            `json:"currency"`
	Units    string            `json:"units"`
	Plans    []Plan            `json:"plans"`
	Systems  map[string]string `json:"systems"`
}

type SSHKey struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Created     string `json:"created"`
}

// ---- calls

func (c *Client) Plans(ctx context.Context) (*Plans, error) {
	var p Plans
	return &p, c.do(ctx, http.MethodGet, "/plans", nil, &p, "")
}

func (c *Client) GetServer(ctx context.Context, id string) (*Server, error) {
	var s Server
	return &s, c.do(ctx, http.MethodGet, "/servers/"+url.PathEscape(id), nil, &s, "")
}

// CreateServer orders a server and pays from the balance. idemKey makes a repeated call (after a lost answer) return the same server for 24 h.
func (c *Client) CreateServer(ctx context.Context, o OrderRequest, idemKey string) (*Server, error) {
	var s Server
	if err := c.do(ctx, http.MethodPost, "/servers", o, &s, idemKey); err != nil {
		return nil, err
	}
	if s.ID == "" {
		return nil, errors.New("PIRS API: the order was not completed (no server id in the answer); check the balance in the panel")
	}
	return &s, nil
}

// ServerPatch lists what to change; nil fields are left alone. ProjectID 0 takes the server out of its project, empty Tags removes the tags.
type ServerPatch struct {
	Name      *string
	AutoRenew *bool
	ProjectID *int64
	Tags      *[]string
}

func (c *Client) PatchServer(ctx context.Context, id string, p ServerPatch) (*Server, error) {
	name, autoRenew := p.Name, p.AutoRenew
	in := map[string]any{}
	if p.ProjectID != nil {
		in["project_id"] = *p.ProjectID
	}
	if p.Tags != nil {
		t := *p.Tags
		if t == nil {
			t = []string{}
		}
		in["tags"] = t
	}
	if name != nil {
		in["name"] = *name
	}
	if autoRenew != nil {
		in["auto_renew"] = *autoRenew
	}
	var s Server
	return &s, c.do(ctx, http.MethodPatch, "/servers/"+url.PathEscape(id), in, &s, "")
}

func (c *Client) DeleteServer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/servers/"+url.PathEscape(id), nil, nil, "")
}

// SSH keys. NOTE: API v1 has no SSH key endpoints yet (keys are managed by the panel's session API only). These
// calls use the natural shape /ssh-keys and fail with a clear error on a server that lacks it.

func (c *Client) ListSSHKeys(ctx context.Context) ([]SSHKey, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/ssh-keys", nil, &raw, ""); err != nil {
		return nil, err
	}
	var list []SSHKey // the panel's own list is a bare array; accept {"keys": [...]} too
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var wrapped struct {
		Keys []SSHKey `json:"keys"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, fmt.Errorf("PIRS API: unexpected answer of GET /ssh-keys: %w", err)
	}
	return wrapped.Keys, nil
}

func (c *Client) CreateSSHKey(ctx context.Context, name, publicKey string) (*SSHKey, error) {
	var k SSHKey
	return &k, c.do(ctx, http.MethodPost, "/ssh-keys", map[string]string{"name": name, "public_key": publicKey}, &k, "")
}

func (c *Client) DeleteSSHKey(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodDelete, "/ssh-keys/"+strconv.FormatInt(id, 10), nil, nil, "")
}

// ---- projects, tags, firewall

func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var out struct {
		Projects []Project `json:"projects"`
	}
	return out.Projects, c.do(ctx, http.MethodGet, "/projects", nil, &out, "")
}

func (c *Client) CreateProject(ctx context.Context, name, color string) (*Project, error) {
	in := map[string]string{"name": name}
	if color != "" {
		in["color"] = color
	}
	var p Project
	return &p, c.do(ctx, http.MethodPost, "/projects", in, &p, "")
}

// PatchProject changes name and colour; an empty colour removes it.
func (c *Client) PatchProject(ctx context.Context, id int64, name, color string) (*Project, error) {
	var p Project
	return &p, c.do(ctx, http.MethodPatch, "/projects/"+strconv.FormatInt(id, 10), map[string]string{"name": name, "color": color}, &p, "")
}

func (c *Client) DeleteProject(ctx context.Context, id int64) error {
	return c.do(ctx, http.MethodDelete, "/projects/"+strconv.FormatInt(id, 10), nil, nil, "")
}

func (c *Client) ListTags(ctx context.Context) ([]Tag, error) {
	var out struct {
		Tags []Tag `json:"tags"`
	}
	return out.Tags, c.do(ctx, http.MethodGet, "/tags", nil, &out, "")
}

func (c *Client) GetFirewall(ctx context.Context, serverID string) (*Firewall, error) {
	var f Firewall
	return &f, c.do(ctx, http.MethodGet, "/servers/"+url.PathEscape(serverID)+"/firewall", nil, &f, "")
}

// SetFirewall replaces the whole firewall; the call is idempotent, so it is retried like a read.
func (c *Client) SetFirewall(ctx context.Context, serverID string, f Firewall, confirm bool) (*Firewall, error) {
	if f.Rules == nil {
		f.Rules = []FirewallRule{}
	}
	for i := range f.Rules {
		if f.Rules[i].Sources == nil {
			f.Rules[i].Sources = []string{}
		}
	}
	in := map[string]any{"policy": f.Policy, "rules": f.Rules, "ping": f.Ping, "confirm": confirm}
	var out Firewall
	return &out, c.do(ctx, http.MethodPut, "/servers/"+url.PathEscape(serverID)+"/firewall", in, &out, "put")
}
