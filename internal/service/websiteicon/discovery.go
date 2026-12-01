package websiteicon

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

var (
	ErrInvalidWebsite = errors.New("invalid website URL")
	ErrIconNotFound   = errors.New("no usable website icon")
)

var fallbackPaths = []string{"/favicon.ico", "/assets/app-icon.svg", "/favicon.svg", "/favicon.png", "/apple-touch-icon.png"}

const (
	maxWebsiteURL = 2048
	maxHTML       = 512 << 10
	maxIconPrefix = 4 << 10
	maxIconLinks  = 4
)

var client = &http.Client{
	Timeout: 2 * time.Second,
	Transport: &http.Transport{
		DialContext:            dialPublicIP,
		TLSHandshakeTimeout:    2 * time.Second,
		MaxResponseHeaderBytes: 32 << 10,
		DisableKeepAlives:      true,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 4 || !validURL(req.URL) || via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		req.Header.Del("Referer")
		return nil
	},
}

func Find(ctx context.Context, input string) (string, error) {
	site, err := url.Parse(strings.TrimSpace(input))
	if err != nil || !validURL(site) {
		return "", ErrInvalidWebsite
	}
	site.Fragment, site.RawFragment = "", ""
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return discover(ctx, client, site)
}

func discover(ctx context.Context, httpClient *http.Client, site *url.URL) (string, error) {
	pageURL := site
	var candidates []*url.URL
	if page, err := fetch(ctx, httpClient, site); err == nil {
		pageURL = page.Request.URL
		mediaType, _, _ := mime.ParseMediaType(page.Header.Get("Content-Type"))
		if mediaType == "" || mediaType == "text/html" || mediaType == "application/xhtml+xml" {
			candidates = iconLinks(io.LimitReader(page.Body, maxHTML), pageURL)
		}
		page.Body.Close()
	}
	for _, path := range fallbackPaths {
		candidates = append(candidates, pageURL.ResolveReference(&url.URL{Path: path}))
	}

	seen := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		candidate.Fragment, candidate.RawFragment = "", ""
		address := candidate.String()
		if seen[address] || !validURL(candidate) || pageURL.Scheme == "https" && candidate.Scheme != "https" {
			continue
		}
		seen[address] = true
		if result := imageURL(ctx, httpClient, candidate); result != "" {
			return result, nil
		}
	}
	return "", ErrIconNotFound
}

func fetch(ctx context.Context, httpClient *http.Client, target *url.URL) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, ErrIconNotFound
	}
	return res, nil
}

func iconLinks(body io.Reader, page *url.URL) []*url.URL {
	tokens := html.NewTokenizer(body)
	var links []*url.URL
	base := page
	baseFound := false
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return resolveLinks(base, links)
		case html.EndTagToken:
			if tag, _ := tokens.TagName(); string(tag) == "head" {
				return resolveLinks(base, links)
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			if token.Data == "body" {
				return resolveLinks(base, links)
			}
			if token.Data != "link" && token.Data != "base" {
				continue
			}
			var rel, href string
			for _, attr := range token.Attr {
				switch attr.Key {
				case "rel":
					rel = attr.Val
				case "href":
					href = strings.TrimSpace(attr.Val)
				}
			}
			target, err := url.Parse(href)
			if href == "" || err != nil {
				continue
			}
			if token.Data == "base" && !baseFound {
				base = page.ResolveReference(target)
				baseFound = true
			}
			if token.Data == "link" && len(links) < maxIconLinks {
				for _, value := range strings.Fields(strings.ToLower(rel)) {
					if value == "icon" || value == "apple-touch-icon" || value == "apple-touch-icon-precomposed" {
						links = append(links, target)
						break
					}
				}
			}
		}
	}
}

func resolveLinks(base *url.URL, links []*url.URL) []*url.URL {
	for i, link := range links {
		links[i] = base.ResolveReference(link)
	}
	return links
}

func imageURL(ctx context.Context, httpClient *http.Client, candidate *url.URL) string {
	res, err := fetch(ctx, httpClient, candidate)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxIconPrefix))
	if err != nil {
		return ""
	}
	if strings.HasPrefix(http.DetectContentType(data), "image/") || isSVG(data) {
		return res.Request.URL.String()
	}
	return ""
}

func isSVG(data []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		if start, ok := token.(xml.StartElement); ok {
			return start.Name.Local == "svg" && start.Name.Space == "http://www.w3.org/2000/svg"
		}
	}
}

func validURL(u *url.URL) bool {
	if u == nil || u.User != nil || u.Opaque != "" || len(u.String()) > maxWebsiteURL || strings.ContainsRune(u.String(), '\\') {
		return false
	}
	host := u.Hostname()
	if host == "" || strings.ContainsRune(host, '%') || strings.IndexFunc(host, unicode.IsSpace) >= 0 {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil && !publicIP(ip) {
		return false
	}
	port := u.Port()
	return u.Scheme == "https" && (port == "" || port == "443") || u.Scheme == "http" && (port == "" || port == "80")
}

var blockedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var publicIPv6 = netip.MustParsePrefix("2000::/3")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !publicIPv6.Contains(ip) {
		return false
	}
	for _, network := range blockedNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}

// Dial a checked address directly so a later DNS lookup cannot change the destination.
func dialPublicIP(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips := []netip.Addr{}
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = append(ips, ip)
	} else {
		fqdn := strings.TrimSuffix(host, ".")
		if !strings.ContainsRune(fqdn, '.') {
			return nil, ErrInvalidWebsite
		}
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", fqdn+".")
		if err != nil {
			return nil, err
		}
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, ErrInvalidWebsite
		}
	}
	dialer := net.Dialer{Timeout: 700 * time.Millisecond}
	for _, ip := range ips {
		conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if dialErr == nil {
			return conn, nil
		}
	}
	return nil, ErrIconNotFound
}
