package client_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egor-kardash/webhook-delivery-service/internal/client"
	"github.com/egor-kardash/webhook-delivery-service/internal/domain"
	"github.com/egor-kardash/webhook-delivery-service/internal/signature"
)

const testSecret = "SRJHT7YRQUTAAHEZJQMSKGHCY4"

func TestSendSignsRequest(t *testing.T) {
	type captured struct {
		header http.Header
		body   []byte
	}
	capturedCh := make(chan captured, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body", http.StatusInternalServerError)
			return
		}

		capturedCh <- captured{header: r.Header.Clone(), body: body}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	c, err := client.New(client.Options{
		Timeout:             time.Second,
		AllowPrivateTargets: true,
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	job := domain.DeliveryJob{
		ID:        42,
		EventID:   7,
		EventType: "user.created",
		Payload:   []byte(`{"id":1}`),
		TargetURL: srv.URL,
		SecretKey: testSecret,
	}

	status, err := c.Send(t.Context(), job)
	if err != nil {
		t.Fatalf("client.Send: %v", err)
	}
	if status != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", status, http.StatusNoContent)
	}

	got := <-capturedCh
	if got.header.Get("X-Event-ID") != "7" {
		t.Errorf("X-Event-ID = %q, want %q", got.header.Get("X-Event-ID"), "7")
	}
	if got.header.Get("X-Delivery-ID") != "42" {
		t.Errorf("X-Delivery-ID = %q, want %q", got.header.Get("X-Delivery-ID"), "42")
	}
	if string(got.body) != `{"id":1}` {
		t.Errorf("body = %s, want %s", got.body, `{"id":1}`)
	}

	if err := signature.Verify(
		testSecret,
		got.header.Get(signature.Header),
		got.body,
		time.Now(),
		time.Minute,
	); err != nil {
		t.Errorf("signature.Verify: %v", err)
	}
}

func TestSendRejectsEmptySecret(t *testing.T) {
	c, err := client.New(client.Options{Timeout: time.Second})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	_, err = c.Send(t.Context(), domain.DeliveryJob{
		ID:        1,
		EventID:   2,
		EventType: "user.created",
		Payload:   []byte(`{}`),
		TargetURL: "https://example.com",
	})
	if !errors.Is(err, domain.ErrPermanentDelivery) {
		t.Errorf("client.Send error = %v, want %v", err, domain.ErrPermanentDelivery)
	}
}

func TestSendRejectsBlockedTarget(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)

	cases := []struct {
		name   string
		target func(string) string
	}{
		{
			name:   "IP literal",
			target: func(raw string) string { return raw },
		},
		{
			name: "hostname",
			target: func(raw string) string {
				return strings.Replace(raw, "127.0.0.1", "localhost", 1)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := client.New(client.Options{Timeout: time.Second})
			if err != nil {
				t.Fatalf("client.New: %v", err)
			}

			_, err = c.Send(t.Context(), domain.DeliveryJob{
				ID:        1,
				EventID:   2,
				EventType: "user.created",
				Payload:   []byte(`{}`),
				TargetURL: tc.target(srv.URL),
				SecretKey: testSecret,
			})
			if !errors.Is(err, domain.ErrPermanentDelivery) {
				t.Fatalf("client.Send error = %v, want %v", err, domain.ErrPermanentDelivery)
			}
			if hits.Load() != 0 {
				t.Errorf("target received %d requests, want 0", hits.Load())
			}
		})
	}
}

func TestSendDoesNotFollowRedirects(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	t.Cleanup(redirect.Close)

	c, err := client.New(client.Options{
		Timeout:             time.Second,
		AllowPrivateTargets: true,
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	status, err := c.Send(t.Context(), domain.DeliveryJob{
		ID:        1,
		EventID:   2,
		EventType: "user.created",
		Payload:   []byte(`{}`),
		TargetURL: redirect.URL,
		SecretKey: testSecret,
	})
	if err != nil {
		t.Fatalf("client.Send: %v", err)
	}
	if status != http.StatusFound {
		t.Errorf("status = %d, want %d", status, http.StatusFound)
	}
	if targetHits.Load() != 0 {
		t.Errorf("redirect target received %d requests, want 0", targetHits.Load())
	}
}

func TestSendTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	c, err := client.New(client.Options{
		Timeout:             20 * time.Millisecond,
		AllowPrivateTargets: true,
	})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	_, err = c.Send(t.Context(), domain.DeliveryJob{
		ID:        1,
		EventID:   2,
		EventType: "user.created",
		Payload:   []byte(`{}`),
		TargetURL: srv.URL,
		SecretKey: testSecret,
	})
	if err == nil {
		t.Fatal("client.Send error = nil, want timeout")
	}
}

func TestSendRejectsInvalidTarget(t *testing.T) {
	c, err := client.New(client.Options{Timeout: time.Second})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	cases := []struct {
		name   string
		target string
	}{
		{name: "ftp scheme", target: "ftp://example.com"},
		{name: "empty host", target: "http://"},
		{name: "credentials", target: "http://user:pass@example.com"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.Send(t.Context(), domain.DeliveryJob{
				ID:        1,
				EventID:   2,
				EventType: "user.created",
				Payload:   []byte(`{}`),
				TargetURL: tc.target,
				SecretKey: testSecret,
			})
			if !errors.Is(err, domain.ErrPermanentDelivery) {
				t.Errorf("client.Send error = %v, want %v", err, domain.ErrPermanentDelivery)
			}
		})
	}
}
