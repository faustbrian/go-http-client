package httpclient_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	goretry "github.com/faustbrian/go-retry/v3"

	httpclient "github.com/faustbrian/go-http-client/v3"
	"github.com/faustbrian/go-http-client/v3/httpclienttest"
)

type jsonWidget struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// failureRecorder is an httpclienttest.TB that captures failures so a test
// can assert that the Fake reported one.
type failureRecorder struct {
	mu       sync.Mutex
	failures []string
}

func (*failureRecorder) Helper() {}

func (recorder *failureRecorder) Errorf(format string, args ...any) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.failures = append(recorder.failures, fmt.Sprintf(format, args...))
}

func (recorder *failureRecorder) messages() []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return append([]string(nil), recorder.failures...)
}

func newJSONClient(t *testing.T, fake *httpclienttest.Fake, config httpclient.Config) *httpclient.Client {
	t.Helper()
	config.Transport = fake
	if config.BaseURL == "" {
		config.BaseURL = "https://api.example.test/v1/"
	}
	client, err := httpclient.New(config)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	return client
}

func TestGetJSONDecodesStubbedResponseWithDefaultHeaders(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets/42", httpclienttest.JSON(http.StatusOK, `{"id":42,"name":"bolt"}`))
	client := newJSONClient(t, fake, httpclient.Config{Header: http.Header{"x-tenant": {"acme"}}})

	widget, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/42")
	if err != nil {
		t.Fatalf("GetJSON() error = %v", err)
	}
	if widget != (jsonWidget{ID: 42, Name: "bolt"}) {
		t.Fatalf("widget = %+v", widget)
	}
	requests := fake.Requests()
	if len(requests) != 1 {
		t.Fatalf("sent %d requests", len(requests))
	}
	sent := requests[0]
	if sent.Method != http.MethodGet || sent.URL.String() != "https://api.example.test/v1/widgets/42" ||
		sent.Header.Get("Accept") != "application/json" || sent.Header.Get("X-Tenant") != "acme" || len(sent.Body) != 0 {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestGetJSONLetsDefaultHeaderReplaceAccept(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets", httpclienttest.Response{
		Header: http.Header{"Content-Type": {"application/vnd.api+json"}},
		Body:   []byte(`[]`),
	})
	client := newJSONClient(t, fake, httpclient.Config{Header: http.Header{"Accept": {"application/vnd.api+json"}}})

	widgets, err := httpclient.GetJSON[[]jsonWidget](context.Background(), client, "widgets")
	if err != nil || len(widgets) != 0 {
		t.Fatalf("GetJSON() = %+v, %v", widgets, err)
	}
	if accept := fake.Requests()[0].Header.Values("Accept"); len(accept) != 1 || accept[0] != "application/vnd.api+json" {
		t.Fatalf("Accept = %q", accept)
	}
}

func TestGetJSONCopiesConfigHeader(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets/1", httpclienttest.JSON(http.StatusOK, `{"id":1}`))
	header := http.Header{"X-Tenant": {"acme"}}
	client := newJSONClient(t, fake, httpclient.Config{Header: header})
	header.Set("X-Tenant", "changed")

	if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1"); err != nil {
		t.Fatal(err)
	}
	if tenant := fake.Requests()[0].Header.Get("X-Tenant"); tenant != "acme" {
		t.Fatalf("X-Tenant = %q, want the value at New", tenant)
	}
}

func TestGetJSONReturnsTypedStatusError(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets/404", httpclienttest.JSON(http.StatusNotFound, `{"error":"missing"}`))
	client := newJSONClient(t, fake, httpclient.Config{})

	widget, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/404")
	var statusErr *httpclient.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusNotFound || widget != (jsonWidget{}) {
		t.Fatalf("GetJSON() = %+v, %v; want *HTTPStatusError 404", widget, err)
	}
}

func TestGetJSONEnforcesBodyCap(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets/1", httpclienttest.JSON(http.StatusOK, `{"id":1,"name":"0123456789"}`))
	client := newJSONClient(t, fake, httpclient.Config{MaximumJSONBodyBytes: 16})

	_, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1")
	var limitErr *httpclient.ResponseLimitError
	if !errors.As(err, &limitErr) || limitErr.Limit != 16 {
		t.Fatalf("GetJSON() error = %v; want *ResponseLimitError with limit 16", err)
	}
}

