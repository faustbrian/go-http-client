package httpclient

import (
	"bytes"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
)

func TestReadResponseBytesPreservesRawPayloadAndCloses(t *testing.T) {
	t.Parallel()
	payload := []byte{0, 0xff, '\n', '{', '}'}
	for _, variant := range []string{"ordinary", "empty", "missing-media", "invalid-media", "declared-length", "semantic-empty"} {
		t.Run(variant, func(t *testing.T) {
			var closed atomic.Int64
			want := payload
			if variant == "empty" {
				want = nil
			}
			response := &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     http.Header{"Content-Type": {"text/plain"}},
				Body:       &responseTestBody{Reader: bytes.NewReader(want), closed: &closed},
			}
			switch variant {
			case "missing-media":
				response.Header.Del("Content-Type")
			case "invalid-media":
				response.Header.Set("Content-Type", "not a media type")
			case "declared-length":
				response.ContentLength = 1
				response.Header.Set("Content-Length", "1")
			case "semantic-empty":
				response.StatusCode = http.StatusNoContent
				response.Request = &http.Request{Method: http.MethodHead}
			}
			body, err := ReadResponseBytes(response, ReadOptions{MaximumBodyBytes: 8})
			if err != nil || !bytes.Equal(body, want) {
				t.Fatalf("raw response = %x, %v; want %x", body, err, want)
			}
			if closed.Load() != 1 {
				t.Fatalf("body closed %d times, want once", closed.Load())
			}
		})
	}
}

func TestReadResponseBytesEnforcesInclusiveBoundAndOneByteProbe(t *testing.T) {
	t.Parallel()
	for _, size := range []int{7, 8, 9, 32} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			var closed atomic.Int64
			reader := &rawByteCounter{Reader: strings.NewReader(strings.Repeat("x", size))}
			response := &http.Response{Body: &responseTestBody{Reader: reader, closed: &closed}}
			body, err := ReadResponseBytes(response, ReadOptions{MaximumBodyBytes: 8})
			if size <= 8 {
				if err != nil || len(body) != size {
					t.Fatalf("size %d: bytes=%d error=%v", size, len(body), err)
				}
			} else {
				var limit *ResponseLimitError
				if !errors.Is(err, ErrResponseBodyLimit) || !errors.As(err, &limit) || limit.Limit != 8 || body != nil {
					t.Fatalf("size %d: partial data or wrong limit error: bytes=%d error=%v", size, len(body), err)
				}
			}
			if reader.read != min(size, 9) || closed.Load() != 1 {
				t.Fatalf("size %d: consumed=%d closes=%d", size, reader.read, closed.Load())
			}
		})
	}
}

func TestReadResponseBytesSeparatesReadAndClosePolicy(t *testing.T) {
	t.Parallel()
	readFailure := errors.New("private-reader-canary")
	closeFailure := errors.New("private-close-canary")
	for _, test := range []struct {
		name        string
		readFailure bool
	}{
		{name: "close-reported"},
		{name: "both-reported", readFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var closed atomic.Int64
			var reader io.Reader = strings.NewReader("partial")
			if test.readFailure {
				reader = io.MultiReader(reader, &responseErrorReader{err: readFailure})
			}
			response := &http.Response{Body: &responseTestBody{Reader: reader, closed: &closed, closeErr: closeFailure}}
			body, err := ReadResponseBytes(response, ReadOptions{MaximumBodyBytes: 64})
			if errors.Is(err, readFailure) != test.readFailure || !errors.Is(err, closeFailure) {
				t.Fatalf("wrong retained error causes: %v", err)
			}
			if test.readFailure && body != nil || !test.readFailure && string(body) != "partial" {
				t.Fatalf("partial output policy: %q", body)
			}
			if err != nil && strings.Contains(err.Error(), "private-") || closed.Load() != 1 {
				t.Fatalf("rendered private cause or wrong close count: %v, %d", err, closed.Load())
			}
		})
	}
}

func TestReadResponseBytesValidatesLimitsAndNilBodies(t *testing.T) {
	t.Parallel()
	var typedNil *responseTestBody
	for _, response := range []*http.Response{nil, {}, {Body: typedNil}} {
		if body, err := ReadResponseBytes(response, ReadOptions{}); !errors.Is(err, ErrInvalidResponsePolicy) || body != nil {
			t.Fatalf("nil input: bytes=%d error=%v", len(body), err)
		}
	}
	for _, maximum := range []int64{-1, (1 << 30) + 1} {
		var closed atomic.Int64
		reader := &rawByteCounter{Reader: strings.NewReader("never read")}
		response := &http.Response{Body: &responseTestBody{Reader: reader, closed: &closed}}
		if _, err := ReadResponseBytes(response, ReadOptions{MaximumBodyBytes: maximum}); !errors.Is(err, ErrInvalidResponsePolicy) || reader.read != 0 || closed.Load() != 1 {
			t.Fatalf("invalid bound %d: consumed=%d closes=%d error=%v", maximum, reader.read, closed.Load(), err)
		}
	}
	response := &http.Response{Body: io.NopCloser(strings.NewReader(strings.Repeat("x", (8<<20)+1)))}
	if body, err := ReadResponseBytes(response, ReadOptions{}); !errors.Is(err, ErrResponseBodyLimit) || body != nil {
		t.Fatalf("default bound: bytes=%d error=%v", len(body), err)
	}
}

