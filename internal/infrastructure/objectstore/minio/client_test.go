package minio

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestOpenObjectStreamsObject(t *testing.T) {
	client := &Client{
		baseURL:    "http://minio.invalid",
		bucketName: "my bucket",
		httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if got, want := r.URL.EscapedPath(), "/my%20bucket/a%20folder/nested/file%20name.txt"; got != want {
				t.Fatalf("request path = %q, want %q", got, want)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Body:       io.NopCloser(strings.NewReader("HEADER|A\nBODY|1\n")),
				Header:     make(http.Header),
				Request:    r,
			}, nil
		})},
	}
	stream, err := client.OpenObject(context.Background(), "/a folder//nested/", "file name.txt")
	if err != nil {
		t.Fatalf("OpenObject() error = %v", err)
	}
	defer stream.Close()
	body, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if got, want := string(body), "HEADER|A\nBODY|1\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestOpenObjectReturnsHTTPError(t *testing.T) {
	client := &Client{
		baseURL:    "http://minio.invalid",
		bucketName: "bucket",
		httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Status:     "404 Not Found",
				Body:       io.NopCloser(strings.NewReader("not found")),
				Header:     make(http.Header),
				Request:    r,
			}, nil
		})},
	}
	_, err := client.OpenObject(context.Background(), "path", "missing.txt")
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("OpenObject() error = %v, want HTTP 404", err)
	}
}

func TestNewValidatesConfiguration(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		bucket  string
	}{
		{name: "missing base URL", bucket: "bucket"},
		{name: "missing bucket", baseURL: "http://minio"},
		{name: "unsupported scheme", baseURL: "ftp://minio", bucket: "bucket"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.baseURL, tt.bucket, time.Second); err == nil {
				t.Fatal("New() error = nil, want configuration error")
			}
		})
	}
}
