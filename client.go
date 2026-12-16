// Package httpclient composes outbound net/http requests with explicit
// authentication, retry, admission, caching and response-handling policies.
// New constructs a reusable client with finite standard-transport defaults;
// it does not install optional policies merely by selecting a profile.
//
// Caller-supplied transports, stores, clocks, callbacks and schedulers remain
// borrowed unless an option transfers a specific cleanup responsibility.
// Context cancellation is cooperative: it cannot interrupt arbitrary blocking
// Read, Write, Close or callback implementations. Successful response bodies
// remain caller-owned and must be closed even after EOF.
//
// Trust boundaries are opt-in. Egress policy guards Client.Do URLs and owned
// transport connections; authentication policies govern credential origins.
// Direct calls through HTTPClient bypass the Client.Do pipeline and body
// registry. Error text often suppresses provider data, but exported fields,
// unwrapped causes and caller-defined telemetry values are not general redaction.
package httpclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	defaultConnectTimeout        = 10 * time.Second
	defaultKeepAlive             = 30 * time.Second
	defaultTLSHandshakeTimeout   = 10 * time.Second
	defaultResponseHeaderTimeout = 15 * time.Second
	defaultExpectContinueTimeout = time.Second
	defaultIdleConnTimeout       = 90 * time.Second
	defaultMaxIdleConnsPerHost   = 10
	defaultMaxResponseHeaderSize = 1 << 20
)

var (
	// ErrClientClosed indicates that an operation used a closed Client.
	ErrClientClosed = errors.New("http client is closed")
	// ErrInvalidConfig indicates that client configuration is invalid.
	ErrInvalidConfig = errors.New("invalid http client configuration")
	// ErrNilRequest indicates that Client.Do received a nil request.
	ErrNilRequest = errors.New("http request is nil")
)

// TransportOwnership defines whether Client.Close manages a configured
// transport. Callers retain ownership by default.
type TransportOwnership uint8

const (
	// TransportBorrowed leaves the configured transport under caller ownership.
	TransportBorrowed TransportOwnership = iota
	// TransportOwned transfers idle-connection cleanup to the Client.
	TransportOwned
)

// ProxyMode selects whether the owned standard transport inherits proxy
// configuration from the process environment.
type ProxyMode uint8

const (
	// ProxyFromEnvironment preserves the standard library environment proxy
	// behavior.
	ProxyFromEnvironment ProxyMode = iota
	// ProxyDisabled forces direct connections through the owned transport.
	ProxyDisabled
)

// Config configures a Client. A zero Config selects finite standard-transport
// defaults and an internally owned standard transport.
type Config struct {
	// Profile selects a named versioned policy. Zero selects interactive/v1.
	Profile PolicyProfileID
	// Policy overrides inspectable values; see PolicyValues for which are enforced directly.
	Policy PolicyOverrides
	// ConnectTimeout bounds establishing a network connection on the standard
	// transport. Zero selects the production-safe 10-second default.
	ConnectTimeout time.Duration
	// TLSHandshakeTimeout bounds the TLS handshake on the standard transport.
	// Zero selects the production-safe 10-second default.
	TLSHandshakeTimeout time.Duration
	// ResponseHeaderTimeout bounds waiting for response headers on the standard
	// transport. Zero selects the production-safe 15-second default.
	ResponseHeaderTimeout time.Duration
	// IdleConnectionTimeout bounds how long an idle pooled connection remains
	// available on the standard transport. Zero selects the production-safe
	// 90-second default.
	IdleConnectionTimeout time.Duration
	// ExpectContinueTimeout bounds waiting for a 100-continue response on the
	// standard transport. Zero selects the production-safe one-second default.
	ExpectContinueTimeout time.Duration
	// ProxyMode controls environment proxy inheritance for the internally owned
	// standard transport. Zero preserves ProxyFromEnvironment.
	ProxyMode ProxyMode
	// Transport replaces the default transport. It is borrowed unless
	// TransportOwnership is TransportOwned.
	Transport http.RoundTripper
	// TransportOwnership controls cleanup of a configured Transport.
	TransportOwnership TransportOwnership
	// Middleware contains client, endpoint, request, or one-shot registrations.
	// New resolves them into one immutable pipeline.
	Middleware []Middleware
	// Session opts into an isolated cookie jar and redirect policy. Nil disables
	// ambient cookie state.
	Session *SessionConfig
	// OperationIdentityGenerator replaces the default cryptographically random
	// 128-bit logical operation identifier generator.
	OperationIdentityGenerator IdentifierGenerator
	// Egress enables destination and dial-time address enforcement. It requires
	// the internally owned standard transport.
	Egress *EgressPolicy
	// TLS configures roots, server identity, client identity, and optional SPKI
	// pins. It requires the internally owned standard transport.
	TLS *TLSPolicy
	// Telemetry enables operation and physical-attempt observation and header
	// propagation without installing a mandatory exporter or logger.
	Telemetry *TelemetryOptions
	// BaseURL is the absolute HTTP(S) URL, without user information, a query or
	// a fragment, that GetJSON and PostJSON resolve their relative references
	// against. Empty makes those helpers fail; Do never reads it.
	BaseURL string
	// Header is copied and sent by GetJSON and PostJSON at LayerClient, below
	// every other request layer, for client-wide values only. Authorization,
	// Proxy-Authorization, Cookie, Idempotency-Key and fields the request
	// framing owns are rejected; register authentication or idempotency
	// middleware for those, and idempotency middleware refuses a key under a
	// custom header name that came from here. Its names are removed from every
	// attempt, including a followed redirect, whose origin differs from
	// BaseURL; see GetJSON for how origins compare. Do never reads it.
	Header http.Header
	// MaximumJSONBodyBytes bounds response bytes GetJSON and PostJSON decode;
	// zero selects 8 MiB and the maximum is 1 GiB.
	MaximumJSONBodyBytes int64
}

