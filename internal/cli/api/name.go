package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/machinarchy/machinarchy/internal/cli/profile"
)

func init() { profile.ASCIIName = asciiName }

var errUnreadableName = errors.New("the name cannot be read as a host name")

// asciiName is the name that net/http connects to for host. It is asked itself,
// with a dialer that opens no connection, so the answer is the same as for a
// real request, and the CLI needs no other module for it. net/http passes on a
// name that it cannot turn into ASCII as it is; that is an error here.
func asciiName(host string) (string, error) {
	asked := make(chan string, 1)
	transport := &http.Transport{DialContext: func(_ context.Context, _, address string) (net.Conn, error) {
		select {
		case asked <- address:
		default:
		}

		return nil, errUnreadableName
	}}
	request := &http.Request{Method: http.MethodHead, URL: &url.URL{Scheme: "http", Host: host}, Header: http.Header{}}
	if response, err := transport.RoundTrip(request); err == nil {
		_ = response.Body.Close()
	}
	select {
	case address := <-asked:
		name, _, err := net.SplitHostPort(address)
		if err != nil || name == "" || strings.ContainsFunc(name, func(r rune) bool { return r > unicode.MaxASCII }) {
			return "", errUnreadableName
		}

		return name, nil
	default:
		return "", errUnreadableName
	}
}