func TestReadResponseBytesNeverRendersReaderWrappedLimit(t *testing.T) {
	t.Parallel()
	cause := errors.Join(errors.New("private-reader-canary"), ErrResponseBodyLimit)
	var closed atomic.Int64
	response := &http.Response{Body: &responseTestBody{
		Reader: &responseErrorReader{err: cause}, closed: &closed,
	}}
	body, err := ReadResponseBytes(response, ReadOptions{})
	if !errors.Is(err, cause) || !errors.Is(err, ErrResponseBodyLimit) || body != nil || closed.Load() != 1 {
		t.Fatalf("reader error lost identity, partial bytes or ownership: bytes=%d closes=%d error=%v", len(body), closed.Load(), err)
	}
	if strings.Contains(err.Error(), "private-reader-canary") {
		t.Fatal("raw reader limit cause was rendered")
	}
}

func TestDecodeResponseNeverRendersReaderWrappedLimit(t *testing.T) {
	t.Parallel()
	for name, decode := range map[string]func(*http.Response) error{
		"custom": func(response *http.Response) error {
			_, err := DecodeResponse(response, DecodeOptions{ExpectedMediaTypes: []string{"application/json"}}, io.ReadAll)
			return err
		},
		"json": func(response *http.Response) error {
			_, err := DecodeJSONResponse[any](response, DecodeOptions{})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			cause := errors.Join(errors.New("private-reader-canary"), ErrResponseBodyLimit)
			var closed atomic.Int64
			response := &http.Response{
				Header: http.Header{"Content-Type": {"application/json"}},
				Body:   &responseTestBody{Reader: &responseErrorReader{err: cause}, closed: &closed},
			}
			err := decode(response)
			if !errors.Is(err, cause) || !errors.Is(err, ErrResponseBodyLimit) || closed.Load() != 1 {
				t.Fatalf("decoder lost reader identity or ownership: closes=%d error=%v", closed.Load(), err)
			}
			if strings.Contains(err.Error(), "private-reader-canary") {
				t.Fatal("decoder reader limit cause was rendered")
			}
		})
	}
}

func TestReadResponseBytesRetainsAdmittedBodyOwnership(t *testing.T) {
	t.Parallel()
	var originalClosed, replacementClosed atomic.Int64
	response := &http.Response{}
	replacement := &responseTestBody{Reader: strings.NewReader("replacement"), closed: &replacementClosed}
	t.Cleanup(func() { _ = replacement.Close() })
	reader := strings.NewReader("original")
	response.Body = &responseTestBody{closed: &originalClosed, Reader: rawReadFunc(func(buffer []byte) (int, error) {
		response.Body = replacement
		return reader.Read(buffer)
	})}
	body, err := ReadResponseBytes(response, ReadOptions{})
	if err != nil || string(body) != "original" || originalClosed.Load() != 1 || replacementClosed.Load() != 0 {
		t.Fatalf("body ownership changed: bytes=%q error=%v original=%d replacement=%d", body, err, originalClosed.Load(), replacementClosed.Load())
	}
}

func TestReadResponseBytesRetainsProbeFailure(t *testing.T) {
	t.Parallel()
	failure := errors.New("private-probe-cause")
	for _, terminal := range []error{io.EOF, failure} {
		t.Run(terminal.Error(), func(t *testing.T) {
			var closed atomic.Int64
			probe := rawReadFunc(func(buffer []byte) (int, error) {
				buffer[0] = 'y'
				return 1, terminal
			})
			body := &responseTestBody{
				Reader: io.MultiReader(strings.NewReader("x"), probe),
				closed: &closed,
			}
			got, err := ReadResponseBytes(&http.Response{Body: body}, ReadOptions{MaximumBodyBytes: 1})
			var limit *ResponseLimitError
			if got != nil || !errors.As(err, &limit) || limit.Limit != 1 || closed.Load() != 1 {
				t.Fatalf("overflow: bytes=%d error=%v closes=%d", len(got), err, closed.Load())
			}
			if errors.Is(err, failure) != (terminal == failure) || errors.Is(err, io.EOF) {
				t.Fatalf("wrong probe cause: %v", err)
			}
			if strings.Contains(err.Error(), failure.Error()) {
				t.Fatal("probe revealed private read error")
			}
		})
	}
}