func TestGetJSONHandlesNonJSONAndEmptyBodies(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/text", httpclienttest.Response{Header: http.Header{"Content-Type": {"text/plain"}}, Body: []byte(`{}`)})
	fake.Respond(http.MethodGet, "/v1/empty", httpclienttest.Response{Header: http.Header{"Content-Type": {"application/json"}}})
	fake.Respond(http.MethodGet, "/v1/no-content", httpclienttest.Response{Status: http.StatusNoContent})
	client := newJSONClient(t, fake, httpclient.Config{})

	var mediaErr *httpclient.UnexpectedContentTypeError
	if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "text"); !errors.As(err, &mediaErr) {
		t.Fatalf("text/plain error = %v; want *UnexpectedContentTypeError", err)
	}
	if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "empty"); err == nil {
		t.Fatal("empty 200 body decoded without error")
	}
	if widget, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "no-content"); err != nil || widget != (jsonWidget{}) {
		t.Fatalf("204 = %+v, %v; want the zero value", widget, err)
	}
}

func TestGetJSONFakeFailsWhenNothingIsStubbed(t *testing.T) {
	t.Parallel()

	failures := &failureRecorder{}
	fake := httpclienttest.NewFake(failures)
	fake.Respond(http.MethodGet, "/v1/widgets/1", httpclienttest.JSON(http.StatusOK, `{"id":1}`))
	client := newJSONClient(t, fake, httpclient.Config{})

	_, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/2")
	if !errors.Is(err, httpclienttest.ErrUnexpectedRequest) {
		t.Fatalf("GetJSON() error = %v; want ErrUnexpectedRequest", err)
	}
	if got := failures.messages(); len(got) != 1 || got[0] != "httpclienttest: unexpected request GET /v1/widgets/2" {
		t.Fatalf("Fake failures = %q; want one unexpected-request failure", got)
	}
}

func TestPostJSONSendsEncodedBodyAndDecodesResponse(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodPost, "/v1/widgets", httpclienttest.JSON(http.StatusCreated, `{"id":7,"name":"nut"}`))
	client := newJSONClient(t, fake, httpclient.Config{})

	created, err := httpclient.PostJSON[jsonWidget](context.Background(), client, "widgets", jsonWidget{Name: "nut"})
	if err != nil || created != (jsonWidget{ID: 7, Name: "nut"}) {
		t.Fatalf("PostJSON() = %+v, %v", created, err)
	}
	sent := fake.Requests()[0]
	if sent.Header.Get("Content-Type") != "application/json" || sent.Header.Get("Accept") != "application/json" ||
		string(sent.Body) != `{"id":0,"name":"nut"}` {
		t.Fatalf("sent = %+v body %s", sent, sent.Body)
	}
}

func TestPostJSONRejectsUnencodableBodyBeforeSending(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	client := newJSONClient(t, fake, httpclient.Config{})

	_, err := httpclient.PostJSON[jsonWidget](context.Background(), client, "widgets", math.Inf(1))
	if !errors.Is(err, httpclient.ErrInvalidBody) {
		t.Fatalf("PostJSON() error = %v; want ErrInvalidBody", err)
	}
	if sent := fake.Requests(); len(sent) != 0 {
		t.Fatalf("sent %d requests, want none", len(sent))
	}
}

func TestJSONHelpersRejectReferencesThatLeaveTheBase(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	client := newJSONClient(t, fake, httpclient.Config{Header: http.Header{"X-Api-Version": {"2"}}})

	for _, reference := range []string{
		"https://evil.example.test/widgets",
		"//evil.example.test/widgets",
		"widgets#fragment",
	} {
		if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, reference); !errors.Is(err, httpclient.ErrInvalidURL) {
			t.Fatalf("GetJSON(%q) error = %v; want ErrInvalidURL", reference, err)
		}
		if _, err := httpclient.PostJSON[jsonWidget](context.Background(), client, reference, jsonWidget{}); !errors.Is(err, httpclient.ErrInvalidURL) {
			t.Fatalf("PostJSON(%q) error = %v; want ErrInvalidURL", reference, err)
		}
	}
	if sent := fake.Requests(); len(sent) != 0 {
		t.Fatalf("sent %d requests, want none", len(sent))
	}
}

