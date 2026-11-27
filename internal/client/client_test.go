package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const tok = "pirs_secretsecretsecretsecretsecretsecret"

func newC(h http.HandlerFunc) (*Client, func()) {
	s := httptest.NewServer(h)
	c := New(s.URL, tok, "test")
	c.RetryWait = time.Millisecond
	return c, s.Close
}

func TestErrorCodeBecomesEnglishAndNeverLeaksTheKey(t *testing.T) {
	c, stop := newC(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		_, _ = w.Write([]byte(`{"error":"read_only"}`))
	})
	defer stop()
	_, err := c.CreateServer(context.Background(), OrderRequest{Plan: "start", Months: 1}, "k")
	if err == nil || !strings.Contains(err.Error(), "read-only") || ErrorCode(err) != "read_only" {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(err.Error(), tok) {
		t.Fatal("the key leaked into an error")
	}
}

func TestNetworkErrorDoesNotLeakTheKey(t *testing.T) {
	c := New("http://127.0.0.1:1/api/v1", tok, "test")
	c.MaxRetries = 0
	_, err := c.Plans(context.Background())
	if err == nil || strings.Contains(err.Error(), tok) || !strings.Contains(err.Error(), "cannot reach") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGetRetriesOn5xxAndSendsBearer(t *testing.T) {
	var n int32
	c, stop := newC(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			t.Error("no bearer")
		}
		if atomic.AddInt32(&n, 1) < 3 {
			w.WriteHeader(502)
			return
		}
		_, _ = w.Write([]byte(`{"id":"s1","status":"run","cpu":2.0,"disk":"2x960 GB"}`))
	})
	defer stop()
	s, err := c.GetServer(context.Background(), "s1")
	if err != nil || s.ID != "s1" || n != 3 || s.CPU != 2 || s.Disk != 0 {
		t.Fatalf("got %+v, %v after %d calls", s, err, n)
	}
}

func TestOrderRetriesOnlyWithIdempotencyKey(t *testing.T) {
	var n int32
	var keys []string
	c, stop := newC(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if atomic.AddInt32(&n, 1) < 2 {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte(`{"id":"s1"}`))
	})
	defer stop()
	if _, err := c.CreateServer(context.Background(), OrderRequest{Plan: "start", Months: 1}, "tf-1"); err != nil || n != 2 || keys[0] != "tf-1" || keys[1] != "tf-1" {
		t.Fatalf("with key: %v %d %v", err, n, keys)
	}
	n = 0
	if _, err := c.CreateServer(context.Background(), OrderRequest{Plan: "start", Months: 1}, ""); err == nil || n != 1 {
		t.Fatalf("without a key a 503 must not be retried: %v %d", err, n)
	}
}

func TestOrderWithoutIDIsAnError(t *testing.T) {
	c, stop := newC(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"payment_id":"p1","pay_url":"x"}`))
	})
	defer stop()
	if _, err := c.CreateServer(context.Background(), OrderRequest{Plan: "start", Months: 1}, "k"); err == nil || !strings.Contains(err.Error(), "no server id") {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestSSHKeyListAcceptsBothShapes(t *testing.T) {
	for _, body := range []string{`[{"id":1,"name":"a"}]`, `{"keys":[{"id":1,"name":"a"}]}`} {
		body := body
		c, stop := newC(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
		k, err := c.ListSSHKeys(context.Background())
		stop()
		if err != nil || len(k) != 1 || k[0].ID != 1 {
			t.Fatalf("%s: %v %v", body, k, err)
		}
	}
}
