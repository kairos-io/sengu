package main

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"os"
)

// netError is a network failure in words a person can act on. The raw error
// stays reachable through Unwrap, so logs and errors.Is still see it.
type netError struct {
	msg string
	err error
}

func (e *netError) Error() string { return e.msg }
func (e *netError) Unwrap() error { return e.err }

// explainNetErr turns the Go error of a failed request into one plain
// sentence that names the cause and what to do. Errors it does not know,
// and errors that are not about the network, come back unchanged except that
// a *url.Error loses its `Get "https://..."` prefix.
func explainNetErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var ua x509.UnknownAuthorityError
	var ci x509.CertificateInvalidError
	var hn x509.HostnameError
	switch {
	case errors.As(err, &ua), errors.As(err, &ci), errors.As(err, &hn):
		return &netError{
			msg: "Sengu does not trust the certificate it was given. On a company network this usually means the network's certificate authority is not installed on this system.",
			err: err,
		}
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return &netError{
			msg: "Sengu cannot reach the update server. Check that this computer is online.",
			err: err,
		}
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		(errors.As(err, &ne) && ne.Timeout()) {
		return &netError{
			msg: "The update server did not answer in time. Sengu will try again later.",
			err: err,
		}
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return &netError{
			msg: "Sengu cannot reach the update server. Check that this computer is online.",
			err: err,
		}
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return &netError{msg: ue.Err.Error(), err: err}
	}
	return err
}
