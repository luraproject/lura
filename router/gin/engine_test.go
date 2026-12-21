package gin

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/luraproject/lura/v3/config"
	"github.com/luraproject/lura/v3/logging"
)

func TestNewEngine_contextIsPropagated(t *testing.T) {
	engine := NewEngine(
		config.ServiceConfig{},
		EngineOptions{},
	)

	type ctxKeyType string

	ctxKey := ctxKeyType("foo")
	ctxValue := "bar"

	engine.GET("/some/path", func(c *gin.Context) {
		c.String(http.StatusOK, "%v", c.Value(ctxKey))
	})

	req, _ := http.NewRequest("GET", "/some/path", http.NoBody)
	req = req.WithContext(context.WithValue(req.Context(), ctxKey, ctxValue))

	w := httptest.NewRecorder()

	engine.ServeHTTP(w, req)

	resp := w.Result()

	if sc := resp.StatusCode; sc != http.StatusOK {
		t.Errorf("unexpected status code: %d", sc)
		return
	}

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Errorf("reading the response body: %s", err.Error())
		return
	}

	if string(b) != ctxValue {
		t.Errorf("unexpected value: %s", string(b))
	}
}

func TestNewEngine_paramsAreChecked(t *testing.T) {
	engine := NewEngine(
		config.ServiceConfig{},
		EngineOptions{},
	)

	engine.GET("/user/:id/public", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	assertResponse := func(path string, statusCode int, body string) {
		req, _ := http.NewRequest("GET", path, http.NoBody)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		resp := w.Result()

		if sc := resp.StatusCode; sc != statusCode {
			t.Errorf("unexpected status code: %d (expected %d)", sc, statusCode)
			return
		}

		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Errorf("reading the response body: %s", err.Error())
			return
		}

		if string(b) != body {
			t.Errorf("unexpected response body: '%s' (expected '%s')", string(b), body)
		}
	}

	assertResponse("/user/123/public", http.StatusOK, "ok")
	assertResponse("/user/123%3f/public", http.StatusBadRequest, "error: encoded url params")
	assertResponse("/user/123%23/public", http.StatusBadRequest, "error: encoded url params")
	assertResponse("/user/../public", http.StatusBadRequest, "error: dot segment in url params")
	assertResponse("/user/./public", http.StatusBadRequest, "error: dot segment in url params")
	assertResponse("/user/%2e%2e/public", http.StatusBadRequest, "error: dot segment in url params")
	assertResponse("/user/%2E/public", http.StatusBadRequest, "error: dot segment in url params")
	assertResponse("/user/a..b/public", http.StatusOK, "ok")
	assertResponse("/user/.../public", http.StatusOK, "ok")
	assertResponse("/user/v1.2/public", http.StatusOK, "ok")
}

func TestNewEngine_clientDisconnectLogLevel(t *testing.T) {
	defer func() { clientDisconnectLogLevel = "" }()

	NewEngine(config.ServiceConfig{
		ExtraConfig: config.ExtraConfig{
			Namespace: map[string]interface{}{
				"client_disconnect_log_level": "debug",
			},
		},
	}, EngineOptions{Logger: logging.NoOp})

	if clientDisconnectLogLevel != "debug" {
		t.Errorf("unexpected client disconnect log level: %q", clientDisconnectLogLevel)
	}
}

func TestAbortResponse(t *testing.T) {
	defer func(w io.Writer) { gin.DefaultErrorWriter = w }(gin.DefaultErrorWriter)
	gin.DefaultErrorWriter = io.Discard

	for _, tc := range []struct {
		name    string
		http2   bool
		handler gin.HandlerFunc
		wantErr bool
	}{
		{name: "aborted", handler: abortingHandler, wantErr: true},
		{name: "aborted http2", http2: true, handler: abortingHandler, wantErr: true},
		{name: "complete", handler: streamingHandler},
		// gin's recovery still swallows it, as before
		{name: "panic with http.ErrAbortHandler", handler: abortHandlerPanicHandler},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accessLog := new(bytes.Buffer)
			engine := NewEngine(config.ServiceConfig{}, EngineOptions{Writer: accessLog})
			engine.GET("/stream", tc.handler)

			s := httptest.NewUnstartedServer(engine)
			s.EnableHTTP2 = tc.http2
			if tc.http2 {
				s.StartTLS()
			} else {
				s.Start()
			}
			defer s.Close()

			resp, err := s.Client().Get(s.URL + "/stream")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if tc.http2 && resp.ProtoMajor != 2 {
				t.Errorf("unexpected protocol: %s (expected HTTP/2)", resp.Proto)
			}

			b, err := io.ReadAll(resp.Body)
			if tc.wantErr && err == nil {
				t.Error("the client read the aborted response without error")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("unexpected error reading the response body: %s", err.Error())
			}
			if string(b) != "hello" {
				t.Errorf("unexpected response body: '%s' (expected 'hello')", string(b))
			}

			// wait for the handler to finish before reading the access log
			s.Close()
			if !strings.Contains(accessLog.String(), "/stream") {
				t.Errorf("the access log does not record the request: %s", accessLog.String())
			}
		})
	}
}

func streamingHandler(c *gin.Context) {
	c.String(http.StatusOK, "hello")
	c.Writer.Flush()
}

func abortingHandler(c *gin.Context) {
	streamingHandler(c)
	AbortResponse(c)
}

func abortHandlerPanicHandler(c *gin.Context) {
	streamingHandler(c)
	panic(http.ErrAbortHandler)
}
