// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"context"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/luraproject/lura/v3/config"
	"github.com/luraproject/lura/v3/logging"
	"github.com/luraproject/lura/v3/transport/http/client/graphql"
)

func BenchmarkNewGraphQLMiddleware(b *testing.B) {
	for _, method := range []string{"POST", "GET"} {
		b.Run(method, func(b *testing.B) {
			mw := NewGraphQLMiddleware(
				logging.NoOp,
				&config.Backend{
					ExtraConfig: config.ExtraConfig{
						graphql.Namespace: map[string]interface{}{
							"type":      "query",
							"method":    method,
							"query":     "query getUser($id: ID!) { user(id: $id) { id } }",
							"variables": map[string]interface{}{"id": "{id}"},
						},
					},
				},
			)
			prxy := mw(func(_ context.Context, _ *Request) (*Response, error) {
				return nil, nil
			})
			headers := map[string][]string{
				"Accept":          {"application/json"},
				"Accept-Encoding": {"gzip"},
				"Authorization":   {"Bearer token"},
				"User-Agent":      {"KrakenD"},
				"X-Request-Id":    {"1234"},
			}
			u, _ := url.Parse("http://backend.example.com/graphql?trace=1")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				reqURL := *u
				prxy(context.Background(), &Request{
					Method:  "GET",
					URL:     &reqURL,
					Params:  map[string]string{"Id": "42"},
					Headers: headers,
					// a new map each time: before isolating the backends, the GET
					// operation was added to the incoming query strings
					Query: url.Values{"trace": {"1"}},
					Body:  io.NopCloser(strings.NewReader("")),
				})
			}
		})
	}
}
