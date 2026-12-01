package websiteicon

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestDiscoverUsesDeclaredIconAfterPageRedirect(t *testing.T) {
	start := "https://example.com/login"
	page := "https://app.example.com/workspace/"
	icon := "https://static.example.com/assets/app-icon-mLh8xxAP.png"
	var requests []string
	fixture := *client
	fixture.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		address := req.URL.String()
		requests = append(requests, address)
		res := &http.Response{StatusCode: 200, Header: make(http.Header), Request: req}
		var body string
		switch address {
		case start:
			res.StatusCode = 302
			res.Header.Set("Location", page)
		case page:
			res.Header.Set("Content-Type", "text/html; charset=utf-8")
			body = `<head><link rel="stylesheet" href="index.css"><link rel="shortcut ICON" href="app-icon-mLh8xxAP.png"><base href="//static.example.com/assets/"></head>`
		case icon:
			body = "\x89PNG\r\n\x1a\n"
		default:
			t.Fatalf("unexpected request to %s", address)
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	site, _ := url.Parse(start)
	got, err := discover(context.Background(), &fixture, site)
	if err != nil || got != icon || !reflect.DeepEqual(requests, []string{start, page, icon}) {
		t.Fatalf("discover = %q, %v; requests %v", got, err, requests)
	}
}

func TestDiscoverFallsBackWhenIconRedirectIsBlockedOrReturnsHTML(t *testing.T) {
	site, _ := url.Parse("https://example.com")
	fixture := *client
	fixture.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Hostname() != site.Hostname() {
			t.Fatalf("unexpected request to %s", req.URL)
		}
		res := &http.Response{StatusCode: 200, Header: make(http.Header), Request: req}
		var body string
		switch req.URL.Path {
		case "":
			body = `<link rel="icon" href="/redirect.png">`
		case "/redirect.png":
			res.StatusCode = 302
			res.Header.Set("Location", "https://[::ffff:127.0.0.1]/private-icon")
		case "/favicon.ico":
			body = `<!doctype html><html>SPA index</html>`
		case "/assets/app-icon.svg":
			body = `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
		}
		res.Body = io.NopCloser(strings.NewReader(body))
		return res, nil
	})
	got, err := discover(context.Background(), &fixture, site)
	if err != nil || got != "https://example.com/assets/app-icon.svg" {
		t.Fatalf("discover = %q, %v", got, err)
	}
}

func TestPublicIPRejectsNonPublicAndSpecialAddresses(t *testing.T) {
	for _, raw := range []string{"0.0.0.1", "127.0.0.1", "10.43.0.1", "100.64.0.1", "169.254.169.254", "198.18.0.1", "::1", "::ffff:192.168.0.1", "fd00::1", "fe80::1", "64:ff9b::7f00:1", "2002:7f00:1::1"} {
		if publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("allowed %s", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(raw)) {
			t.Errorf("rejected %s", raw)
		}
	}
}
