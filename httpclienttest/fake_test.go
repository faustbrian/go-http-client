package httpclienttest_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/faustbrian/go-http-client/v3/httpclienttest"
)

// recorder is a TB that captures failures so tests can assert that the Fake
// reports them.
type recorder struct {
	mu       sync.Mutex
	failures []string
}

func (*recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *recorder) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.failures...)
}

func send(t *testing.T, transport http.RoundTripper, method string, target string, body string) (*http.Response, error) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request, err := http.NewRequestWithContext(context.Background(), method, target, reader)
	if err != nil {
		t.Fatal(err)
	}

	return transport.RoundTrip(request)
}

func readBody(t *testing.T, response *http.Response) string {
	t.Helper()
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}

	return string(body)
}

func TestFakeAnswersMatchingStub(t *testing.T) {
	t.Parallel()

	failures := &recorder{}
	fake := httpclienttest.NewFake(failures)
	fake.Respond(http.MethodGet, "/widgets/*", httpclienttest.Response{
		Status: http.StatusAccepted,
		Header: http.Header{"X-Trace": {"abc"}},
		Body:   []byte("ok"),
	})

	response, err := send(t, fake, http.MethodGet, "https://api.example.test/widgets/42?secret=1", "")
	if err != nil {
		t.Fatalf("RoundTrip() error = %v", err)
	}
	if response.StatusCode != http.StatusAccepted || response.Status != "202 Accepted" ||
		response.Header.Get("X-Trace") != "abc" || response.ContentLength != 2 ||
		response.Header.Get("Content-Length") != "2" || response.Request == nil {
		t.Fatalf("response = %+v", response)
	}
	if body := readBody(t, response); body != "ok" {
		t.Fatalf("body = %q", body)
	}
	if got := failures.messages(); len(got) != 0 {
		t.Fatalf("failures = %q", got)
	}
}

func TestFakeDefaultsStatusAndHeaders(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(&recorder{})
	fake.Respond("*", "/", httpclienttest.Response{})
	response, err := send(t, fake, http.MethodDelete, "https://api.example.test/", "")
	if err != nil || response.StatusCode != http.StatusOK || response.Header == nil {
		t.Fatalf("RoundTrip() = %+v, %v", response, err)
	}
	if body := readBody(t, response); body != "" {
		t.Fatalf("body = %q", body)
	}
}

func TestFakeServesSequenceThenRepeatsLast(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(&recorder{})
	fake.Respond(http.MethodGet, "/status",
		httpclienttest.Response{Status: http.StatusServiceUnavailable},
		httpclienttest.JSON(http.StatusOK, `{"ready":true}`),
	)

	var got []string
	for range 3 {
		response, err := send(t, fake, http.MethodGet, "https://api.example.test/status", "")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d %s %s", response.StatusCode, response.Header.Get("Content-Type"), readBody(t, response)))
	}
	want := []string{
		"503  ",
		`200 application/json {"ready":true}`,
		`200 application/json {"ready":true}`,
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("sequence = %q, want %q", got, want)
	}
}

func TestFakeUsesFirstMatchingStub(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(&recorder{})
	fake.Respond(http.MethodGet, "/widgets/special", httpclienttest.Response{Body: []byte("special")})
	fake.Respond(http.MethodGet, "/widgets/*", httpclienttest.Response{Body: []byte("any")})
	fake.Respond(http.MethodPost, "/widgets/*", httpclienttest.Response{Body: []byte("post")})

	for target, want := range map[string]string{
		"GET /widgets/special": "special",
		"GET /widgets/other":   "any",
		"POST /widgets/other":  "post",
	} {
		method, requestPath, _ := strings.Cut(target, " ")
		response, err := send(t, fake, method, "https://api.example.test"+requestPath, "")
		if err != nil {
			t.Fatal(err)
		}
		if body := readBody(t, response); body != want {
			t.Fatalf("%s body = %q, want %q", target, body, want)
		}
	}
}

