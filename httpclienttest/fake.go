// Package httpclienttest provides Fake, an in-memory http.RoundTripper for
// tests that stubs responses by method and path and records the requests it
// receives. Inject it through httpclient.Config.Transport; the package keeps
// no global state.
//
// A Fake fails the test, through the TB it was created with, when it receives
// a request that no stub matches. Recorded requests keep headers verbatim,
// including credentials, so keep a Fake and its recordings inside the test.
package httpclienttest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"sync"
)

// MaximumRecordedBodyBytes bounds the request body a Fake reads and records.
const MaximumRecordedBodyBytes = 1 << 20

var (
	// ErrUnexpectedRequest reports a request that no stub matches.
	ErrUnexpectedRequest = errors.New("httpclienttest: unexpected request")
	// ErrRequestBodyTooLarge reports a request body above MaximumRecordedBodyBytes.
	ErrRequestBodyTooLarge = errors.New("httpclienttest: request body exceeds recording limit")
)

// TB is the part of testing.TB a Fake uses to report failures. It must be
// safe for concurrent use, as *testing.T is.
type TB interface {
	// Helper marks the calling function as a test helper.
	Helper()
	// Errorf reports a failure and lets the test continue.
	Errorf(format string, args ...any)
}

// Response is one stubbed reply. A zero Status selects 200 OK. Header and
// Body are copied when the stub is registered.
type Response struct {
	// Status is the HTTP status code; zero selects 200 OK.
	Status int
	// Header is copied into the response; Content-Length is always set.
	Header http.Header
	// Body is the complete response body.
	Body []byte
}

// JSON returns a Response with status, the application/json content type and
// body as the raw JSON text.
func JSON(status int, body string) Response {
	return Response{
		Status: status,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   []byte(body),
	}
}

// Request is one recorded request. Every field is an independent copy.
type Request struct {
	// Method is the request method as sent.
	Method string
	// URL is the full request URL, including its query.
	URL *url.URL
	// Header holds the request headers verbatim, including credentials.
	Header http.Header
	// Body is the request body, at most MaximumRecordedBodyBytes.
	Body []byte
}

// Fake is an http.RoundTripper that answers from registered stubs. Create it
// with NewFake; it is safe for concurrent use.
type Fake struct {
	t TB

	mu       sync.Mutex
	stubs    []*stub
	requests []Request
}

type stub struct {
	method    string
	pathGlob  string
	responses []Response
	served    int
}

// NewFake returns a Fake with no stubs that reports failures to t.
func NewFake(t TB) *Fake {
	return &Fake{t: t}
}

// Respond registers responses for requests whose method equals method, or any
// method when method is "*", and whose decoded URL path matches pathGlob under
// path.Match: "*" never crosses "/", and a literal *, ?, [ or \ needs a
// backslash escape. Stubs are tried in registration order. Matching requests receive
// responses in order and the last one repeats once the others are used. An
// invalid glob or an empty response list fails the test and registers nothing.
func (fake *Fake) Respond(method string, pathGlob string, responses ...Response) {
	fake.t.Helper()
	if _, err := path.Match(pathGlob, ""); err != nil {
		fake.t.Errorf("httpclienttest: invalid path glob %q: %v", pathGlob, err)
		return
	}
	if len(responses) == 0 {
		fake.t.Errorf("httpclienttest: %s %s has no responses", method, pathGlob)
		return
	}
	copied := make([]Response, len(responses))
	for index, response := range responses {
		copied[index] = Response{
			Status: response.Status,
			Header: response.Header.Clone(),
			Body:   bytes.Clone(response.Body),
		}
	}

	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.stubs = append(fake.stubs, &stub{method: method, pathGlob: pathGlob, responses: copied})
}

// RoundTrip records request and answers from the first matching stub. It
// always closes the request body. A request matching no stub fails the test
// and returns ErrUnexpectedRequest; failure messages name the method and path
// but never the query, headers or body.
func (fake *Fake) RoundTrip(request *http.Request) (*http.Response, error) {
	fake.t.Helper()
	if request == nil || request.URL == nil {
		fake.t.Errorf("httpclienttest: request or its URL is nil")
		return nil, ErrUnexpectedRequest
	}
	body, err := readRequestBody(request)
	if err != nil {
		fake.t.Errorf("httpclienttest: %s %s: %v", request.Method, request.URL.Path, err)
		return nil, err
	}
	if err := request.Context().Err(); err != nil {
		return nil, err
	}
	recorded := Request{
		Method: request.Method,
		URL:    cloneURL(request.URL),
		Header: request.Header.Clone(),
		Body:   body,
	}

	fake.mu.Lock()
	fake.requests = append(fake.requests, recorded)
	response, matched := fake.next(request.Method, request.URL.Path)
	fake.mu.Unlock()

	if !matched {
		fake.t.Errorf("httpclienttest: unexpected request %s %s", request.Method, request.URL.Path)
		return nil, fmt.Errorf("%w: %s %s", ErrUnexpectedRequest, request.Method, request.URL.Path)
	}

	return response.build(request), nil
}

