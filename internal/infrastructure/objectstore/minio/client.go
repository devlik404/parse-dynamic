package minio

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	baseURL    string
	bucketName string
	httpClient *http.Client
}

func New(baseURL, bucketName string, connectTimeout time.Duration) (*Client, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	bucketName = strings.Trim(strings.TrimSpace(bucketName), "/")
	if baseURL == "" || bucketName == "" {
		return nil, fmt.Errorf("MINIO_BASE_URL and MINIO_BUCKET_NAME are required")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid MINIO_BASE_URL %q", baseURL)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("MINIO_BASE_URL must use http or https")
	}
	if connectTimeout <= 0 {
		connectTimeout = 30 * time.Second
	}

	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: connectTimeout,
	}
	return &Client{
		baseURL:    baseURL,
		bucketName: bucketName,
		httpClient: &http.Client{Transport: transport},
	}, nil
}

func (c *Client) objectURL(objectPath, fileName string) string {
	parts := []string{c.baseURL, url.PathEscape(c.bucketName)}
	for _, part := range strings.Split(strings.Trim(objectPath, "/"), "/") {
		if part != "" {
			parts = append(parts, url.PathEscape(part))
		}
	}
	parts = append(parts, url.PathEscape(fileName))
	return strings.Join(parts, "/")
}

func (c *Client) OpenObject(ctx context.Context, objectPath, fileName string) (io.ReadCloser, error) {
	if strings.TrimSpace(objectPath) == "" || strings.TrimSpace(fileName) == "" {
		return nil, fmt.Errorf("MinIO path and file name are required")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.objectURL(objectPath, fileName), nil)
	if err != nil {
		return nil, fmt.Errorf("create MinIO request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get MinIO object: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("get MinIO object failed: %s", resp.Status)
	}
	return resp.Body, nil
}
