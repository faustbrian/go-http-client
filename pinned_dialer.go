package httpclient

import (
	"context"
	"net"
	"net/netip"
	"slices"
)

// PinnedDialer validates a complete, bounded DNS answer before dialing any
// numeric target. It is for caller-owned transports, not a substitute for
// Config.Egress: it applies no URL, proxy, metadata or redirect policy.
// Configure it before use. Borrowed dependencies must be concurrency-safe,
// honor the caller's context and provide any required timeouts.
type PinnedDialer struct {
	// Resolver is required even for literals. It must keep its answer stable
	// through admission.
	Resolver EgressResolver
	// Dialer must connect directly to the supplied numeric address.
	Dialer ContextDialer
	// MaxAddresses must be positive. Duplicates count towards the limit.
	MaxAddresses int
	// AllowAddress must explicitly admit each valid, unmapped address.
	AllowAddress func(netip.Addr) bool
	// Denied replaces ErrEgressDenied on configuration, target, lookup and
	// admission failures. Use a constant error without destination details.
	Denied error
}

// DialContext resolves a TCP host once using "ip", or skips lookup for an IP
// literal. It tries approved addresses in order with their original mapped
// form, network and port. The caller owns the first successful connection.
// Cancellation stops fallback after a failed attempt, not the initial attempt.
// The last dial error is returned unchanged. Resolver errors are never exposed.
func (dialer PinnedDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	denied := dialer.Denied
	if nilLike(denied) {
		denied = ErrEgressDenied
	}
	if nilLike(dialer.Resolver) || nilLike(dialer.Dialer) || dialer.AllowAddress == nil || dialer.MaxAddresses <= 0 {
		return nil, denied
	}
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, denied
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" {
		return nil, denied
	}

	answers, err := resolveEgressAddresses(ctx, dialer.Resolver, "ip", host)
	if err != nil || len(answers) == 0 || len(answers) > dialer.MaxAddresses {
		return nil, denied
	}
	// The resolver may reuse its storage during fallback. Never dial an
	// address from a different snapshot than the one the caller approved.
	addresses := slices.Clone(answers)
	for _, candidate := range addresses {
		if !candidate.IsValid() || !dialer.AllowAddress(candidate.Unmap()) {
			return nil, denied
		}
	}

	var lastError error
	for _, candidate := range addresses {
		connection, err := dialer.Dialer.DialContext(ctx, network, net.JoinHostPort(candidate.String(), port))
		if err == nil {
			return connection, nil
		}
		lastError = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastError
}
