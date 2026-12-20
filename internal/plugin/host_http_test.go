package plugin

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestPluginRedirectPolicy(t *testing.T) {
	c := SafeHTTPClient{AllowedHosts: []string{"one.test", "two.test"}}
	via := []*http.Request{httptest.NewRequest("GET", "https://one.test", nil)}
	for target, allowed := range map[string]bool{"https://two.test": true, "http://one.test": false, "https://two.test:444": false, "https://other.test": false} {
		if (c.checkRedirect(httptest.NewRequest("GET", target, nil), via) == nil) != allowed {
			t.Fatal(target)
		}
	}
}

func TestPluginBindingReusesOnlyItsOwnConnections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer srv.Close()
	var dials atomic.Int32
	for i := int32(1); i <= 2; i++ {
		c := &SafeHTTPClient{AllowedHosts: []string{"one.test"}}
		tr := c.httpClient().Transport.(*http.Transport)
		defer tr.CloseIdleConnections()
		// Route only this test transport to the local fixture.
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			dials.Add(1)
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}
		for range 2 {
			status, body, err := c.Do(t.Context(), "GET", "http://one.test", nil)
			if err != nil || status != 200 || string(body) != "ok" {
				t.Fatal(status, string(body), err)
			}
		}
		if _, _, err := c.Do(t.Context(), "GET", "http://other.test", nil); err == nil {
			t.Fatal("ungranted host")
		}
		if dials.Load() != i {
			t.Fatal("unexpected dial count", dials.Load())
		}
	}
}
