package receiver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egor-kardash/webhook-delivery-service/internal/signature"
)

const (
	testSecret = "SRJHT7YRQUTAAHEZJQMSKGHCY4"

	headerEventID    = "X-Event-ID"
	headerDeliveryID = "X-Delivery-ID"
)

func newTestHandler(t *testing.T, now time.Time) *Handler {
	t.Helper()

	h, err := New(testSecret, 5*time.Minute)
	if err != nil {
		t.Fatalf("receiver.New: %v", err)
	}
	h.now = func() time.Time { return now }

	return h
}

func newSignedRequest(t *testing.T, secret string, timestamp time.Time, body string) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hook", strings.NewReader(body))
	req.Header.Set(headerEventID, "7")
	req.Header.Set(headerDeliveryID, "42")
	req.Header.Set(signature.Header, signature.Sign(secret, timestamp, []byte(body)))

	return req
}

func TestHandlerAcceptsValidSignature(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	h := newTestHandler(t, now)

	req := newSignedRequest(t, testSecret, now, `{"id":1}`)
	rr := httptest.NewRecorder()

	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %q", rr.Code, http.StatusOK, rr.Body.String())
	}
}

func TestHandlerRejectsInvalidRequests(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	h := newTestHandler(t, now)

	cases := []struct {
		name       string
		prepare    func(*http.Request)
		wantStatus int
	}{
		{
			name: "invalid signature",
			prepare: func(req *http.Request) {
				req.Header.Set(signature.Header, signature.Sign("wrong-secret", now, []byte(`{"id":1}`)))
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "expired timestamp",
			prepare: func(req *http.Request) {
				req.Header.Set(
					signature.Header,
					signature.Sign(testSecret, now.Add(-6*time.Minute), []byte(`{"id":1}`)),
				)
			},
			wantStatus: http.StatusUnauthorized,
		},
		{
			name: "malformed signature",
			prepare: func(req *http.Request) {
				req.Header.Set(signature.Header, "garbage")
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "missing X-Event-ID",
			prepare: func(req *http.Request) {
				req.Header.Del(headerEventID)
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "missing X-Delivery-ID",
			prepare: func(req *http.Request) {
				req.Header.Del(headerDeliveryID)
			},
			wantStatus: http.StatusBadRequest,
		},
		{
			name: "missing X-Signature",
			prepare: func(req *http.Request) {
				req.Header.Del(signature.Header)
			},
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := newSignedRequest(t, testSecret, now, `{"id":1}`)
			tc.prepare(req)

			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)

			if rr.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rr.Code, tc.wantStatus)
			}
		})
	}
}
