// Package httpretry sends the HTTP requests of the state stores that speak
// to their service's REST API, retrying what a moment may fix.
//
// Retrying a state write is safe: every write is conditional on the version
// it replaces, so a retry of a write that already landed fails as a
// conflict, and the state's merge then makes it again harmlessly.
package httpretry

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Tries is how many times a request is sent before its error is returned.
const Tries = 4

// Do sends the request newReq builds, retrying network errors, 408, 429 and
// 5xx with backoff, and hands the first other response to handle.
func Do(ctx context.Context, client *http.Client, newReq func() (*http.Request, error), handle func(*http.Response) error) error {
	wait := 200 * time.Millisecond

	for try := 1; ; try++ {
		req, err := newReq()
		if err != nil {
			return err
		}

		resp, err := client.Do(req)
		if err == nil && !retryable(resp.StatusCode) {
			defer func() { _ = resp.Body.Close() }()
			return handle(resp)
		}

		if err == nil {
			err = Failed(resp)
			_ = resp.Body.Close()
		}
		if try == Tries || ctx.Err() != nil {
			return err
		}

		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		wait *= 2
	}
}

func retryable(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

// Failed describes an unexpected response, with the start of its body.
func Failed(resp *http.Response) error {
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return fmt.Errorf("%s %s: %s: %s", resp.Request.Method, resp.Request.URL.Redacted(), resp.Status, bytes.TrimSpace(msg))
}

// ReadLimited reads a response body of at most limit bytes.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the state is larger than %d bytes", limit)
	}

	return data, nil
}
