package core

// Checking a link from the outside, the way a browser would: DNS (asked of
// 1.1.1.1, so no cache on this machine hides a new record), the TLS certificate
// (who issued it, until when), and the HTTP answer. dcp check runs it
// for every link online; dcp cloudflare on runs it for the new hostnames,
// waiting for DNS and the certificate to appear.

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

// linkCheck is how one link answers.
type linkCheck struct {
	URL     string    `json:"url"`
	IP      string    `json:"ip,omitempty"`
	Issuer  string    `json:"issuer,omitempty"` // the certificate's
	Expires time.Time `json:"expires,omitzero"`
	Status  int       `json:"status,omitempty"`
	Error   string    `json:"error,omitempty"` // the first step that failed
	Step    string    `json:"step"`            // dns, tls, http, ok
}

// publicResolver asks 1.1.1.1 directly.
var publicResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, "1.1.1.1:53")
}}

// checkLink runs DNS, TLS and HTTP for raw, once.
func checkLink(ctx context.Context, raw string) linkCheck {
	c := linkCheck{URL: raw, Step: "dns"}
	u, err := url.Parse(raw)
	if err != nil {
		c.Error = err.Error()
		return c
	}
	host, port := u.Hostname(), u.Port()
	if port == "" {
		port = "443"
	}
	ips, err := publicResolver.LookupHost(ctx, host)
	if err != nil || len(ips) == 0 {
		c.Error = fmt.Sprintf("no DNS record yet for %s", host)
		return c
	}
	c.IP, c.Step = ips[0], "tls"
	conn, err := (&tls.Dialer{NetDialer: &net.Dialer{Timeout: 8 * time.Second}, Config: &tls.Config{ServerName: host}}).DialContext(ctx, "tcp", net.JoinHostPort(c.IP, port))
	if err != nil {
		c.Error = "no valid certificate yet: " + err.Error()
		return c
	}
	if certs := conn.(*tls.Conn).ConnectionState().PeerCertificates; len(certs) > 0 {
		c.Issuer, c.Expires = certs[0].Issuer.CommonName, certs[0].NotAfter
		if len(certs[0].Issuer.Organization) > 0 {
			c.Issuer = certs[0].Issuer.Organization[0]
		}
	}
	_ = conn.Close()
	c.Step = "http"
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, network, net.JoinHostPort(c.IP, port))
		}}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	resp, err := client.Do(req)
	if err != nil {
		c.Error = err.Error()
		return c
	}
	_ = resp.Body.Close()
	c.Status = resp.StatusCode
	// Any answer from the app means the link works, a 404 at / included (an app
	// may have no page there). A problem is dcp saying no app answered (its
	// Dcp-Error header), or a 5xx (the edge or the app failing).
	if why := resp.Header.Get(dcpErrorHeader); why != "" || resp.StatusCode >= 500 {
		c.Error = fmt.Sprintf("answers %d", resp.StatusCode)
		if why != "" {
			c.Error += " from dcp: " + map[string]string{"no-app": "no app at this address", "app-not-answering": "the app is not answering"}[why]
		}
		if resp.StatusCode == 530 || resp.StatusCode == 502 || resp.StatusCode == 1033 {
			c.Error += " (the tunnel is not connected yet)"
		}
		return c
	}
	c.Step = "ok"
	return c
}

// dcpErrorHeader marks an answer dcp gives itself instead of the app's: no app
// at that address, or the app not answering. Any other answer comes from the app.
const dcpErrorHeader = "Dcp-Error"

// waitLink checks raw until it answers or d passes, reporting each new state.
func waitLink(ctx context.Context, raw string, d time.Duration, report func(linkCheck)) linkCheck {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	last := ""
	for {
		c := checkLink(ctx, raw)
		if state := c.Step + c.Error; state != last && report != nil {
			report(c)
			last = state
		}
		if c.Step == "ok" {
			return c
		}
		select {
		case <-ctx.Done():
			return c
		case <-time.After(3 * time.Second):
		}
	}
}

// describe is c in one line.
func (c linkCheck) describe() string {
	if c.Step == "ok" {
		answer := fmt.Sprint(c.Status)
		if c.Status >= 400 {
			answer += " from the app (it has no page there; the link works)"
		}
		return fmt.Sprintf("✓ %s  %s · certificate %s, valid until %s", c.URL, answer, c.Issuer, c.Expires.Format("2006-01-02"))
	}
	return fmt.Sprintf("… %s  %s: %s", c.URL, c.Step, c.Error)
}
