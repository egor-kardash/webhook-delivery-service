package signature

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const Header = "X-Signature"

var (
	ErrMalformedSignature = errors.New("malformed signature header")
	ErrInvalidSignature   = errors.New("invalid signature")
	ErrExpiredSignature   = errors.New("signature timestamp outside tolerance")
)

func Sign(secret string, timestamp time.Time, body []byte) string {
	ts := strconv.FormatInt(timestamp.Unix(), 10)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(body)

	return "t=" + ts + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}

func Verify(secret string, header string, body []byte, now time.Time, tolerance time.Duration) error {
	if tolerance <= 0 {
		return fmt.Errorf("signature tolerance = %s, must be greater than 0", tolerance)
	}

	tsStr, sigHex, err := parseHeader(header)
	if err != nil {
		return err
	}

	tsSec, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: parse t: %w", ErrMalformedSignature, err)
	}

	ts := time.Unix(tsSec, 0)
	delta := now.Sub(ts)
	if delta > tolerance || delta < -tolerance {
		return fmt.Errorf("%w: t=%s now=%s tolerance=%s", ErrExpiredSignature, ts.UTC(), now.UTC(), tolerance)
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(tsStr))
	mac.Write([]byte("."))
	mac.Write(body)

	got, err := hex.DecodeString(sigHex)
	if err != nil {
		return fmt.Errorf("%w: decode v1: %w", ErrMalformedSignature, err)
	}

	if !hmac.Equal(got, mac.Sum(nil)) {
		return ErrInvalidSignature
	}

	return nil
}

func parseHeader(header string) (ts, sig string, err error) {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		key, value, ok := strings.Cut(part, "=")
		if !ok {
			return "", "", fmt.Errorf("%w: %q", ErrMalformedSignature, part)
		}

		switch strings.TrimSpace(key) {
		case "t":
			if ts != "" {
				return "", "", fmt.Errorf("%w: duplicate t", ErrMalformedSignature)
			}
			ts = strings.TrimSpace(value)
		case "v1":
			if sig != "" {
				return "", "", fmt.Errorf("%w: duplicate v1", ErrMalformedSignature)
			}
			sig = strings.TrimSpace(value)
		}
	}

	if ts == "" || sig == "" {
		return "", "", fmt.Errorf("%w: t and v1 are required", ErrMalformedSignature)
	}

	return ts, sig, nil
}
