package httpclient

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func allowPinnedLocal(address netip.Addr) bool {
	return address.IsPrivate() || address.IsLoopback()
}

func TestPinnedDialerRejectsWholeAnswerBeforeDial(t *testing.T) {
	t.Parallel()

	local := netip.MustParseAddr("10.0.0.1")
	public := netip.MustParseAddr("::ffff:203.0.113.1")
	secret := errors.New("private resolver detail")
	denied := errors.New("dependency forbidden")
	for _, test := range []struct {
		name    string
		answers []netip.Addr
		err     error
	}{
		{"empty", nil, nil},
		{"lookup failure", []netip.Addr{local}, secret},
		{"first denied", []netip.Addr{public, local}, nil},
		{"last denied", []netip.Addr{local, public}, nil},
		{"invalid", []netip.Addr{local, {}}, nil},
		{"over limit", slices.Repeat([]netip.Addr{local}, 9), nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			dialer := PinnedDialer{
				Resolver: EgressResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
					return test.answers, test.err
				}),
				Dialer: egressDialerFunc(func(context.Context, string, string) (net.Conn, error) {
					t.Fatal("dialed before full admission")
					return nil, nil
				}),
				MaxAddresses: 8,
				AllowAddress: allowPinnedLocal,
				Denied:       denied,
			}
			_, err := dialer.DialContext(t.Context(), "tcp", "collector:4318")
			if !errors.Is(err, denied) || errors.Is(err, secret) || err.Error() != denied.Error() {
				t.Fatalf("admission error = %v", err)
			}
		})
	}
}

func TestPinnedDialerValidatesSnapshotAndPreservesOrderedNumericTargets(t *testing.T) {
	t.Parallel()

	answers := []netip.Addr{
		netip.MustParseAddr("::ffff:10.0.0.1"),
		netip.MustParseAddr("fd00:ec2::254"),
		netip.MustParseAddr("::1"),
	}
	var lookups int
	var attempts []string
	peer, accepted := net.Pipe()
	t.Cleanup(func() {
		_ = peer.Close()
	})
	dialer := PinnedDialer{
		Resolver: EgressResolverFunc(func(_ context.Context, network, host string) ([]netip.Addr, error) {
			lookups++
			if network != "ip" || host != "collector" {
				t.Fatalf("lookup = %s %s", network, host)
			}
			return answers, nil
		}),
		Dialer: egressDialerFunc(func(_ context.Context, network, target string) (net.Conn, error) {
			attempts = append(attempts, network+" "+target)
			if len(attempts) == 1 {
				answers[1] = netip.MustParseAddr("203.0.113.1")
				return nil, errors.New("try next address")
			}
			return accepted, nil
		}),
		MaxAddresses: 8,
		AllowAddress: func(address netip.Addr) bool {
			return !address.Is4In6() && allowPinnedLocal(address)
		},
	}
	conn, err := dialer.DialContext(t.Context(), "tcp6", "collector:4318")
	if err != nil || conn == nil {
		t.Fatalf("expected a connection, got %v, error %v", conn, err)
	}
	defer conn.Close()
	want := []string{"tcp6 [::ffff:10.0.0.1]:4318", "tcp6 [fd00:ec2::254]:4318"}
	if conn != accepted || lookups != 1 || !slices.Equal(attempts, want) {
		t.Fatalf("connection = %v, lookups = %d, attempts = %v", conn, lookups, attempts)
	}
}