func TestFakeFailsUnexpectedRequestWithoutLeakingQuery(t *testing.T) {
	t.Parallel()

	failures := &recorder{}
	fake := httpclienttest.NewFake(failures)
	fake.Respond(http.MethodGet, "/widgets", httpclienttest.Response{})

	for _, target := range []string{
		"POST https://api.example.test/widgets?token=secret",
		"GET https://api.example.test/gadgets?token=secret",
	} {
		method, url, _ := strings.Cut(target, " ")
		response, err := send(t, fake, method, url, "")
		if response != nil || !errors.Is(err, httpclienttest.ErrUnexpectedRequest) {
			t.Fatalf("%s = %v, %v; want ErrUnexpectedRequest", target, response, err)
		}
	}
	got := failures.messages()
	want := []string{
		"httpclienttest: unexpected request POST /widgets",
		"httpclienttest: unexpected request GET /gadgets",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("failures = %q, want %q", got, want)
	}
	if requests := fake.Requests(); len(requests) != 2 {
		t.Fatalf("recorded %d requests, want 2 including unexpected ones", len(requests))
	}
}

func TestFakeRejectsNilRequest(t *testing.T) {
	t.Parallel()

	failures := &recorder{}
	fake := httpclienttest.NewFake(failures)
	if _, err := fake.RoundTrip(nil); !errors.Is(err, httpclienttest.ErrUnexpectedRequest) || len(failures.messages()) != 1 {
		t.Fatalf("RoundTrip(nil) error = %v, failures = %q", err, failures.messages())
	}
}