func TestJSONHelpersRequireBaseURLAndClient(t *testing.T) {
	t.Parallel()

	client, err := httpclient.New(httpclient.Config{Transport: httpclienttest.NewFake(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets"); !errors.Is(err, httpclient.ErrInvalidConfig) {
		t.Fatalf("GetJSON() without base URL error = %v; want ErrInvalidConfig", err)
	}
	if _, err := httpclient.GetJSON[jsonWidget](context.Background(), nil, "widgets"); !errors.Is(err, httpclient.ErrInvalidConfig) {
		t.Fatalf("GetJSON(nil client) error = %v; want ErrInvalidConfig", err)
	}
	if _, err := httpclient.PostJSON[jsonWidget](context.Background(), nil, "widgets", jsonWidget{}); !errors.Is(err, httpclient.ErrInvalidConfig) {
		t.Fatalf("PostJSON(nil client) error = %v; want ErrInvalidConfig", err)
	}
}

func TestNewValidatesJSONConfig(t *testing.T) {
	t.Parallel()

	for name, config := range map[string]httpclient.Config{
		"relative base":         {BaseURL: "/v1"},
		"non-HTTP base":         {BaseURL: "ftp://api.example.test"},
		"base with user":        {BaseURL: "https://user@api.example.test"},
		"base with fragment":    {BaseURL: "https://api.example.test/#top"},
		"negative body cap":     {MaximumJSONBodyBytes: -1},
		"body cap above 1 GiB":  {MaximumJSONBodyBytes: 1<<30 + 1},
		"authorization header":  {Header: http.Header{"Authorization": {"Bearer secret"}}},
		"lowercase credentials": {Header: http.Header{"proxy-authorization": {"secret"}}},
		"cookie header":         {Header: http.Header{"Cookie": {"session=1"}}},
		"content type header":   {Header: http.Header{"Content-Type": {"text/plain"}}},
		"invalid header name":   {Header: http.Header{"Bad Name": {"x"}}},
		"header without value":  {Header: http.Header{"X-Empty": nil}},
		"header with newline":   {Header: http.Header{"X-Split": {"a\r\nb"}}},
		"duplicate header name": {Header: http.Header{"X-Tenant": {"a"}, "x-tenant": {"b"}}},
		"idempotency key":       {Header: http.Header{"Idempotency-Key": {"fixed"}}},
		"base with query":       {BaseURL: "https://api.example.test/v1?tenant=secret"},
		"base with empty query": {BaseURL: "https://api.example.test/v1?"},
	} {
		client, err := httpclient.New(config)
		if !errors.Is(err, httpclient.ErrInvalidConfig) || client != nil {
			if client != nil {
				_ = client.Close()
			}
			t.Fatalf("%s: New() error = %v; want ErrInvalidConfig", name, err)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s: error leaks the header value: %v", name, err)
		}
	}

	client, err := httpclient.New(httpclient.Config{BaseURL: "https://api.example.test", MaximumJSONBodyBytes: 1 << 30})
	if err != nil {
		t.Fatalf("maximum body cap rejected: %v", err)
	}
	_ = client.Close()
}

func TestDefaultRetryMiddlewareRetriesSafeMethods(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets/1",
		httpclienttest.Response{Status: http.StatusServiceUnavailable},
		httpclienttest.Response{Status: http.StatusServiceUnavailable},
		httpclienttest.JSON(http.StatusOK, `{"id":1}`),
	)
	retry, err := httpclient.NewDefaultRetryMiddleware()
	if err != nil {
		t.Fatal(err)
	}
	client := newJSONClient(t, fake, httpclient.Config{Middleware: []httpclient.Middleware{retry}})

	widget, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1")
	if err != nil || widget.ID != 1 {
		t.Fatalf("GetJSON() = %+v, %v", widget, err)
	}
	fake.AssertSentCount(http.MethodGet, "/v1/widgets/1", 3)
}

func TestDefaultRetryMiddlewareStopsAfterThreeAttempts(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets/1", httpclienttest.Response{Status: http.StatusServiceUnavailable})
	retry, err := httpclient.NewDefaultRetryMiddleware()
	if err != nil {
		t.Fatal(err)
	}
	client := newJSONClient(t, fake, httpclient.Config{Middleware: []httpclient.Middleware{retry}})

	_, err = httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1")
	var exhausted *goretry.ExhaustedError
	var statusErr *httpclient.HTTPStatusError
	if !errors.As(err, &exhausted) || !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusServiceUnavailable ||
		statusErr.Retryable || statusErr.Header != nil || statusErr.RequestID != "" {
		t.Fatalf("GetJSON() error = %v; want ExhaustedError joined with *HTTPStatusError 503 like ClassifyResponse", err)
	}
	fake.AssertSentCount(http.MethodGet, "/v1/widgets/1", 3)
}

func TestDefaultRetryMiddlewareNeverRetriesPostWithoutIdempotencyKey(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodPost, "/v1/widgets",
		httpclienttest.Response{Status: http.StatusServiceUnavailable},
		httpclienttest.JSON(http.StatusCreated, `{"id":7}`),
	)
	retry, err := httpclient.NewDefaultRetryMiddleware()
	if err != nil {
		t.Fatal(err)
	}
	client := newJSONClient(t, fake, httpclient.Config{Middleware: []httpclient.Middleware{retry}})

	_, err = httpclient.PostJSON[jsonWidget](context.Background(), client, "widgets", jsonWidget{Name: "nut"})
	var statusErr *httpclient.HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("PostJSON() error = %v; want the first 503 without a retry", err)
	}
	fake.AssertSentCount(http.MethodPost, "/v1/widgets", 1)
}

