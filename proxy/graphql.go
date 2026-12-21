// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/luraproject/lura/v3/config"
	"github.com/luraproject/lura/v3/logging"
	"github.com/luraproject/lura/v3/transport/http/client/graphql"
)

// NewGraphQLMiddleware returns a middleware with or without the GraphQL
// proxy wrapping the next element (depending on the configuration).
// It supports both queries and mutations.
// For queries, it completes the variables object using the request params.
// For mutations, it overides the defined variables with the request body.
// The resulting request will have a proper graphql body with the query and the
// variables
func NewGraphQLMiddleware(logger logging.Logger, remote *config.Backend) Middleware {
	opt, err := graphql.GetOptions(remote.ExtraConfig)
	if err != nil {
		if err != graphql.ErrNoConfigFound {
			logger.Warning(
				fmt.Sprintf("[BACKEND: %s %s -> %s %s][GraphQL] %s",
					remote.ParentEndpoint, remote.ParentEndpoint,
					remote.Method, remote.URLPattern, err.Error()))
		}
		return emptyMiddlewareFallback(logger)
	}

	extractor := graphql.New(*opt)
	var generateBodyFn func(*Request) ([]byte, error)
	var generateQueryFn func(*Request) (url.Values, error)

	switch opt.Type {
	case graphql.OperationMutation:
		generateBodyFn = func(req *Request) ([]byte, error) {
			if req.Body == nil {
				return extractor.BodyFromBody(strings.NewReader(""))
			}
			defer req.Body.Close()
			return extractor.BodyFromBody(req.Body)
		}
		generateQueryFn = func(req *Request) (url.Values, error) {
			if req.Body == nil {
				return extractor.QueryFromBody(strings.NewReader(""))
			}
			defer req.Body.Close()
			return extractor.QueryFromBody(req.Body)
		}

	case graphql.OperationQuery:
		generateBodyFn = func(req *Request) ([]byte, error) {
			return extractor.BodyFromParams(req.Params)
		}
		generateQueryFn = func(req *Request) (url.Values, error) {
			return extractor.QueryFromParams(req.Params)
		}

	default:
		return emptyMiddlewareFallback(logger)
	}

	return func(next ...Proxy) Proxy {
		if len(next) > 1 {
			logger.Fatal("too many proxies for this %s %s -> %s proxy middleware: NewGraphQLMiddleware only accepts 1 proxy, got %d",
				remote.ParentEndpointMethod, remote.ParentEndpoint, remote.URLPattern, len(next))
			return nil
		}

		logger.Debug(
			fmt.Sprintf(
				"[BACKEND: %s %s -> %s %s][GraphQL] Operation: %s, Method: %s",
				remote.ParentEndpointMethod,
				remote.ParentEndpoint,
				remote.Method,
				remote.URLPattern,
				opt.Type,
				opt.Method,
			),
		)

		if opt.Method == graphql.MethodGet {
			return func(ctx context.Context, req *Request) (*Response, error) {
				q, err := generateQueryFn(req)
				if err != nil {
					return nil, err
				}

				req.Body = io.NopCloser(bytes.NewReader([]byte{}))
				req.Method = string(opt.Method)
				headers := copyHeaders(req.Headers, 2)
				headers["Content-Length"] = []string{"0"}
				// even when there is no content, we just set the content-type
				// header to be safe if the server side checks it:
				headers["Content-Type"] = []string{"application/json"}
				req.Headers = headers

				// the load balancer has already built the URL of this backend
				// from the query strings, so the operation goes into the URL.
				// It replaces the operation the client sends, and the rest of
				// the URL query stays as it is. The query strings get it too,
				// in a copy of their own, for the components that read them
				if encoded := q.Encode(); req.URL != nil && encoded != "" {
					addOperationToURL(req.URL, req.Query, encoded)
				}
				req.Query = addQuery(req.Query, q)

				return next[0](ctx, req)
			}
		}

		return func(ctx context.Context, req *Request) (*Response, error) {
			b, err := generateBodyFn(req)
			if err != nil {
				return nil, err
			}

			req.Body = io.NopCloser(bytes.NewReader(b))
			req.Method = string(opt.Method)
			headers := copyHeaders(req.Headers, 2)
			headers["Content-Length"] = []string{strconv.Itoa(len(b))}
			headers["Content-Type"] = []string{"application/json"}
			req.Headers = headers

			return next[0](ctx, req)
		}
	}
}

// copyHeaders returns a copy of headers with room for extra entries. The
// headers map can be shared with the other backends of a parallel endpoint,
// so the middleware writes into its own copy. The values are shared with the
// incoming request, so the entries of the copy must be replaced, never modified.
func copyHeaders(headers map[string][]string, extra int) map[string][]string {
	m := make(map[string][]string, len(headers)+extra)
	for k, vs := range headers {
		m[k] = vs
	}
	return m
}

// addQuery returns a copy of query with the values of q added. The query
// strings map can be shared with the other backends of a parallel endpoint, so
// neither the map nor its values are modified. q belongs to the caller, so its
// values are used as they are.
func addQuery(query, q url.Values) url.Values {
	m := make(url.Values, len(query)+len(q))
	for k, vs := range query {
		m[k] = vs
	}
	for k, vs := range q {
		if current := m[k]; len(current) > 0 {
			vs = append(append(make([]string, 0, len(current)+len(vs)), current...), vs...)
		}
		m[k] = vs
	}
	return m
}

// addOperationToURL appends the encoded operation to the query of u, after
// removing the operation the client sends in its query strings.
func addOperationToURL(u *url.URL, query url.Values, encoded string) {
	if hasGraphQLKey(query) {
		u.RawQuery = removeGraphQLKeys(u.RawQuery)
	}
	if u.RawQuery == "" {
		u.RawQuery = encoded
		return
	}
	u.RawQuery += "&" + encoded
}

// graphQLKeys are the query strings of a GraphQL operation sent with GET.
var graphQLKeys = [...]string{"query", "operationName", "variables"}

// hasGraphQLKey reports whether the query strings have any key of a GraphQL
// operation.
func hasGraphQLKey(query url.Values) bool {
	for _, k := range graphQLKeys {
		if _, ok := query[k]; ok {
			return true
		}
	}
	return false
}

// removeGraphQLKeys returns rawQuery without the pairs of a GraphQL operation.
// The other pairs keep their order and their encoding.
func removeGraphQLKeys(rawQuery string) string {
	var b strings.Builder
	b.Grow(len(rawQuery))
	first := true
	for rawQuery != "" {
		var pair string
		pair, rawQuery, _ = strings.Cut(rawQuery, "&")
		key, _, _ := strings.Cut(pair, "=")
		if k, err := url.QueryUnescape(key); err == nil && isGraphQLKey(k) {
			continue
		}
		if !first {
			b.WriteByte('&')
		}
		first = false
		b.WriteString(pair)
	}
	return b.String()
}

func isGraphQLKey(key string) bool {
	for _, k := range graphQLKeys {
		if k == key {
			return true
		}
	}
	return false
}
