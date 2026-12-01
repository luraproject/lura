// SPDX-License-Identifier: Apache-2.0

package gin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luraproject/lura/v3/config"
	"github.com/luraproject/lura/v3/core"
	"github.com/luraproject/lura/v3/logging"
	"github.com/luraproject/lura/v3/transport/http/server"
)

const Namespace = "router"

type EngineOptions struct {
	Logger    logging.Logger
	Writer    io.Writer
	Formatter gin.LogFormatter
	Health    <-chan string
	// PropagateAbortHandler lets a handler abort the response by panicking with
	// http.ErrAbortHandler, as net/http documents: the HTTP/1 connection is closed without
	// finishing the response, and the HTTP/2 stream is reset. When false (the default), gin's
	// recovery swallows that panic and the response is finished as if it were complete.
	PropagateAbortHandler bool
}

// NewEngine returns an initialized gin engine
func NewEngine(cfg config.ServiceConfig, opt EngineOptions) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	if cfg.Debug {
		opt.Logger.Debug(logPrefix, "Debug enabled")
	}
	engine := gin.New()

	engine.RedirectTrailingSlash = true
	engine.RedirectFixedPath = true
	engine.HandleMethodNotAllowed = true
	engine.ContextWithFallback = true

	var paths []string

	ginOptions := engineConfiguration{}
	if v, ok := cfg.ExtraConfig[Namespace]; ok {
		if b, err := json.Marshal(v); err == nil {
			if err := json.Unmarshal(b, &ginOptions); err == nil {
				if ginOptions.DisableRedirectTrailingSlash != nil {
					engine.RedirectTrailingSlash = !*ginOptions.DisableRedirectTrailingSlash
				}
				if ginOptions.DisableRedirectFixedPath != nil {
					engine.RedirectFixedPath = !*ginOptions.DisableRedirectFixedPath
				}
				if ginOptions.DisableHandleMethodNotAllowed != nil {
					engine.HandleMethodNotAllowed = !*ginOptions.DisableHandleMethodNotAllowed
				}
				if ginOptions.ForwardedByClientIP != nil {
					engine.ForwardedByClientIP = *ginOptions.ForwardedByClientIP
				}
				if len(ginOptions.RemoteIPHeaders) > 0 {
					engine.RemoteIPHeaders = ginOptions.RemoteIPHeaders
					for k, h := range engine.RemoteIPHeaders {
						engine.RemoteIPHeaders[k] = textproto.CanonicalMIMEHeaderKey(h)
					}
				}
				if len(ginOptions.TrustedProxies) > 0 {
					engine.SetTrustedProxies(ginOptions.TrustedProxies)
				}
				engine.AppEngine = ginOptions.AppEngine
				engine.MaxMultipartMemory = ginOptions.MaxMultipartMemory
				engine.RemoveExtraSlash = ginOptions.RemoveExtraSlash
				engine.UseH2C = ginOptions.UseH2C
				paths = ginOptions.LoggerSkipPaths

				returnErrorMsg = ginOptions.ReturnErrorMsg

				if ginOptions.ObfuscateVersionHeader {
					core.KrakendHeaderValue = "Version undefined"
				}
			}
		}
	}

	engine.NoRoute(func(c *gin.Context) {
		c.Header(server.CompleteResponseHeaderName, server.HeaderIncompleteResponseValue)
	})

	if opt.PropagateAbortHandler {
		// first in the chain, so the access log still records the aborted requests
		engine.Use(propagateAbortHandler)
	}

	if !ginOptions.DisableAccessLog {
		engine.Use(
			gin.LoggerWithConfig(gin.LoggerConfig{
				Output:    opt.Writer,
				SkipPaths: paths,
				Formatter: opt.Formatter,
			}),
		)
	}
	engine.Use(gin.Recovery())

	if opt.PropagateAbortHandler {
		engine.Use(catchAbortHandler)
	}

	if !ginOptions.DisablePathDecoding {
		engine.Use(paramChecker())
	}

	if !ginOptions.DisableHealthEndpoint {
		path := "/__health"
		if ginOptions.HealthPath != "" {
			path = ginOptions.HealthPath
		}

		engine.GET(path, healthEndpoint(opt.Health))
	}

	return engine
}

// catchAbortHandler stops an http.ErrAbortHandler panic before gin's recovery, which would log
// it as a broken pipe and let the response finish, and records it for propagateAbortHandler.
// Any other panic goes on to gin's recovery.
func catchAbortHandler(c *gin.Context) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if r != http.ErrAbortHandler {
			panic(r)
		}
		c.Error(http.ErrAbortHandler)
		c.Abort()
	}()
	c.Next()
}

// propagateAbortHandler panics again with the http.ErrAbortHandler recorded by
// catchAbortHandler, out of gin's recovery, so net/http aborts the response
func propagateAbortHandler(c *gin.Context) {
	c.Next()
	for _, err := range c.Errors {
		if err.Err == http.ErrAbortHandler {
			panic(http.ErrAbortHandler)
		}
	}
}