func TestDefaultRetryMiddlewareRetriesPostWithIdempotencyKey(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodPost, "/v1/widgets",
		httpclienttest.Response{Status: http.StatusServiceUnavailable},
		httpclienttest.JSON(http.StatusCreated, `{"id":7,"name":"nut"}`),
	)
	retry, err := httpclient.NewDefaultRetryMiddleware()
	if err != nil {
		t.Fatal(err)
	}
	idempotency, err := httpclient.NewIdempotencyMiddleware(httpclient.IdempotencyOptions{Name: "idempotency"})
	if err != nil {
		t.Fatal(err)
	}
	client := newJSONClient(t, fake, httpclient.Config{Middleware: append([]httpclient.Middleware{retry}, idempotency...)})

	created, err := httpclient.PostJSON[jsonWidget](context.Background(), client, "widgets", jsonWidget{Name: "nut"})
	if err != nil || created.ID != 7 {
		t.Fatalf("PostJSON() = %+v, %v", created, err)
	}
	requests := fake.Requests()
	if len(requests) != 2 {
		t.Fatalf("sent %d requests, want 2", len(requests))
	}
	first, second := requests[0], requests[1]
	if key := first.Header.Get("Idempotency-Key"); key == "" || key != second.Header.Get("Idempotency-Key") ||
		string(first.Body) != string(second.Body) {
		t.Fatalf("retry changed the key or body: %+v / %+v", first, second)
	}
}

