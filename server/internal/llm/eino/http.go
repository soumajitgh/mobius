package eino

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func (f *Factory) transport() http.RoundTripper {
	if f.client.Transport != nil {
		return f.client.Transport
	}
	return http.DefaultTransport
}

func readRequestJSON(req *http.Request, value any) error {
	defer req.Body.Close()
	return json.NewDecoder(req.Body).Decode(value)
}

func setRequestJSON(req *http.Request, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	req.ContentLength = int64(len(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.Body, _ = req.GetBody()
	return nil
}
