package httpclient

import (
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// upstreamTimeout limits each call to Rapid.
const upstreamTimeout = 120 * time.Second

// NewOutbound returns the client for calls to Rapid. proxyURL may be
// http://, https:// or socks5://; an empty one uses the proxy environment
// variables (HTTPS_PROXY, NO_PROXY, ...).
func NewOutbound(proxyURL string) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone() // keeps ProxyFromEnvironment
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("BRIDGE_PROXY_URL %q is not a valid proxy address, e.g. http://proxy.example.com:8080", proxyURL)
		}
		switch u.Scheme {
		case "http", "https", "socks5":
		default:
			return nil, fmt.Errorf("BRIDGE_PROXY_URL %q: the address must start with http://, https:// or socks5://", proxyURL)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{Transport: tr, Timeout: upstreamTimeout}, nil
}
