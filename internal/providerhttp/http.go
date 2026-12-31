// Package providerhttp is the bounded, non-redirecting Go provider transport.
// Provider bodies and transport errors must never become diagnostics.
package providerhttp

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Do executes one request without retries or redirects. The caller owns its
// context/deadline. HTTP failures return only the status, never the body or URL.
func Do(req *http.Request, timeout time.Duration, maxResponseBytes int64) ([]byte, error) {
	response, err := Open(req, nil, timeout)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return nil, errors.New("provider response could not be read")
	}
	if int64(len(raw)) > maxResponseBytes {
		return nil, errors.New("provider response is too large")
	}
	return raw, nil
}

// Open is Do for a caller that needs the headers or reads a stream: it returns
// a 2xx response whose body the caller must bound and close. The timeout also
// covers reading the body. A nil transport is http.DefaultTransport.
func Open(req *http.Request, transport http.RoundTripper, timeout time.Duration) (*http.Response, error) {
	response, err := (&http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return nil, errors.New("provider request failed")
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		response.Body.Close()
		return nil, &StatusError{Code: response.StatusCode}
	}
	return response, nil
}

type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("provider returned HTTP %d", e.Code) }