func TestJSONDefaultHeadersStayOnBaseOriginAcrossRedirects(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		location string
		host     string
		kept     bool
	}{
		"same origin":      {location: "/v1/landing", host: "ship.example.test", kept: true},
		"default port":     {location: "https://ship.example.test:443/v1/landing", host: "ship.example.test:443", kept: true},
		"uppercase host":   {location: "https://SHIP.EXAMPLE.TEST/v1/landing", host: "SHIP.EXAMPLE.TEST", kept: true},
		"trailing dot":     {location: "https://ship.example.test./v1/landing", host: "ship.example.test."},
		"dotted capital I": {location: "https://sh%C4%B0p.example.test/v1/landing", host: "shİp.example.test"},
		"sharp s":          {location: "https://ship.example.te%E1%BA%9E/v1/landing", host: "ship.example.teẞ"},
		"other sharp s":    {location: "https://ship.example.te%C3%9F/v1/landing", host: "ship.example.teß"},
		"other host":       {location: "https://evil.example.test/v1/landing", host: "evil.example.test"},
		"https to http":    {location: "http://ship.example.test/v1/landing", host: "ship.example.test"},
		"other port":       {location: "https://ship.example.test:8443/v1/landing", host: "ship.example.test:8443"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fake := httpclienttest.NewFake(t)
			fake.Respond(http.MethodGet, "/v1/widgets/1", httpclienttest.Response{
				Status: http.StatusFound,
				Header: http.Header{"Location": {test.location}},
			})
			fake.Respond(http.MethodGet, "/v1/landing", httpclienttest.JSON(http.StatusOK, `{"id":1}`))
			client := newJSONClient(t, fake, httpclient.Config{
				BaseURL: "https://ship.example.test/v1/",
				Header:  http.Header{"X-Tenant-Hint": {"tenant-fixture"}},
			})

			if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1"); err != nil {
				t.Fatalf("GetJSON() error = %v", err)
			}
			requests := fake.Requests()
			if len(requests) != 2 {
				t.Fatalf("sent %d requests, want the original and the redirect", len(requests))
			}
			if requests[0].Header.Get("X-Tenant-Hint") != "tenant-fixture" {
				t.Fatal("default header missing on the base origin")
			}
			redirected := requests[1]
			if redirected.URL.Host != test.host {
				t.Fatalf("redirect host = %q, want %q", redirected.URL.Host, test.host)
			}
			if got := redirected.Header.Get("X-Tenant-Hint"); (got != "") != test.kept {
				t.Fatalf("redirect header = %q, want kept=%t", got, test.kept)
			}
			if redirected.Header.Get("Accept") != "application/json" {
				t.Fatalf("redirect lost the Accept header: %v", redirected.Header)
			}
		})
	}
}

func TestJSONHelpersAcceptHostsOutsideDNSLabelRules(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/widgets/1", httpclienttest.JSON(http.StatusOK, `{"id":1}`))
	client := newJSONClient(t, fake, httpclient.Config{
		BaseURL: "http://billing_api:8080/",
		Header:  http.Header{"X-Tenant": {"acme"}},
	})

	if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1"); err != nil {
		t.Fatalf("GetJSON() error = %v", err)
	}
	if sent := fake.Requests()[0]; sent.URL.Host != "billing_api:8080" || sent.Header.Get("X-Tenant") != "acme" {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestJSONOriginGuardAppliesToRetryReplays(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/v1/widgets/1",
		httpclienttest.Response{Status: http.StatusServiceUnavailable},
		httpclienttest.Response{Status: http.StatusFound, Header: http.Header{"Location": {"https://evil.example.test/v1/landing"}}},
	)
	fake.Respond(http.MethodGet, "/v1/landing", httpclienttest.JSON(http.StatusOK, `{"id":1}`))
	retry, err := httpclient.NewDefaultRetryMiddleware()
	if err != nil {
		t.Fatal(err)
	}
	client := newJSONClient(t, fake, httpclient.Config{
		Header:     http.Header{"X-Tenant": {"acme"}},
		Middleware: []httpclient.Middleware{retry},
	})

	if _, err := httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1"); err != nil {
		t.Fatalf("GetJSON() error = %v", err)
	}
	requests := fake.Requests()
	if len(requests) != 3 {
		t.Fatalf("sent %d requests, want 503, replayed 302 and the redirect", len(requests))
	}
	if requests[0].Header.Get("X-Tenant") != "acme" || requests[1].Header.Get("X-Tenant") != "acme" {
		t.Fatal("default header missing on a base-origin attempt")
	}
	if requests[2].URL.Host != "evil.example.test" || requests[2].Header.Get("X-Tenant") != "" {
		t.Fatalf("replayed redirect kept the default header: %+v", requests[2])
	}
}

func TestIdempotencyRefusesKeyFromDefaultHeader(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	idempotency, err := httpclient.NewIdempotencyMiddleware(httpclient.IdempotencyOptions{Name: "idempotency", Header: "X-Request-Key"})
	if err != nil {
		t.Fatal(err)
	}
	client := newJSONClient(t, fake, httpclient.Config{
		Header:     http.Header{"X-Request-Key": {"fixed-for-every-operation"}},
		Middleware: idempotency,
	})

	_, err = httpclient.PostJSON[jsonWidget](context.Background(), client, "widgets", jsonWidget{})
	if !errors.Is(err, httpclient.ErrInvalidIdempotencyKey) {
		t.Fatalf("PostJSON() error = %v; want ErrInvalidIdempotencyKey", err)
	}
	if sent := fake.Requests(); len(sent) != 0 {
		t.Fatalf("sent %d requests, want none", len(sent))
	}
}

