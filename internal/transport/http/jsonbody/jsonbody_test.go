package jsonbody

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
	echomw "github.com/labstack/echo/v4/middleware"
)

type payload struct {
	Name string `json:"name"`
}

// serve runs one request through a handler that decodes it behind a body
// limit of 64 bytes.
func serve(contentType, body string, unknownLength bool) (*httptest.ResponseRecorder, payload) {
	var got payload
	e := echo.New()
	e.Use(echomw.BodyLimit("64B"))
	e.POST("/", func(c echo.Context) error {
		if err := Decode(c, &got); err != nil {
			return Write(c, err, "invalid request body")
		}
		return c.NoContent(http.StatusNoContent)
	})
	var reader io.Reader = strings.NewReader(body)
	if unknownLength {
		reader = io.MultiReader(reader)
	}
	request := httptest.NewRequest(http.MethodPost, "/", reader)
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)
	return recorder, got
}

func TestDecode(t *testing.T) {
	const json = "application/json"
	long := `{"name":"` + strings.Repeat("a", 100) + `"}`
	trailing := `{"name":"a"}` + strings.Repeat(" ", 100)
	for name, tc := range map[string]struct {
		contentType, body string
		unknownLength     bool
		want              int
	}{
		"object":                    {json, `{"name":"a"}`, false, 204},
		"charset parameter":         {json + "; charset=utf-8", `{"name":"a"}`, false, 204},
		"trailing newline":          {json, "{\"name\":\"a\"}\n", false, 204},
		"no body":                   {"", "", false, 204},
		"empty, unknown length":     {json, "", true, 204},
		"form":                      {"application/x-www-form-urlencoded", "name=a", false, 415},
		"text":                      {"text/plain", `{"name":"a"}`, false, 415},
		"no content type":           {"", `{"name":"a"}`, false, 415},
		"JSON prefix only":          {"application/jsonp", `{"name":"a"}`, false, 415},
		"unknown member":            {json, `{"name":"a","role":"owner"}`, false, 400},
		"second value":              {json, `{"name":"a"}{"name":"b"}`, false, 400},
		"trailing text":             {json, `{"name":"a"} x`, false, 400},
		"malformed":                 {json, `{"name":`, false, 400},
		"over the limit":            {json, long, false, 413},
		"over the limit, streamed":  {json, long, true, 413},
		"over the limit after JSON": {json, trailing, true, 413},
	} {
		got, decoded := serve(tc.contentType, tc.body, tc.unknownLength)
		if got.Code != tc.want {
			t.Errorf("%s: status = %d %s, want %d", name, got.Code, got.Body, tc.want)
		}
		if tc.want == 415 && decoded.Name != "" {
			t.Errorf("%s: a refused body was read: %+v", name, decoded)
		}
	}
}
