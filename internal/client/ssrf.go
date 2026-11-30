package client

import (
	"context"
	"fmt"
	"net"

	"github.com/egor-kardash/webhook-delivery-service/internal/domain"
)

func dialContext(
	ctx context.Context,
	dialer *net.Dialer,
	network, address string,
	allowPrivate bool,
) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid address %q", domain.ErrPermanentDelivery, address)
	}

	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve webhook target %q: %w", host, err)
	}

	for _, ip := range ips {
		if isBlockedIP(ip.IP, allowPrivate) {
			return nil, fmt.Errorf(
				"%w: target %q resolves to blocked address %s",
				domain.ErrPermanentDelivery,
				host,
				ip.IP,
			)
		}
	}

	var lastErr error
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}

	return nil, fmt.Errorf("%w: target %q has no addresses", domain.ErrPermanentDelivery, host)
}

func isBlockedIP(ip net.IP, allowPrivate bool) bool {
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return true
	}

	if allowPrivate {
		return false
	}

	return ip.IsLoopback() || ip.IsPrivate()
}
