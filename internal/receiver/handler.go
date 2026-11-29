package receiver

import (
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/egor-kardash/webhook-delivery-service/internal/signature"
)

const maxBodyBytes = 1 << 20 // 1 MiB

type Handler struct {
	secret    string
	tolerance time.Duration
	now       func() time.Time
}

func New(secret string, tolerance time.Duration) (*Handler, error) {
	if secret == "" {
		return nil, errors.New("receiver secret is required")
	}
	if tolerance <= 0 {
		return nil, errors.New("signature tolerance must be greater than 0")
	}

	return &Handler{
		secret:    secret,
		tolerance: tolerance,
		now:       time.Now,
	}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if r.Header.Get("X-Event-ID") == "" ||
		r.Header.Get("X-Delivery-ID") == "" ||
		r.Header.Get(signature.Header) == "" {
		http.Error(w, "missing required headers", http.StatusBadRequest)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read request body", http.StatusBadRequest)
		return
	}

	if err := signature.Verify(
		h.secret,
		r.Header.Get(signature.Header),
		body,
		h.now(),
		h.tolerance,
	); err != nil {
		switch {
		case errors.Is(err, signature.ErrMalformedSignature):
			http.Error(w, "malformed signature", http.StatusBadRequest)
		case errors.Is(err, signature.ErrExpiredSignature):
			http.Error(w, "signature timestamp outside tolerance", http.StatusUnauthorized)
		case errors.Is(err, signature.ErrInvalidSignature):
			http.Error(w, "invalid signature", http.StatusUnauthorized)
		default:
			http.Error(w, "signature verification failed", http.StatusUnauthorized)
		}
		return
	}

	w.WriteHeader(http.StatusOK)
}