// Client executes standard HTTP requests and owns their operation lifecycle.
// Callers own response bodies until they close the body or close the Client.
type Client struct {
	httpClient     *http.Client
	transport      http.RoundTripper
	ownedTransport bool
	pipeline       Pipeline
	session        *clientSession
	egress         *EgressPolicy
	profile        PolicyProfileID
	policy         PolicyOverrides
	json           jsonDefaults
	jsonPipeline   Pipeline

	context context.Context //glippy:ignore-line context/no-stored-context -- the client owns this lifetime context and cancels it on Close
	cancel  context.CancelFunc

	closeOnce sync.Once
	mu        sync.Mutex
	closed    bool
	bodies    map[*managedBody]struct{}
	closeErr  error
}

// New constructs a Client without mutating any caller-provided transport.
func New(config Config) (*Client, error) {
	if config.ConnectTimeout < 0 {
		return nil, fmt.Errorf(
			"%w: connect timeout must not be negative",
			ErrInvalidConfig,
		)
	}
	if config.TLSHandshakeTimeout < 0 {
		return nil, fmt.Errorf(
			"%w: TLS handshake timeout must not be negative",
			ErrInvalidConfig,
		)
	}
	if config.ResponseHeaderTimeout < 0 {
		return nil, fmt.Errorf(
			"%w: response header timeout must not be negative",
			ErrInvalidConfig,
		)
	}
	if config.IdleConnectionTimeout < 0 {
		return nil, fmt.Errorf(
			"%w: idle connection timeout must not be negative",
			ErrInvalidConfig,
		)
	}
	if config.ExpectContinueTimeout < 0 {
		return nil, fmt.Errorf(
			"%w: expect continue timeout must not be negative",
			ErrInvalidConfig,
		)
	}
	if config.Transport != nil &&
		(config.ConnectTimeout != 0 ||
			config.TLSHandshakeTimeout != 0 ||
			config.ResponseHeaderTimeout != 0 ||
			config.IdleConnectionTimeout != 0 ||
			config.ExpectContinueTimeout != 0) {
		return nil, fmt.Errorf(
			"%w: standard transport timeouts require the standard transport",
			ErrInvalidConfig,
		)
	}
	if config.ProxyMode > ProxyDisabled {
		return nil, fmt.Errorf("%w: unknown proxy mode %d", ErrInvalidConfig, config.ProxyMode)
	}
	if config.ProxyMode != ProxyFromEnvironment && config.Transport != nil {
		return nil, fmt.Errorf("%w: proxy mode requires the standard transport", ErrInvalidConfig)
	}
	if config.TransportOwnership > TransportOwned {
		return nil, fmt.Errorf("%w: unknown transport ownership %d", ErrInvalidConfig, config.TransportOwnership)
	}
	if config.Egress != nil && config.Transport != nil {
		return nil, fmt.Errorf("%w: egress policy requires the standard transport", ErrInvalidConfig)
	}
	if config.TLS != nil && config.Transport != nil {
		return nil, fmt.Errorf("%w: TLS policy requires the standard transport", ErrInvalidConfig)
	}
	jsonDefaults, err := newJSONDefaults(config)
	if err != nil {
		return nil, err
	}
	clientPolicy := clonePolicyOverrides(config.Policy)
	resolvedPolicy, err := ResolvePolicy(config.Profile, clientPolicy, PolicyOverrides{})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	identityMiddleware, err := newOperationIdentityMiddleware(config.OperationIdentityGenerator)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	telemetryMiddleware, err := newTelemetryMiddleware(config.Telemetry)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	session, sessionMiddleware, err := newClientSession(config.Session)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	registrations := make([]Middleware, 0, 1+len(telemetryMiddleware)+len(config.Middleware)+len(sessionMiddleware))
	registrations = append(registrations, identityMiddleware)
	registrations = append(registrations, telemetryMiddleware...)
	registrations = append(registrations, config.Middleware...)
	registrations = append(registrations, sessionMiddleware...)
	pipeline, err := NewPipeline(registrations...)
	if err != nil {
		var closeErr error
		if session != nil {
			closeErr = session.closeJar()
		}

		return nil, errors.Join(fmt.Errorf("%w: %w", ErrInvalidConfig, err), closeErr)
	}

	jsonPipeline := pipeline
	if jsonDefaults.originGuard != nil {
		if jsonPipeline, err = pipeline.With(*jsonDefaults.originGuard); err != nil {
			var closeErr error
			if session != nil {
				closeErr = session.closeJar()
			}

			return nil, errors.Join(fmt.Errorf("%w: %w", ErrInvalidConfig, err), closeErr)
		}
	}

	timeout := resolvedPolicy.Values().OperationTimeout

	transport := config.Transport
	ownedTransport := config.TransportOwnership == TransportOwned
	if transport == nil {
		connectTimeout := durationOrDefault(config.ConnectTimeout, defaultConnectTimeout)
		responseHeaderTimeout := config.ResponseHeaderTimeout
		if responseHeaderTimeout == 0 {
			responseHeaderTimeout = defaultResponseHeaderTimeout
		}
		tlsHandshakeTimeout := config.TLSHandshakeTimeout
		if tlsHandshakeTimeout == 0 {
			tlsHandshakeTimeout = defaultTLSHandshakeTimeout
		}
		idleConnectionTimeout := config.IdleConnectionTimeout
		if idleConnectionTimeout == 0 {
			idleConnectionTimeout = defaultIdleConnTimeout
		}
		expectContinueTimeout := config.ExpectContinueTimeout
		if expectContinueTimeout == 0 {
			expectContinueTimeout = defaultExpectContinueTimeout
		}
		transport = defaultTransportWithPolicy(
			resolvedPolicy.Values(),
			config.Egress,
			config.TLS,
			connectTimeout,
			tlsHandshakeTimeout,
			responseHeaderTimeout,
			idleConnectionTimeout,
			expectContinueTimeout,
			config.ProxyMode,
		)
		ownedTransport = true
	}

	lifecycleContext, cancel := context.WithCancel(context.Background()) //glippy:ignore-line context/no-background -- the client owns its lifetime and cancels it on Close

	client := &Client{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   timeout,
			Jar:       sessionJar(session),
		},
		transport:      transport,
		ownedTransport: ownedTransport,
		pipeline:       pipeline,
		session:        session,
		egress:         config.Egress,
		profile:        resolvedPolicy.Profile(),
		policy:         clientPolicy,
		json:           jsonDefaults,
		jsonPipeline:   jsonPipeline,
		context:        lifecycleContext,
		cancel:         cancel,
		bodies:         make(map[*managedBody]struct{}),
	}
	if config.Session != nil && config.Session.LoadOnStart {
		ctx, cancelLoad := context.WithTimeout(context.Background(), session.timeout) //glippy:ignore-line context/no-background -- construction has no caller context; the session load is bounded by its configured timeout
		loadErr := client.LoadSession(ctx)
		cancelLoad()
		if loadErr != nil {
			client.session.saveOnClose = false
			return nil, errors.Join(loadErr, client.Close())
		}
	}

	return client, nil
}