// next returns the matching stub's current response; fake.mu must be held.
func (fake *Fake) next(method string, requestPath string) (Response, bool) {
	for _, candidate := range fake.stubs {
		if !candidate.matches(method, requestPath) {
			continue
		}
		index := min(candidate.served, len(candidate.responses)-1)
		candidate.served++

		return candidate.responses[index], true
	}

	return Response{}, false
}

func (candidate *stub) matches(method string, requestPath string) bool {
	return methodMatches(candidate.method, method) && pathMatches(candidate.pathGlob, requestPath)
}

func methodMatches(pattern string, method string) bool {
	return pattern == "*" || pattern == method
}

func pathMatches(pattern string, requestPath string) bool {
	// Respond validated the pattern, so Match cannot return ErrBadPattern.
	matched, _ := path.Match(pattern, requestPath)
	return matched
}

// Requests returns copies of every recorded request in arrival order,
// including unexpected ones.
func (fake *Fake) Requests() []Request {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	copies := make([]Request, len(fake.requests))
	for index, recorded := range fake.requests {
		copies[index] = Request{
			Method: recorded.Method,
			URL:    cloneURL(recorded.URL),
			Header: recorded.Header.Clone(),
			Body:   bytes.Clone(recorded.Body),
		}
	}

	return copies
}

// AssertSent fails the test unless at least one recorded request matches
// method and pathGlob under the Respond matching rules; "*" in pathGlob never
// crosses "/", so "/v1/*" does not match "/v1/widgets/42".
func (fake *Fake) AssertSent(method string, pathGlob string) {
	fake.t.Helper()
	if count, ok := fake.count(method, pathGlob); ok && count == 0 {
		fake.t.Errorf("httpclienttest: no request matched %s %s", method, pathGlob)
	}
}

// AssertNotSent fails the test if any recorded request matches method and
// pathGlob. "*" in pathGlob never crosses "/", so "*" alone matches no
// absolute path; check len(Requests()) to assert that nothing was sent.
func (fake *Fake) AssertNotSent(method string, pathGlob string) {
	fake.t.Helper()
	if count, ok := fake.count(method, pathGlob); ok && count != 0 {
		fake.t.Errorf("httpclienttest: %d request(s) matched %s %s, want none", count, method, pathGlob)
	}
}

// AssertSentCount fails the test unless exactly want recorded requests match
// method and pathGlob, where "*" never crosses "/".
func (fake *Fake) AssertSentCount(method string, pathGlob string, want int) {
	fake.t.Helper()
	if count, ok := fake.count(method, pathGlob); ok && count != want {
		fake.t.Errorf("httpclienttest: %d request(s) matched %s %s, want %d", count, method, pathGlob, want)
	}
}

func (fake *Fake) count(method string, pathGlob string) (int, bool) {
	fake.t.Helper()
	if _, err := path.Match(pathGlob, ""); err != nil {
		fake.t.Errorf("httpclienttest: invalid path glob %q: %v", pathGlob, err)
		return 0, false
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	count := 0
	for _, recorded := range fake.requests {
		if methodMatches(method, recorded.Method) && pathMatches(pathGlob, recorded.URL.Path) {
			count++
		}
	}

	return count, true
}

func readRequestBody(request *http.Request) ([]byte, error) {
	if request.Body == nil || request.Body == http.NoBody {
		return nil, nil
	}
	defer func() { _ = request.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(request.Body, MaximumRecordedBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read request body: %w", err)
	}
	if len(body) > MaximumRecordedBodyBytes {
		return nil, ErrRequestBodyTooLarge
	}

	return body, nil
}

func cloneURL(value *url.URL) *url.URL {
	copied := *value
	if value.User != nil {
		user := *value.User
		copied.User = &user
	}

	return &copied
}

func (response Response) build(request *http.Request) *http.Response {
	status := response.Status
	if status == 0 {
		status = http.StatusOK
	}
	header := response.Header.Clone()
	if header == nil {
		header = make(http.Header)
	}
	body := bytes.Clone(response.Body)
	header.Set("Content-Length", strconv.Itoa(len(body)))

	return &http.Response{
		Status:        strconv.Itoa(status) + " " + http.StatusText(status),
		StatusCode:    status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       request,
	}
}