func TestProbeBodyRetainsTheProbeAndBorrowsTheStream(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		input   string
		maximum int64
		want    string
		excess  bool
	}{
		{"empty", "", 4, "", false},
		{"under", "a", 2, "a", false},
		{"exact", "\x00\xff", 2, "\x00\xff", false},
		{"excess", "abcde", 2, "abc", true},
		{"large ceiling", "data", math.MaxInt64, "data", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var closed atomic.Int64
			stream := strings.NewReader(test.input)
			body := &responseTestBody{Reader: stream, closed: &closed}
			prefix, exceeded, err := ProbeBody(body, test.maximum)
			if err != nil || exceeded != test.excess || string(prefix) != test.want ||
				stream.Len() != len(test.input)-len(test.want) || closed.Load() != 0 {
				t.Fatalf("length=%d excess=%t remaining=%d closes=%d error=%v", len(prefix), exceeded, stream.Len(), closed.Load(), err)
			}
			_ = body.Close()
		})
	}
}

func TestProbeBodySeparatesReadFailureFromActualExcess(t *testing.T) {
	t.Parallel()

	private := errors.New("private-cause")
	forged := errors.Join(ErrResponseBodyLimit, private)
	for _, test := range []struct {
		name   string
		before string
		last   string
		cause  error
		excess bool
	}{
		{"before data", "", "", private, false},
		{"partial", "", "a", private, false},
		{"exact", "", "ab", private, false},
		{"reader limit", "a", "b", forged, false},
		{"overflow with failure", "ab", "c", forged, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			last := rawReadFunc(func(p []byte) (int, error) {
				return copy(p, test.last), test.cause
			})
			prefix, exceeded, err := ProbeBody(io.MultiReader(strings.NewReader(test.before), last), 2)
			if string(prefix) != test.before+test.last || exceeded != test.excess ||
				errors.Unwrap(err) != test.cause || !errors.Is(err, private) {
				t.Fatalf("length=%d excess=%t error=%v", len(prefix), exceeded, err)
			}
			if strings.Contains(err.Error(), private.Error()) {
				t.Fatal("read error revealed private data")
			}
		})
	}
}

func TestProbeBodyRejectsInvalidBudgetsAndMissingReaders(t *testing.T) {
	t.Parallel()
	var missing *strings.Reader
	source := strings.NewReader("data")
	for _, reader := range []io.Reader{nil, missing, source} {
		for _, maximum := range []int64{-1, 0, 1} {
			if reader == source && maximum > 0 {
				continue
			}
			body, exceeded, err := ProbeBody(reader, maximum)
			if body != nil || exceeded || !errors.Is(err, ErrInvalidResponsePolicy) || source.Len() != 4 {
				t.Fatalf("invalid input: length=%d excess=%t error=%v", len(body), exceeded, err)
			}
		}
	}
}

func TestReadBoundedBodyBorrowsTheSource(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		payload  string
		limit    int64
		wantRead int64
		wantErr  error
	}{
		{"empty", "", 4, 0, nil},
		{"binary", "\x00\xff", 2, 2, nil},
		{"huge ceiling on a small reply", "x", math.MaxInt64, 1, nil},
		{"invalid negative", "x", -1, 0, ErrInvalidResponsePolicy},
		{"no implicit default", "x", 0, 0, ErrInvalidResponsePolicy},
		{"one excess byte", "abcd", 2, 3, ErrResponseBodyLimit},
	} {
		t.Run(test.name, func(t *testing.T) {
			var closed atomic.Int64
			source := strings.NewReader(test.payload)
			body := &responseTestBody{Reader: source, closed: &closed}
			defer func() { _ = body.Close() }()
			data, n, err := ReadBoundedBody(body, test.limit)
			if !errors.Is(err, test.wantErr) || n != test.wantRead || n != int64(len(test.payload)-source.Len()) || closed.Load() != 0 {
				t.Fatalf("read=%d remaining=%d closes=%d error=%v", n, source.Len(), closed.Load(), err)
			}
			if err != nil && data != nil || err == nil && string(data) != test.payload {
				t.Fatalf("unexpected returned length %d", len(data))
			}
		})
	}
}

func TestReadBoundedBodyReportsConsumedBytesOnFailure(t *testing.T) {
	t.Parallel()
	cause := errors.New("private-provider-read")
	for _, size := range []int{1, 2, 3} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			reader := iotest.DataErrReader(io.MultiReader(strings.NewReader(strings.Repeat("x", size)), iotest.ErrReader(cause)))
			data, n, err := ReadBoundedBody(reader, 2)
			if data != nil || n != int64(size) || !errors.Is(err, cause) || errors.Is(err, ErrResponseBodyLimit) != (size > 2) || strings.Contains(err.Error(), cause.Error()) {
				t.Fatalf("bytes=%d read=%d error=%v", len(data), n, err)
			}
		})
	}
	var absent *bytes.Reader
	if data, n, err := ReadBoundedBody(absent, 1); data != nil || n != 0 || !errors.Is(err, ErrInvalidResponsePolicy) {
		t.Fatalf("nil source: bytes=%d read=%d error=%v", len(data), n, err)
	}
}

type rawReadFunc func([]byte) (int, error)

func (read rawReadFunc) Read(buffer []byte) (int, error) { return read(buffer) }

type rawByteCounter struct {
	io.Reader
	read int
}

func (reader *rawByteCounter) Read(buffer []byte) (int, error) {
	n, err := reader.Reader.Read(buffer)
	reader.read += n
	return n, err
}
