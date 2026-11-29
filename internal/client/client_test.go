package client_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egor-kardash/webhook-delivery-service/internal/client"
	"github.com/egor-kardash/webhook-delivery-service/internal/domain"
	"github.com/egor-kardash/webhook-delivery-service/internal/signature"
)

func TestSendSignsRequest(t *testing.T) {
	const secret = "SRJHT7YRQUTAAHEZJQMSKGHCY4"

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

	c, err := client.New(client.Options{Timeout: time.Second})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}

	job := domain.DeliveryJob{
		ID:        42,
		EventID:   7,
		EventType: "user.created",
		Payload:   []byte(`{"id":1}`),
		TargetURL: srv.URL,
		SecretKey: secret,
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
		secret,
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