func durationOrDefault(value time.Duration, fallback time.Duration) time.Duration {
	if value != 0 {
		return value
	}
	return fallback
}

func sessionJar(session *clientSession) http.CookieJar {
	if session == nil {
		return nil
	}

	return session.jar
}

// HTTPClient returns the live mutable standard client. Configure it before
// sharing Client between goroutines. Direct calls bypass Client.Do middleware,
// operation identity, URL-egress validation and managed response-body ownership;
// an owned transport's connection-time dial policy still applies.
func (client *Client) HTTPClient() *http.Client {
	return client.httpClient
}

// Do executes request through the configured standard client. The returned
// response body must be closed by the caller. Closing Client also closes every
// response body registered through this API. Request metadata is cloned, but
// its original body reader is shared and may be closed by the transport; do not
// reuse the same body concurrently.
func (client *Client) Do(request *http.Request) (*http.Response, error) {
	return client.do(request, client.pipeline)
}

// DoWithMiddleware executes request through an immutable pipeline derived from
// the client pipeline. The supplied registrations affect only this operation.
func (client *Client) DoWithMiddleware(
	request *http.Request,
	middleware ...Middleware,
) (*http.Response, error) {
	pipeline, err := client.pipeline.With(middleware...)
	if err != nil {
		return nil, err
	}

	return client.do(request, pipeline)
}

