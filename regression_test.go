package handlers

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type regressionReaderFromRecorder struct {
	*httptest.ResponseRecorder
}

func (r *regressionReaderFromRecorder) ReadFrom(src io.Reader) (int64, error) {
	return r.Body.ReadFrom(src)
}

type regressionHijackRecorder struct {
	*httptest.ResponseRecorder
}

func (r *regressionHijackRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, nil
}

func TestLoggingReadFromSize(t *testing.T) {
	const body = "hello, world"
	recorder := &regressionReaderFromRecorder{httptest.NewRecorder()}
	logger, writer := makeLogger(recorder)

	if _, err := io.Copy(writer, strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	if got := logger.Size(); got != len(body) {
		t.Fatalf("logged size = %d, want %d", got, len(body))
	}
}

func TestLoggingHijackStatus(t *testing.T) {
	recorder := &regressionHijackRecorder{httptest.NewRecorder()}
	logger, writer := makeLogger(recorder)

	if got := logger.Status(); got != http.StatusOK {
		t.Fatalf("initial status = %d, want %d", got, http.StatusOK)
	}
	if _, _, err := writer.(http.Hijacker).Hijack(); err != nil {
		t.Fatal(err)
	}
	if got := logger.Status(); got != http.StatusSwitchingProtocols {
		t.Fatalf("status after hijack = %d, want %d", got, http.StatusSwitchingProtocols)
	}
}

func TestLoggingServeContentSize(t *testing.T) {
	const body = "hello, world"
	var logBuf bytes.Buffer
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
	})
	server := httptest.NewServer(LoggingHandler(&logBuf, handler))
	defer server.Close()

	response, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if _, err := io.ReadAll(response.Body); err != nil {
		t.Fatal(err)
	}

	fields := strings.Fields(logBuf.String())
	if len(fields) == 0 || fields[len(fields)-1] != strconv.Itoa(len(body)) {
		t.Fatalf("unexpected log line: %q", logBuf.String())
	}
}

func TestCompressReadFromHeaders(t *testing.T) {
	payload := strings.Repeat("<html><body>Hello, Gorilla!</body></html>", 32)
	recorder := &regressionReaderFromRecorder{httptest.NewRecorder()}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		if _, err := io.Copy(w, strings.NewReader(payload)); err != nil {
			t.Error(err)
		}
	})

	CompressHandler(handler).ServeHTTP(recorder, &http.Request{
		Method: http.MethodGet,
		Header: http.Header{acceptEncoding: []string{"gzip"}},
	})

	response := recorder.Result()
	if got := response.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("content encoding = %q, want gzip", got)
	}
	if got := response.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Fatalf("content type = %q, want text/html; charset=utf-8", got)
	}
	if got := response.Header.Get("Content-Length"); got != "" {
		t.Fatalf("content length = %q, want empty", got)
	}

	reader, err := gzip.NewReader(recorder.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Fatalf("decompressed body does not match payload")
	}
}

func TestLoggingCompressReadFromSize(t *testing.T) {
	payload := strings.Repeat("Gorilla!\n", 1024)
	var logBuf bytes.Buffer
	recorder := &regressionReaderFromRecorder{httptest.NewRecorder()}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		if _, err := io.Copy(w, strings.NewReader(payload)); err != nil {
			t.Error(err)
		}
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(acceptEncoding, "gzip")
	LoggingHandler(&logBuf, CompressHandler(handler)).ServeHTTP(recorder, request)

	fields := strings.Fields(logBuf.String())
	if len(fields) == 0 {
		t.Fatal("missing log line")
	}
	if got, want := fields[len(fields)-1], strconv.Itoa(recorder.Body.Len()); got != want {
		t.Fatalf("logged size = %q, want compressed size %s", got, want)
	}
}
