package main

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
)

func TestExplainNetErr(t *testing.T) {
	wrap := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://api.github.com/repos/x/y/releases", Err: err}
	}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"dns", wrap(&net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", Name: "api.github.com"}}), "Check that this computer is online"},
		{"refused", wrap(&net.OpError{Op: "dial", Err: errors.New("connection refused")}), "Check that this computer is online"},
		{"certificate", wrap(x509.UnknownAuthorityError{}), "certificate authority"},
		{"timeout", wrap(context.DeadlineExceeded), "did not answer in time"},
		{"other", wrap(errors.New("tls: handshake failure")), "tls: handshake failure"},
	}
	for _, c := range cases {
		got := explainNetErr(c.err)
		if !strings.Contains(got.Error(), c.want) {
			t.Errorf("%s: %q lacks %q", c.name, got, c.want)
		}
		if strings.Contains(got.Error(), "https://") {
			t.Errorf("%s: %q still shows the URL", c.name, got)
		}
		if !errors.Is(got, c.err) && errors.Unwrap(got) != c.err {
			t.Errorf("%s: raw error not reachable", c.name)
		}
	}
	if explainNetErr(nil) != nil {
		t.Error("nil must stay nil")
	}
	if err := explainNetErr(context.Canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancel must stay a cancel: %v", err)
	}
	plain := errors.New("GitHub rate limit reached, try again later (HTTP 403)")
	if explainNetErr(plain) != plain {
		t.Error("an error that is not about the network must come back unchanged")
	}
}
