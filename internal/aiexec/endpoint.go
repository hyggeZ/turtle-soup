package aiexec

import (
	"net/netip"
	"net/url"
	"strings"
)

// SecureEndpoint 只允许 HTTPS 上游。测试替身可以在本机使用 HTTP。
func SecureEndpoint(raw string) string {
	return secureEndpoint(raw, "/chat/completions")
}

// SecureEmbeddingEndpoint applies the same transport policy to the vector provider.
func SecureEmbeddingEndpoint(raw string) string {
	return secureEndpoint(raw, "/embeddings")
}

func secureEndpoint(raw, path string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	if u.Scheme != "https" {
		ip, _ := netip.ParseAddr(u.Hostname())
		if u.Scheme != "http" || (!ip.IsLoopback() && u.Hostname() != "localhost") {
			return ""
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(u.Path, path) {
		u.Path += path
	}
	u.RawPath = ""
	return u.String()
}