func healthEndpoint(health <-chan string) func(*gin.Context) {
	mu := new(sync.RWMutex)
	reports := map[string]string{}

	go func() {
		for name := range health {
			mu.Lock()
			reports[name] = time.Now().String()
			mu.Unlock()
		}
	}()

	return func(c *gin.Context) {
		mu.RLock()
		defer mu.RUnlock()

		c.JSON(200, gin.H{"status": "ok", "agents": reports, "now": time.Now().String()})
	}
}

func paramChecker() gin.HandlerFunc {
	return func(c *gin.Context) {
		for _, param := range c.Params {
			s, err := url.PathUnescape(param.Value)
			if err != nil {
				c.Status(http.StatusBadRequest)
				ErrorResponseWriter(c, fmt.Errorf("error: %s", err))
				c.Abort()
				return
			}
			if s != param.Value || strings.Contains(s, "?") || strings.Contains(s, "#") {
				c.Status(http.StatusBadRequest)
				ErrorResponseWriter(c, errors.New("error: encoded url params"))
				c.Abort()
				return
			}
		}
	}
}

type engineConfiguration struct {
	// Disables automatic redirection if the current route can't be matched but a
	// handler for the path with (without) the trailing slash exists.
	// For example if /foo/ is requested but a route only exists for /foo, the
	// client is redirected to /foo with http status code 301 for GET requests
	// and 307 for all other request methods.
	DisableRedirectTrailingSlash *bool `json:"disable_redirect_trailing_slash"`

	// If enabled, the router tries to fix the current request path, if no
	// handle is registered for it.
	// First superfluous path elements like ../ or // are removed.
	// Afterwards the router does a case-insensitive lookup of the cleaned path.
	// If a handle can be found for this route, the router makes a redirection
	// to the corrected path with status code 301 for GET requests and 307 for
	// all other request methods.
	// For example /FOO and /..//Foo could be redirected to /foo.
	// RedirectTrailingSlash is independent of this option.
	DisableRedirectFixedPath *bool `json:"disable_redirect_fixed_path"`

	// If enabled, the router checks if another method is allowed for the
	// current route, if the current request can not be routed.
	// If this is the case, the request is answered with 'Method Not Allowed'
	// and HTTP status code 405.
	// If no other Method is allowed, the request is delegated to the NotFound
	// handler.
	DisableHandleMethodNotAllowed *bool `json:"disable_handle_method_not_allowed"`

	// If enabled, client IP will be parsed from the request's headers that
	// match those stored at `(*gin.Engine).RemoteIPHeaders`. If no IP was
	// fetched, it falls back to the IP obtained from
	// `(*gin.Context).Request.RemoteAddr`.
	ForwardedByClientIP *bool `json:"forwarded_by_client_ip"`

	// List of headers used to obtain the client IP when
	// `(*gin.Engine).ForwardedByClientIP` is `true` and
	// `(*gin.Context).Request.RemoteAddr` is matched by at least one of the
	// network origins of `(*gin.Engine).TrustedProxies`.
	RemoteIPHeaders []string `json:"remote_ip_headers"`

	// List of network origins (IPv4 addresses, IPv4 CIDRs, IPv6 addresses or
	// IPv6 CIDRs) from which to trust request's headers that contain
	// alternative client IP when `(*gin.Engine).ForwardedByClientIP` is
	// `true`.
	TrustedProxies []string `json:"trusted_proxies"`

	// #726 #755 If enabled, it will trust some headers starting with
	// 'X-AppEngine...' for better integration with that PaaS.
	AppEngine bool `json:"app_engine"`

	// Value of 'maxMemory' param that is given to http.Request's ParseMultipartForm
	// method call.
	MaxMultipartMemory int64 `json:"max_multipart_memory"`

	// RemoveExtraSlash a parameter can be parsed from the URL even with extra slashes.
	// See the PR #1817 and issue #1644
	RemoveExtraSlash bool `json:"remove_extra_slash"`

	// LoggerSkipPaths defines the set of path to avoid logging
	LoggerSkipPaths []string `json:"logger_skip_paths"`

	// AutoOptions enables the autogenerated OPTIONS endpoint for all the registered paths
	AutoOptions bool `json:"auto_options"`

	// ReturnErrorMsg flags if the error msg should be returned to the client as response body
	ReturnErrorMsg bool `json:"return_error_msg"`

	// DisableHealthEndpoint marks if the health check endpoint should be exposed
	DisableHealthEndpoint bool `json:"disable_health"`

	// HealthPath allows users to define a custom path for the health check endpoint
	HealthPath string `json:"health_path"`

	// DisableAccessLog blocks the injection of the router logger
	DisableAccessLog bool `json:"disable_access_log"`

	// DisablePathDecoding disables automatic validation of the url params looking for url encoded ones.
	// For example if /foo/..%252Fbar is requested and this flag is set to false, the router will
	// reject the request with http status code 400.
	DisablePathDecoding bool `json:"disable_path_decoding"`

	// ObfuscateVersionHeader flags if the version header returned by the router should replace the actual
	// version with the value "undefined"
	ObfuscateVersionHeader bool `json:"hide_version_header"`

	// UseH2C enable h2c support.
	UseH2C bool `json:"use_h2c"`
}

var returnErrorMsg bool
