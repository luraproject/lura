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
}

func TestNewEngine_propagateAbortHandler(t *testing.T) {
	defer func(w io.Writer) { gin.DefaultErrorWriter = w }(gin.DefaultErrorWriter)

	for _, tc := range []struct {
		name      string
		propagate bool
		http2     bool
	}{
		{name: "disabled"},
		{name: "disabled http2", http2: true},
		{name: "enabled", propagate: true},
		{name: "enabled http2", propagate: true, http2: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recoveryLog := new(bytes.Buffer)
			gin.DefaultErrorWriter = recoveryLog
			accessLog := new(bytes.Buffer)
			engine := NewEngine(
				config.ServiceConfig{},
				EngineOptions{Writer: accessLog, PropagateAbortHandler: tc.propagate},
			)
			engine.GET("/stream", func(c *gin.Context) {
				c.String(http.StatusOK, "hello")
				c.Writer.Flush()
				panic(http.ErrAbortHandler)
			})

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
			if tc.propagate && err == nil {
				t.Error("the client read the aborted response without error")
			}
			if !tc.propagate && err != nil {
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
			// gin's recovery logs the panic as a broken pipe unless it is propagated
			if logged := strings.Contains(recoveryLog.String(), http.ErrAbortHandler.Error()); logged == tc.propagate {
				t.Errorf("unexpected recovery log: '%s'", recoveryLog.String())
			}
		})
	}
}

func TestNewEngine_propagateAbortHandlerKeepsRecovery(t *testing.T) {
	defer func(w io.Writer) { gin.DefaultErrorWriter = w }(gin.DefaultErrorWriter)
	recoveryLog := new(bytes.Buffer)
	gin.DefaultErrorWriter = recoveryLog

	engine := NewEngine(
		config.ServiceConfig{},
		EngineOptions{Writer: io.Discard, PropagateAbortHandler: true},
	)
	engine.GET("/panic", panickingHandler)

	req, _ := http.NewRequest("GET", "/panic", http.NoBody)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	if sc := w.Result().StatusCode; sc != http.StatusInternalServerError {
		t.Errorf("unexpected status code: %d (expected %d)", sc, http.StatusInternalServerError)
	}
	// the stack trace still shows where the handler panicked
	if !strings.Contains(recoveryLog.String(), "panickingHandler") {
		t.Errorf("the recovery log does not show the panicking handler: %s", recoveryLog.String())
	}
}

func panickingHandler(_ *gin.Context) {
	panic("boom")
}
