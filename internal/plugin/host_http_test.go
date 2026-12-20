package plugin

import (
	"net/http"
	"net/http/httptest"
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