func TestFakeRecordsIndependentRequestCopies(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(&recorder{})
	fake.Respond(http.MethodPost, "/widgets", httpclienttest.Response{Status: http.StatusCreated})

	body := &closeTracker{Reader: strings.NewReader(`{"name":"bolt"}`)}
	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://api.example.test/widgets?page=2", body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Tenant", "acme")
	response, err := fake.RoundTrip(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = readBody(t, response)
	if !body.closed {
		t.Fatal("request body was not closed")
	}

	requests := fake.Requests()
	if len(requests) != 1 {
		t.Fatalf("recorded %d requests", len(requests))
	}
	recorded := requests[0]
	if recorded.Method != http.MethodPost || recorded.URL.String() != "https://api.example.test/widgets?page=2" ||
		recorded.Header.Get("X-Tenant") != "acme" || string(recorded.Body) != `{"name":"bolt"}` {
		t.Fatalf("recorded = %+v", recorded)
	}

	recorded.URL.Path = "/changed"
	recorded.Header.Set("X-Tenant", "changed")
	recorded.Body[0] = 'X'
	again := fake.Requests()[0]
	if again.URL.Path != "/widgets" || again.Header.Get("X-Tenant") != "acme" || string(again.Body) != `{"name":"bolt"}` {
		t.Fatalf("Requests() aliased recorded state: %+v", again)
	}
}

func TestFakeCopiesStubbedResponses(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(&recorder{})
	stubbed := httpclienttest.Response{Header: http.Header{"X-Value": {"a"}}, Body: []byte("a")}
	fake.Respond(http.MethodGet, "/", stubbed)
	stubbed.Header.Set("X-Value", "b")
	stubbed.Body[0] = 'b'

	for range 2 {
		response, err := send(t, fake, http.MethodGet, "https://api.example.test/", "")
		if err != nil {
			t.Fatal(err)
		}
		if response.Header.Get("X-Value") != "a" {
			t.Fatalf("header = %q", response.Header.Get("X-Value"))
		}
		response.Header.Set("X-Value", "mutated")
		if body := readBody(t, response); body != "a" {
			t.Fatalf("body = %q", body)
		}
	}
}

func TestFakeRejectsOversizedRequestBody(t *testing.T) {
	t.Parallel()

	failures := &recorder{}
	fake := httpclienttest.NewFake(failures)
	fake.Respond(http.MethodPost, "/upload", httpclienttest.Response{})
	body := strings.Repeat("x", httpclienttest.MaximumRecordedBodyBytes+1)

	response, err := send(t, fake, http.MethodPost, "https://api.example.test/upload", body)
	if response != nil || !errors.Is(err, httpclienttest.ErrRequestBodyTooLarge) || len(failures.messages()) != 1 {
		t.Fatalf("RoundTrip() = %v, %v; failures %q", response, err, failures.messages())
	}
	if requests := fake.Requests(); len(requests) != 0 {
		t.Fatalf("recorded %d requests", len(requests))
	}

	exact := strings.Repeat("x", httpclienttest.MaximumRecordedBodyBytes)
	if response, err := send(t, fake, http.MethodPost, "https://api.example.test/upload", exact); err != nil {
		t.Fatalf("body at the limit: %v", err)
	} else {
		_ = readBody(t, response)
	}
}

func TestFakeReturnsContextErrorWithoutAnswering(t *testing.T) {
	t.Parallel()

	failures := &recorder{}
	fake := httpclienttest.NewFake(failures)
	fake.Respond(http.MethodGet, "/", httpclienttest.Response{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.example.test/", nil)
	if err != nil {
		t.Fatal(err)
	}

	if response, err := fake.RoundTrip(request); response != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("RoundTrip() = %v, %v; want context.Canceled", response, err)
	}
	if len(failures.messages()) != 0 || len(fake.Requests()) != 0 {
		t.Fatalf("failures = %q, requests = %d", failures.messages(), len(fake.Requests()))
	}
}

func TestFakeRespondRejectsInvalidStubs(t *testing.T) {
	t.Parallel()

	failures := &recorder{}
	fake := httpclienttest.NewFake(failures)
	fake.Respond(http.MethodGet, "/[", httpclienttest.Response{})
	fake.Respond(http.MethodGet, "/empty")
	if len(failures.messages()) != 2 {
		t.Fatalf("failures = %q, want two", failures.messages())
	}

	if _, err := send(t, fake, http.MethodGet, "https://api.example.test/empty", ""); !errors.Is(err, httpclienttest.ErrUnexpectedRequest) {
		t.Fatalf("invalid stub was registered: %v", err)
	}
}

func TestFakeAssertions(t *testing.T) {
	t.Parallel()

	failures := &recorder{}
	fake := httpclienttest.NewFake(failures)
	fake.Respond("*", "/widgets/*", httpclienttest.Response{})
	for _, method := range []string{http.MethodGet, http.MethodGet, http.MethodDelete} {
		response, err := send(t, fake, method, "https://api.example.test/widgets/1", "")
		if err != nil {
			t.Fatal(err)
		}
		_ = readBody(t, response)
	}

	fake.AssertSent(http.MethodGet, "/widgets/*")
	fake.AssertSent("*", "/widgets/1")
	fake.AssertNotSent(http.MethodPost, "/widgets/*")
	fake.AssertSentCount(http.MethodGet, "/widgets/1", 2)
	fake.AssertSentCount("*", "/widgets/*", 3)
	if got := failures.messages(); len(got) != 0 {
		t.Fatalf("passing assertions reported %q", got)
	}

	fake.AssertSent(http.MethodPost, "/widgets/*")
	fake.AssertNotSent(http.MethodDelete, "/widgets/1")
	fake.AssertSentCount(http.MethodGet, "/widgets/1", 1)
	fake.AssertSent(http.MethodGet, "/[")
	want := []string{
		"httpclienttest: no request matched POST /widgets/*",
		"httpclienttest: 1 request(s) matched DELETE /widgets/1, want none",
		"httpclienttest: 2 request(s) matched GET /widgets/1, want 1",
		`httpclienttest: invalid path glob "/[": syntax error in pattern`,
	}
	if got := failures.messages(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("failures = %q, want %q", got, want)
	}
}

func TestFakeIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	fake := httpclienttest.NewFake(t)
	fake.Respond(http.MethodGet, "/", httpclienttest.Response{}, httpclienttest.Response{Status: http.StatusCreated})
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.example.test/", nil)
			if err != nil {
				t.Error(err)
				return
			}
			response, err := fake.RoundTrip(request)
			if err != nil {
				t.Error(err)
				return
			}
			_ = response.Body.Close()
		})
	}
	group.Wait()
	fake.AssertSentCount(http.MethodGet, "/", 16)
	if len(fake.Requests()) != 16 {
		t.Fatalf("recorded %d requests", len(fake.Requests()))
	}
}

type closeTracker struct {
	io.Reader
	closed bool
}

func (tracker *closeTracker) Close() error {
	tracker.closed = true
	return nil
}
