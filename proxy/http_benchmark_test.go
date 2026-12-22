// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"context"
	"testing"

	"github.com/luraproject/lura/v3/config"
)

func BenchmarkNewRequestBuilderMiddleware(b *testing.B) {
	backend := config.Backend{
		URLPattern: "/supu",
		Method:     "GET",
	}
	proxy := NewRequestBuilderMiddleware(&backend)(dummyProxy(&Response{}))

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		proxy(context.Background(), &Request{})
	}
}

func BenchmarkNewRequestBuilderMiddleware_urlPattern(b *testing.B) {
	params := map[string]string{"Host": "api", "Id": "42", "Foo": "bar"}
	for _, tc := range []struct {
		name    string
		host    []string
		pattern string
	}{
		{name: "path", host: []string{"http://example.com"}, pattern: "/a/{{.Id}}/foo/{{.Foo}}"},
		{name: "host", host: []string{"http:/"}, pattern: "/{{.Host}}/a/{{.Id}}/foo/{{.Foo}}"},
		{name: "host_long_path", host: []string{"http:/"}, pattern: "/{{.Host}}/a/b/c/d/e/{{.Id}}/f/g/h/{{.Foo}}/i/j"},
		{name: "literal_dots", host: []string{"http://example.com"}, pattern: "/compare/{{.Id}}..{{.Foo}}"},
	} {
		backend := config.Backend{Host: tc.host, URLPattern: tc.pattern, Method: "GET"}
		p := NewRequestBuilderMiddleware(&backend)(dummyProxy(&Response{}))
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				p(context.Background(), &Request{Params: params})
			}
		})
	}
}