// InspectPipeline returns independent copies of the configured resolved plans.
func (client *Client) InspectPipeline() PipelineInspection {
	return client.pipeline.Inspect()
}

// InspectPolicy resolves the immutable operation policy without executing the
// request.
func (client *Client) InspectPolicy(request *http.Request) (ResolvedPolicy, error) {
	if request == nil {
		return ResolvedPolicy{}, ErrNilRequest
	}
	return ResolvePolicy(client.profile, client.policy, requestPolicyOverrides(request.Context()))
}

// LoadSession restores cookies through the configured persistence port.
func (client *Client) LoadSession(ctx context.Context) error {
	if client.session == nil {
		return ErrSessionDisabled
	}
	if ctx == nil {
		return fmt.Errorf("%w: load context is nil", ErrInvalidSession)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if client.context.Err() != nil {
		return ErrClientClosed
	}
	operationContext, cancel := context.WithCancel(ctx)
	stopClientCancellation := context.AfterFunc(client.context, cancel)
	defer func() {
		stopClientCancellation()
		cancel()
	}()

	err := client.session.load(operationContext)
	if client.context.Err() != nil {
		return ErrClientClosed
	}

	return err
}

// SaveSession persists cookies through the configured persistence port.
func (client *Client) SaveSession(ctx context.Context) error {
	if client.session == nil {
		return ErrSessionDisabled
	}
	if ctx == nil {
		return fmt.Errorf("%w: save context is nil", ErrInvalidSession)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if client.context.Err() != nil {
		return ErrClientClosed
	}
	operationContext, cancel := context.WithCancel(ctx)
	stopClientCancellation := context.AfterFunc(client.context, cancel)
	defer func() {
		stopClientCancellation()
		cancel()
	}()

	err := client.session.save(operationContext)
	if client.context.Err() != nil {
		return ErrClientClosed
	}

	return err
}

func (client *Client) do(request *http.Request, pipeline Pipeline) (*http.Response, error) {
	if request == nil {
		return nil, ErrNilRequest
	}

	client.mu.Lock()
	if client.closed {
		client.mu.Unlock()

		return nil, ErrClientClosed
	}
	client.mu.Unlock()

	resolvedPolicy, err := client.InspectPolicy(request)
	if err != nil {
		return nil, err
	}
	requestContext := context.WithValue(request.Context(), resolvedPolicyContextKey{}, resolvedPolicy)
	requestContext, cancel := context.WithCancel(requestContext)
	stopLifecycleCancellation := context.AfterFunc(client.context, cancel)
	request = request.Clone(requestContext)

	response, err := pipeline.executeOperation(request, func(operationRequest *http.Request) (*http.Response, error) {
		standardClient := *client.httpClient
		if operationPolicy, ok := ResolvedPolicyFromContext(operationRequest.Context()); ok {
			standardClient.Timeout = operationPolicy.Values().OperationTimeout
		}
		transport := standardClient.Transport
		if transport == nil {
			transport = http.DefaultTransport //glippy:ignore-line http/no-default-client -- a caller-supplied http.Client without a transport already uses the default transport; this keeps that behaviour explicit
		}
		if client.egress != nil {
			transport = client.transport
			configuredRedirect := standardClient.CheckRedirect
			standardClient.CheckRedirect = func(redirect *http.Request, via []*http.Request) error {
				if err := client.egress.ValidateURL(redirect.URL); err != nil {
					return err
				}
				if configuredRedirect != nil {
					return configuredRedirect(redirect, via)
				}
				return nil
			}
			transport = egressRoundTripper{policy: client.egress, next: transport}
		}
		standardClient.Transport = attemptRoundTripper{
			pipeline:  pipeline,
			transport: transport,
		}

		operationResponse, operationErr := standardClient.Do(operationRequest) // #nosec G704 -- Caller-directed HTTP capability; untrusted or dynamic destinations require explicit EgressPolicy enforcement above.
		if operationErr != nil {
			return nil, newTransportError(operationRequest, operationErr)
		}

		return operationResponse, nil
	})
	if err != nil {
		stopLifecycleCancellation()
		cancel()

		return nil, err
	}

	body := &managedBody{
		ReadCloser:                response.Body,
		client:                    client,
		cancel:                    cancel,
		stopLifecycleCancellation: stopLifecycleCancellation,
	}
	response.Body = body

	client.mu.Lock()
	if client.closed {
		client.mu.Unlock()
		_ = body.Close()

		return nil, ErrClientClosed
	}
	client.bodies[body] = struct{}{}
	client.mu.Unlock()

	return response, nil
}

type attemptRoundTripper struct {
	pipeline  Pipeline
	transport http.RoundTripper
}

func (transport attemptRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport.pipeline.executeAttempt(request, transport.transport.RoundTrip)
}

// CloseIdleConnections closes idle connections without changing client
// ownership or canceling active operations. This explicit call also applies to
// a borrowed transport.
func (client *Client) CloseIdleConnections() {
	if closer, ok := client.transport.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// Close cancels pending operations, closes active response bodies, and closes
// idle connections on transports owned by the Client. It is idempotent and
// returns the same collected errors. It does not join active Do calls or borrowed
// providers. Body Close, owned jar Close and persistence must return cooperatively;
// PolicyValues.ShutdownTimeout does not impose a deadline on this operation.
func (client *Client) Close() error {
	client.closeOnce.Do(func() {
		client.mu.Lock()
		client.closed = true
		client.cancel()

		bodies := make([]*managedBody, 0, len(client.bodies))
		for body := range client.bodies {
			bodies = append(bodies, body)
		}
		client.mu.Unlock()

		// Close bodies outside the registry lock: managed Close removes itself.
		var closeErrors []error
		for _, body := range bodies {
			if err := body.Close(); err != nil {
				closeErrors = append(closeErrors, err)
			}
		}
		if client.ownedTransport {
			client.CloseIdleConnections()
		}
		if client.session != nil {
			if client.session.saveOnClose {
				ctx, cancelSave := context.WithTimeout(context.Background(), client.session.timeout) //glippy:ignore-line context/no-background -- Close takes no context; the session save is bounded by its configured timeout
				closeErrors = append(closeErrors, client.session.save(ctx))
				cancelSave()
			}
			closeErrors = append(closeErrors, client.session.closeJar())
		}
		client.closeErr = errors.Join(closeErrors...)
	})

	return client.closeErr
}

func (client *Client) releaseBody(body *managedBody) {
	client.mu.Lock()
	delete(client.bodies, body)
	client.mu.Unlock()
}

func defaultTransport() *http.Transport {
	return defaultTransportWithEgress(nil)
}

func defaultTransportWithEgress(policy *EgressPolicy) *http.Transport {
	resolved, _ := ResolvePolicy(defaultPolicyProfile, PolicyOverrides{}, PolicyOverrides{})
	return defaultTransportWithPolicy(
		resolved.Values(),
		policy,
		nil,
		defaultConnectTimeout,
		defaultTLSHandshakeTimeout,
		defaultResponseHeaderTimeout,
		defaultIdleConnTimeout,
		defaultExpectContinueTimeout,
		ProxyFromEnvironment,
	)
}

func defaultTransportWithPolicy(
	values PolicyValues,
	egress *EgressPolicy,
	tlsPolicy *TLSPolicy,
	connectTimeout time.Duration,
	tlsHandshakeTimeout time.Duration,
	responseHeaderTimeout time.Duration,
	idleConnectionTimeout time.Duration,
	expectContinueTimeout time.Duration,
	proxyMode ProxyMode,
) *http.Transport {
	dialer := newTransportDialer(connectTimeout)

	dialContext := dialer.DialContext
	if egress != nil {
		dialContext = (&egressDialer{dialer: dialer, policy: egress}).DialContext
	}
	tlsConfig := &tls.Config{MinVersion: tlsMinimumVersion}
	if tlsPolicy != nil {
		tlsConfig = tlsPolicy.tlsConfig()
	}

	maximumIdlePerHost := min(defaultMaxIdleConnsPerHost, values.TransportMaximumConnections)
	var proxy func(*http.Request) (*url.URL, error)
	if proxyMode == ProxyFromEnvironment {
		proxy = http.ProxyFromEnvironment
	}
	return &http.Transport{
		Proxy:                  proxy,
		DisableCompression:     true,
		DialContext:            dialContext,
		ForceAttemptHTTP2:      true,
		MaxIdleConns:           values.TransportMaximumConnections,
		MaxIdleConnsPerHost:    maximumIdlePerHost,
		MaxConnsPerHost:        values.TransportMaximumConnections,
		IdleConnTimeout:        idleConnectionTimeout,
		TLSHandshakeTimeout:    tlsHandshakeTimeout,
		ResponseHeaderTimeout:  responseHeaderTimeout,
		ExpectContinueTimeout:  expectContinueTimeout,
		MaxResponseHeaderBytes: defaultMaxResponseHeaderSize,
		TLSClientConfig:        tlsConfig,
	}
}

func newTransportDialer(connectTimeout time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout:   connectTimeout,
		KeepAlive: defaultKeepAlive,
	}
}

// TransportError reports a failure before a usable HTTP response was
// returned. URL contains neither user information, query, nor fragment.
type TransportError struct {
	// Method retains the request method.
	Method string
	// URL omits userinfo, query and fragment, but retains the path; treat paths as potentially
	// sensitive.
	URL string
	// Cause retains the underlying error for unwrapping; it may contain sensitive provider data.
	Cause error
}

// Error implements error without rendering the cause, which may contain
// credentials or query parameters copied by net/http.
func (err *TransportError) Error() string {
	return fmt.Sprintf("http transport %s %s failed", err.Method, err.URL)
}

// Unwrap returns the original transport failure.
func (err *TransportError) Unwrap() error {
	return err.Cause
}

func newTransportError(request *http.Request, cause error) *TransportError {
	return &TransportError{
		Method: request.Method,
		URL:    sanitizeURL(request.URL),
		Cause:  cause,
	}
}

func sanitizeURL(source *url.URL) string {
	if source == nil {
		return ""
	}

	sanitized := *source
	sanitized.User = nil
	sanitized.RawQuery = ""
	sanitized.ForceQuery = false
	sanitized.Fragment = ""
	sanitized.RawFragment = ""

	return sanitized.String()
}

type managedBody struct {
	io.ReadCloser
	client                    *Client
	cancel                    context.CancelFunc
	stopLifecycleCancellation func() bool
	once                      sync.Once
	err                       error
}

func (body *managedBody) Close() error {
	body.once.Do(func() {
		body.stopLifecycleCancellation()
		body.cancel()
		body.err = body.ReadCloser.Close()
		body.client.releaseBody(body)
	})

	return body.err
}
