package signature_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egor-kardash/webhook-delivery-service/internal/signature"
)

func TestSignAndVerify(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	body := []byte(`{"id":1}`)

	header := signature.Sign("secret", now, body)
	if !strings.HasPrefix(header, "t=1700000000,v1=") {
		t.Fatalf("header = %q, want t=1700000000,v1=...", header)
	}

	if err := signature.Verify("secret", header, body, now, 5*time.Minute); err != nil {
		t.Fatalf("signature.Verify: %v", err)
	}
}

func TestVerifyRejects(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	body := []byte(`{"id":1}`)
	valid := signature.Sign("secret", now, body)

	cases := []struct {
		name    string
		secret  string
		header  string
		body    []byte
		now     time.Time
		wantErr error
	}{
		{
			name:    "wrong secret",
			secret:  "other",
			header:  valid,
			body:    body,
			now:     now,
			wantErr: signature.ErrInvalidSignature,
		},
		{
			name:    "changed body",
			secret:  "secret",
			header:  valid,
			body:    []byte(`{"id":2}`),
			now:     now,
			wantErr: signature.ErrInvalidSignature,
		},
		{
			name:    "expired",
			secret:  "secret",
			header:  valid,
			body:    body,
			now:     now.Add(6 * time.Minute),
			wantErr: signature.ErrExpiredSignature,
		},
		{
			name:    "future",
			secret:  "secret",
			header:  valid,
			body:    body,
			now:     now.Add(-6 * time.Minute),
			wantErr: signature.ErrExpiredSignature,
		},
		{
			name:    "malformed",
			secret:  "secret",
			header:  "garbage",
			body:    body,
			now:     now,
			wantErr: signature.ErrMalformedSignature,
		},
		{
			name:    "invalid hex",
			secret:  "secret",
			header:  "t=1700000000,v1=zz",
			body:    body,
			now:     now,
			wantErr: signature.ErrMalformedSignature,
		},
		{
			name:    "missing v1",
			secret:  "secret",
			header:  "t=1700000000",
			body:    body,
			now:     now,
			wantErr: signature.ErrMalformedSignature,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := signature.Verify(tc.secret, tc.header, tc.body, tc.now, 5*time.Minute)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("signature.Verify error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
