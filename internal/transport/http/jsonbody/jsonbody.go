// Package jsonbody is the only decoder of API request bodies.
//
// It accepts JSON alone: a form-encoded or text/plain body, which a browser
// sends cross-site without a preflight, is never read.
package jsonbody

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

// Decode reads the request body into target: one JSON value with no unknown
// members, so a request is never half-accepted. A request without a body
// leaves target as it is, and the caller's own checks say what is missing.
// The server's body limit bounds how much is read.
//
// A body that is not declared as JSON returns echo.ErrUnsupportedMediaType;
// one over the limit returns the limit's *echo.HTTPError. Write maps them.
func Decode(c echo.Context, target any) error {
	request := c.Request()
	if request.ContentLength == 0 {
		return nil
	}
	if media, _, err := mime.ParseMediaType(request.Header.Get(echo.HeaderContentType)); err != nil || media != echo.MIMEApplicationJSON {
		return echo.ErrUnsupportedMediaType
	}
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		// A body of unknown length that turned out to be empty.
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		var limit *echo.HTTPError
		if errors.As(err, &limit) {
			return limit
		}
		return errors.New("send one JSON value")
	}
	return nil
}

// Write answers a request that could not be read: 415 or 413 when err says
// so, otherwise 400 with message.
func Write(c echo.Context, err error, message string) error {
	var httpError *echo.HTTPError
	if errors.As(err, &httpError) {
		switch httpError.Code {
		case http.StatusUnsupportedMediaType:
			return httperr.Status(c, httpError.Code, "Content-Type must be application/json")
		case http.StatusRequestEntityTooLarge:
			return httperr.Status(c, httpError.Code, "request body is too large")
		}
	}
	return httperr.BadRequest(c, message)
}
