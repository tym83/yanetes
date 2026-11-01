package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRunCountsFailuresOfDifferentTypes(t *testing.T) {
	var calls atomic.Int64
	m := run("mixed failures", 40, 8, func(i int) error {
		calls.Add(1)
		if i%2 == 0 {
			return errors.New("ordinary failure")
		}
		return &http.ProtocolError{ErrorString: "protocol failure"}
	})
	if calls.Load() != 40 || m.Failed != 40 || m.PerSecond != 0 || m.FirstError == "" {
		t.Fatalf("incorrect failed-run measurement: %+v, calls=%d", m, calls.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWireMeasurementUsesActualResponse(t *testing.T) {
	wire := &wireStats{types: map[string]int{}}
	transport := &measuredTransport{next: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Accept") != "application/vnd.kubernetes.protobuf" {
			return nil, fmt.Errorf("request was changed")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader("{\"items\":[]}"))}, nil
	}), wire: wire}
	req, _ := http.NewRequest("GET", "https://example.invalid/api/v1/nodes", nil)
	req.Header.Set("Accept", "application/vnd.kubernetes.protobuf")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	bytes, formats := wire.snapshot()
	if bytes != 12 || formats["application/json"] != 1 || len(formats) != 1 {
		t.Fatalf("bytes=%d formats=%v", bytes, formats)
	}
	wire.reset()
	bytes, formats = wire.snapshot()
	if bytes != 0 || len(formats) != 0 {
		t.Fatalf("measurement leaked across runs: bytes=%d formats=%v", bytes, formats)
	}
}