func TestPinnedDialerStopsAfterFailedAttemptAndReturnsLastError(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name     string
		count    int
		want     int
		cancelAt int
		expired  bool
	}{
		{name: "under limit", count: 7, want: 7, cancelAt: -1},
		{name: "at limit", count: 8, want: 8, cancelAt: -1},
		{name: "already canceled", count: 8, want: 1, cancelAt: 0},
		{name: "canceled during dial", count: 8, want: 2, cancelAt: 2},
		{name: "expired deadline", count: 8, want: 1, cancelAt: -1, expired: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if test.cancelAt == 0 {
				cancel()
			}
			if test.expired {
				expired, stop := context.WithDeadline(ctx, time.Unix(1, 0))
				defer stop()
				ctx = expired
			}
			first := errors.New("first failure")
			last := errors.New("last failure")
			attempts := 0
			dialer := PinnedDialer{
				Resolver: EgressResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
					return slices.Repeat([]netip.Addr{netip.MustParseAddr("127.0.0.1")}, test.count), nil
				}),
				Dialer: egressDialerFunc(func(dialCtx context.Context, _, _ string) (net.Conn, error) {
					attempts++
					if dialCtx != ctx {
						t.Fatal("dial lost caller context")
					}
					if attempts == test.cancelAt {
						cancel()
					}
					if attempts == test.want {
						return nil, last
					}
					return nil, first
				}),
				MaxAddresses: 8,
				AllowAddress: allowPinnedLocal,
			}
			_, err := dialer.DialContext(ctx, "tcp", "collector:4318")
			if attempts != test.want || !errors.Is(err, last) || errors.Is(err, first) || err.Error() != last.Error() {
				t.Fatalf("attempts = %d, error = %v", attempts, err)
			}
		})
	}
}

func TestPinnedDialerRequiresExplicitConfigurationAndDestination(t *testing.T) {
	t.Parallel()

	valid := PinnedDialer{
		Resolver: EgressResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
			t.Fatal("unexpected lookup")
			return nil, nil
		}),
		Dialer: egressDialerFunc(func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("unexpected dial")
			return nil, nil
		}),
		MaxAddresses: 1,
		AllowAddress: allowPinnedLocal,
	}
	for _, target := range []string{"collector", "collector:", ":443", "203.0.113.1:443", "[::ffff:203.0.113.1]:443"} {
		if _, err := valid.DialContext(t.Context(), "tcp", target); !errors.Is(err, ErrEgressDenied) {
			t.Errorf("%s: %v", target, err)
		}
	}
	for _, configure := range []func(*PinnedDialer){
		func(d *PinnedDialer) { d.Resolver = nil },
		func(d *PinnedDialer) { d.Resolver = EgressResolverFunc(nil) },
		func(d *PinnedDialer) { d.Dialer = nil },
		func(d *PinnedDialer) { d.Dialer = (*net.Dialer)(nil) },
		func(d *PinnedDialer) { d.MaxAddresses = 0 },
		func(d *PinnedDialer) { d.MaxAddresses = -1 },
		func(d *PinnedDialer) { d.AllowAddress = nil },
	} {
		dialer := valid
		configure(&dialer)
		if _, err := dialer.DialContext(t.Context(), "tcp", "127.0.0.1:443"); !errors.Is(err, ErrEgressDenied) {
			t.Errorf("incomplete dialer: %v", err)
		}
	}
}

func TestPinnedDialerTransportBypassesLookupForLiteral(t *testing.T) {
	t.Parallel()

	failure := errors.New("dial failed")
	dialer := PinnedDialer{
		Resolver: EgressResolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
			return nil, errors.New("unexpected DNS lookup for literal")
		}),
		Dialer: egressDialerFunc(func(_ context.Context, network, target string) (net.Conn, error) {
			if network != "tcp" || target != "[::1]:4318" {
				return nil, errors.New("wrong network or address")
			}
			return nil, failure
		}),
		MaxAddresses: 1,
		AllowAddress: allowPinnedLocal,
		Denied:       ErrEgressDenied,
	}
	transport := &http.Transport{DialContext: dialer.DialContext}
	t.Cleanup(transport.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://[::1]:4318/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.RoundTrip(request); !errors.Is(err, failure) || errors.Is(err, ErrEgressDenied) {
		t.Fatalf("transport error = %v", err)
	}
}