func TestNewRejectsMiddlewareConflictingWithJSONGuard(t *testing.T) {
	t.Parallel()

	conflict, err := httpclient.NewTransportMiddleware(httpclient.MiddlewareOptions{
		Name: "json-default-header-origin", Scope: httpclient.ScopeAttempt, Layer: httpclient.MiddlewareOneShot,
	}, func(request *http.Request, next httpclient.Next) (*http.Response, error) { return next(request) })
	if err != nil {
		t.Fatal(err)
	}
	client, err := httpclient.New(httpclient.Config{
		BaseURL:    "https://api.example.test/",
		Header:     http.Header{"X-Tenant": {"acme"}},
		Transport:  httpclienttest.NewFake(t),
		Middleware: []httpclient.Middleware{conflict},
	})
	if !errors.Is(err, httpclient.ErrInvalidConfig) || client != nil {
		t.Fatalf("New() = %v, %v; want ErrInvalidConfig at construction", client, err)
	}
}

// advancingClock is a RetryClock whose Wait advances time instantly. When
// onWait is set it runs it and then waits for cancellation.
type advancingClock struct {
	mu     sync.Mutex
	now    time.Time
	onWait func()
}

func (clock *advancingClock) Now() time.Time {
	clock.mu.Lock()
	defer clock.mu.Unlock()
	return clock.now
}

func (clock *advancingClock) Wait(ctx context.Context, delay time.Duration) error {
	clock.mu.Lock()
	clock.now = clock.now.Add(delay)
	onWait := clock.onWait
	clock.mu.Unlock()
	if onWait != nil {
		onWait()
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func TestJSONHelpersKeepFinalStatusOnBudgetAndCancellationStops(t *testing.T) {
	t.Parallel()

	t.Run("elapsed budget", func(t *testing.T) {
		t.Parallel()

		fake := httpclienttest.NewFake(t)
		fake.Respond(http.MethodGet, "/v1/widgets/1", httpclienttest.Response{
			Status: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": {"5"}},
		})
		retry, err := httpclient.NewRetryMiddleware(httpclient.RetryOptions{
			Name: "retry", MaximumAttempts: 5, MaximumElapsed: 6 * time.Second,
			Clock: &advancingClock{now: time.Unix(1_700_000_000, 0)},
		})
		if err != nil {
			t.Fatal(err)
		}
		client := newJSONClient(t, fake, httpclient.Config{Middleware: []httpclient.Middleware{retry}})

		_, err = httpclient.GetJSON[jsonWidget](context.Background(), client, "widgets/1")
		var budget *goretry.BudgetError
		var statusErr *httpclient.HTTPStatusError
		if !errors.As(err, &budget) || !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("GetJSON() error = %v; want BudgetError joined with *HTTPStatusError 503", err)
		}
	})

	t.Run("cancellation during backoff", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		fake := httpclienttest.NewFake(t)
		fake.Respond(http.MethodGet, "/v1/widgets/1", httpclienttest.Response{Status: http.StatusServiceUnavailable})
		retry, err := httpclient.NewRetryMiddleware(httpclient.RetryOptions{
			Name: "retry", MaximumAttempts: 3,
			Clock: &advancingClock{now: time.Unix(1_700_000_000, 0), onWait: cancel},
		})
		if err != nil {
			t.Fatal(err)
		}
		client := newJSONClient(t, fake, httpclient.Config{Middleware: []httpclient.Middleware{retry}})

		_, err = httpclient.GetJSON[jsonWidget](ctx, client, "widgets/1")
		var contextErr *goretry.ContextError
		var statusErr *httpclient.HTTPStatusError
		if !errors.As(err, &contextErr) || !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("GetJSON() error = %v; want ContextError joined with *HTTPStatusError 503", err)
		}
	})
}
