package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// mockAPI is a small stateful imitation of the PIRS API v1 used by the unit tests.
type mockAPI struct {
	mu          sync.Mutex
	t           *testing.T
	token       string
	balance     int
	servers     map[string]map[string]any
	reads       map[string]int // status polls per server
	readyAfter  int            // GETs of a new server before it is "run"; <0: never
	next        int
	idem        map[string]map[string]any
	keys        []map[string]any
	nextKey     int
	noKeyRoutes bool
	log         []string
	posts       int
	projects    []map[string]any
	nextProject int
	firewalls   map[string]map[string]any
	resurrect   bool // the first delete answers ok but the server stays (the real API does this for a server still being created)
	sshClosed   bool // the next firewall PUT that does not confirm answers ssh_closed
	srv         *httptest.Server
}

func newMock(t *testing.T) *mockAPI {
	m := &mockAPI{t: t, token: "pirs_unittesttokenunittesttokenunittest", balance: 100000, servers: map[string]map[string]any{}, reads: map[string]int{},
		readyAfter: 1, idem: map[string]map[string]any{}, nextKey: 1, nextProject: 1, firewalls: map[string]map[string]any{}}
	m.srv = httptest.NewServer(http.HandlerFunc(m.handle))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockAPI) fail(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func (m *mockAPI) ok(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mockAPI) public(s map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range s {
		out[k] = v
	}
	return out
}

func (m *mockAPI) handle(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.log = append(m.log, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer "+m.token {
		m.fail(w, 401, "auth")
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	switch {
	case r.Method == "GET" && p == "/plans":
		m.ok(w, map[string]any{"currency": "RUB", "units": "rubles", "systems": map[string]string{"ubuntu": "Ubuntu 24.04", "debian": "Debian 12"},
			"plans": []any{
				map[string]any{"id": "start", "line": "regular", "name": "Start", "cpu": 2, "ram_gb": 2, "disk_gb": 40, "port_mbit": 1000, "terms": []int{1, 3, 12},
					"regions": map[string]any{"de": map[string]any{"name": "Germany", "price_month": 690, "traffic_tb_month": nil, "in_stock": true},
						"fr": map[string]any{"name": "France", "price_month": 369, "traffic_tb_month": 20, "in_stock": false}}},
				map[string]any{"id": "c500", "line": "channel", "name": "Channel 500", "cpu": 1, "ram_gb": 1, "disk_gb": "2x960 GB", "port_mbit": 500, "terms": []int{1},
					"regions": map[string]any{"de": map[string]any{"name": "Germany", "price_month": 649, "traffic_tb_month": nil, "in_stock": true}}},
			}})
	case r.Method == "GET" && p == "/servers":
		servers := []map[string]any{}
		for _, s := range m.servers {
			servers = append(servers, m.public(s))
		}
		m.ok(w, map[string]any{"servers": servers})
	case r.Method == "POST" && p == "/servers":
		m.posts++
		if k := r.Header.Get("Idempotency-Key"); k != "" {
			if again, ok := m.idem[k]; ok {
				m.ok(w, again)
				return
			}
		}
		if m.balance < 690 {
			m.fail(w, 400, "not_enough_balance")
			return
		}
		if body["plan"] != "start" {
			m.fail(w, 400, "bad_order")
			return
		}
		m.balance -= 690
		m.next++
		id := fmt.Sprintf("srv%04d", m.next)
		name, _ := body["name"].(string)
		if name == "" {
			name = fmt.Sprintf("server-%d", m.next)
		}
		osk, _ := body["os"].(string)
		if osk == "" {
			osk = "ubuntu"
		}
		region, _ := body["region"].(string)
		if region == "" {
			region = "de"
		}
		s := map[string]any{"id": id, "name": name, "plan": "start", "plan_name": "Start", "cpu": 2, "ram": 2, "disk": 40, "os": osk, "os_name": osk,
			"ip": "203.0.113.10", "status": "create", "created": "2026-11-27T10:00:00Z", "paid_until": "2026-12-27T10:00:00Z", "auto_renew": true,
			"price": 690, "suspend_reason": nil, "region": region, "subdomain": nil, "project": nil, "tags": []any{}}
		if pid, ok := body["project_id"].(float64); ok && pid > 0 {
			pr := m.project(int(pid))
			if pr == nil {
				m.fail(w, 404, "bad_project")
				return
			}
			s["project"] = map[string]any{"id": pr["id"], "name": pr["name"], "color": pr["color"]}
		}
		if t, ok := body["tags"].([]any); ok {
			s["tags"] = t
		}
		m.servers[id] = s
		if k := r.Header.Get("Idempotency-Key"); k != "" {
			m.idem[k] = m.public(s)
		}
		m.ok(w, m.public(s))
	case p == "/projects" && r.Method == "GET":
		m.ok(w, map[string]any{"projects": m.projects, "colors": []string{"blue", "green"}})
	case p == "/projects" && r.Method == "POST":
		for _, pr := range m.projects {
			if strings.EqualFold(pr["name"].(string), body["name"].(string)) {
				m.fail(w, 409, "project_exists")
				return
			}
		}
		pr := map[string]any{"id": m.nextProject, "name": body["name"], "color": nil, "created": "2026-11-27T10:00:00Z", "servers": 0}
		if c, ok := body["color"].(string); ok && c != "" {
			pr["color"] = c
		}
		m.nextProject++
		m.projects = append(m.projects, pr)
		m.ok(w, pr)
	case strings.HasPrefix(p, "/projects/"):
		var id int
		_, _ = fmt.Sscan(strings.TrimPrefix(p, "/projects/"), &id)
		pr := m.project(id)
		if pr == nil {
			m.fail(w, 404, "not_found")
			return
		}
		if r.Method == "PATCH" {
			pr["name"] = body["name"]
			if c, _ := body["color"].(string); c == "" {
				pr["color"] = nil
			} else {
				pr["color"] = c
			}
			m.ok(w, pr)
		} else {
			for i, x := range m.projects {
				if x["id"] == pr["id"] {
					m.projects = append(m.projects[:i], m.projects[i+1:]...)
				}
			}
			for _, s := range m.servers {
				if sp, ok := s["project"].(map[string]any); ok && sp["id"] == pr["id"] {
					s["project"] = nil
				}
			}
			m.ok(w, map[string]bool{"ok": true})
		}
	case p == "/tags":
		counts := map[string]int{}
		for _, s := range m.servers {
			for _, t := range s["tags"].([]any) {
				counts[t.(string)]++
			}
		}
		out := []any{}
		for t, n := range counts {
			out = append(out, map[string]any{"tag": t, "servers": n})
		}
		m.ok(w, map[string]any{"tags": out})
	case strings.HasPrefix(p, "/servers/") && strings.HasSuffix(p, "/firewall"):
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/servers/"), "/firewall")
		if _, ok := m.servers[id]; !ok {
			m.fail(w, 404, "not_found")
			return
		}
		if r.Method == "PUT" {
			if m.sshClosed && body["confirm"] != true {
				m.fail(w, 409, "ssh_closed")
				return
			}
			m.firewalls[id] = map[string]any{"policy": body["policy"], "rules": body["rules"], "ping": body["ping"]}
		}
		fw, ok := m.firewalls[id]
		if !ok {
			fw = map[string]any{"policy": "open", "rules": []any{}, "ping": true}
		}
		m.ok(w, map[string]any{"available": true, "policy": fw["policy"], "rules": fw["rules"], "ping": fw["ping"], "state": "applied"})
	case strings.HasPrefix(p, "/servers/"):
		id := strings.TrimPrefix(p, "/servers/")
		s, ok := m.servers[id]
		if !ok {
			m.fail(w, 404, "not_found")
			return
		}
		switch r.Method {
		case "GET":
			m.reads[id]++
			if s["status"] == "create" && m.readyAfter >= 0 && m.reads[id] > m.readyAfter {
				s["status"] = "run"
			}
			m.ok(w, m.public(s))
		case "PATCH":
			if v, ok := body["name"].(string); ok {
				s["name"] = v
			}
			if v, ok := body["auto_renew"].(bool); ok {
				s["auto_renew"] = v
			}
			if v, ok := body["project_id"].(float64); ok {
				if v == 0 {
					s["project"] = nil
				} else if pr := m.project(int(v)); pr != nil {
					s["project"] = map[string]any{"id": pr["id"], "name": pr["name"], "color": pr["color"]}
				} else {
					m.fail(w, 404, "bad_project")
					return
				}
			}
			if v, ok := body["tags"].([]any); ok {
				s["tags"] = v
			}
			m.ok(w, m.public(s))
		case "DELETE":
			if m.resurrect {
				m.resurrect = false
				m.ok(w, map[string]bool{"ok": true})
				return
			}
			delete(m.servers, id)
			m.ok(w, map[string]bool{"ok": true})
		}
	case p == "/ssh-keys" || strings.HasPrefix(p, "/ssh-keys/"):
		if m.noKeyRoutes {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"detail":"Not Found"}`))
			return
		}
		switch {
		case r.Method == "GET":
			m.ok(w, m.keys)
		case r.Method == "POST":
			pk, _ := body["public_key"].(string)
			if strings.Contains(pk, "bad") {
				m.fail(w, 400, "bad_key")
				return
			}
			k := map[string]any{"id": m.nextKey, "name": body["name"], "fingerprint": fmt.Sprintf("SHA256:fp%d", m.nextKey), "created": "2026-11-27T10:00:00Z"}
			m.nextKey++
			m.keys = append(m.keys, k)
			m.ok(w, k)
		case r.Method == "DELETE":
			id := strings.TrimPrefix(p, "/ssh-keys/")
			for i, k := range m.keys {
				if fmt.Sprint(k["id"]) == id {
					m.keys = append(m.keys[:i], m.keys[i+1:]...)
					break
				}
			}
			m.ok(w, map[string]bool{"ok": true})
		}
	default:
		m.fail(w, 404, "not_found")
	}
}

func (m *mockAPI) project(id int) map[string]any {
	for _, p := range m.projects {
		if p["id"] == id {
			return p
		}
	}
	return nil
}

func (m *mockAPI) endpoint() string { return m.srv.URL + "/api/v1" }

func (m *mockAPI) count(prefix string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, l := range m.log {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}
