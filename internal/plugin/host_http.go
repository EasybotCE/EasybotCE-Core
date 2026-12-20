package plugin

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// SafeHTTPClient is the only network path exposed to plugins. The host allowlist
// is granted per server binding and is always enforced: an empty allowlist denies
// every request rather than allowing all traffic.
type SafeHTTPClient struct {
	AllowedHosts []string
	MaxBody      int64
	Timeout      time.Duration
	once         sync.Once
	client       *http.Client
}

const defaultPluginHTTPBodyLimit = 2 << 20

func (c *SafeHTTPClient) Do(ctx context.Context, method, rawURL string, body []byte) (int, []byte, error) {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead:
	default:
		return 0, nil, errors.New("HTTP method is not allowed")
	}
	target, err := url.Parse(rawURL)
	if err != nil || (target.Scheme != "https" && target.Scheme != "http") {
		return 0, nil, errors.New("only http(s) URLs are allowed")
	}
	if target.User != nil {
		return 0, nil, errors.New("URL credentials are not allowed")
	}
	host := strings.ToLower(target.Hostname())
	if !defaultHTTPPort(target) || !c.allowedHost(host) {
		return 0, nil, errors.New("HTTP host is not granted for this server")
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("User-Agent", "EasybotCE-Plugin/1")
	response, err := c.httpClient().Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	limit := c.MaxBody
	if limit <= 0 {
		limit = defaultPluginHTTPBodyLimit
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return 0, nil, err
	}
	if int64(len(payload)) > limit {
		return 0, nil, errors.New("HTTP response exceeds the body limit")
	}
	return response.StatusCode, payload, nil
}

// A binding owns its allowlist and pool for the lifetime of the plugin VM.
func (c *SafeHTTPClient) httpClient() *http.Client {
	c.once.Do(func() {
		timeout := c.Timeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		transport := &http.Transport{
			Proxy:                  nil,
			MaxIdleConns:           8,
			MaxIdleConnsPerHost:    4,
			IdleConnTimeout:        30 * time.Second,
			ForceAttemptHTTP2:      false,
			MaxResponseHeaderBytes: 64 << 10,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				dialHost, port, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				dialHost = strings.ToLower(strings.Trim(dialHost, "[]"))
				if !c.allowedHost(dialHost) {
					return nil, errors.New("HTTP destination host is not granted")
				}
				addresses, err := net.DefaultResolver.LookupIPAddr(ctx, dialHost)
				if err != nil {
					return nil, err
				}
				dialer := net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
				var lastErr error
				for _, address := range addresses {
					if !isPublicAddress(address.IP) {
						return nil, errors.New("HTTP destination resolves to a non-public address")
					}
				}
				for _, address := range addresses {
					connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.IP.String(), port))
					if err == nil {
						return connection, nil
					}
					lastErr = err
				}
				if lastErr == nil {
					lastErr = errors.New("HTTP destination has no usable address")
				}
				return nil, lastErr
			},
		}
		c.client = &http.Client{
			Transport:     transport,
			Timeout:       timeout,
			CheckRedirect: c.checkRedirect,
		}
	})
	return c.client
}

func defaultHTTPPort(u *url.URL) bool {
	port := u.Port()
	return u.User == nil && ((u.Scheme == "http" && (port == "" || port == "80")) || (u.Scheme == "https" && (port == "" || port == "443")))
}
func (c *SafeHTTPClient) checkRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return errors.New("too many redirects")
	}
	if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && request.URL.Scheme != "https" {
		return errors.New("HTTPS downgrade is not allowed")
	}
	if !defaultHTTPPort(request.URL) || !c.allowedHost(request.URL.Hostname()) {
		return errors.New("redirect destination not granted")
	}
	return nil
}

func (c *SafeHTTPClient) allowedHost(host string) bool {
	if host == "" || len(c.AllowedHosts) == 0 {
		return false
	}
	for _, allowed := range c.AllowedHosts {
		if strings.EqualFold(host, strings.ToLower(strings.TrimSpace(allowed))) {
			return true
		}
	}
	return false
}

func isPublicAddress(address net.IP) bool {
	if address == nil || address.IsUnspecified() || address.IsLoopback() || address.IsPrivate() {
		return false
	}
	if address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsInterfaceLocalMulticast() || address.IsMulticast() {
		return false
	}
	return address.IsGlobalUnicast()
}
