// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"context"
	"testing"

	"github.com/luraproject/lura/v3/config"
)

func TestURLPattern_GeneratePath(t *testing.T) {
	const (
		pathPattern  = "/users/{{.Id}}/profile"
		queryPattern = "/search?q={{.Id}}"
		hostPattern  = "http://{{.Id}}.example.com/users/{{.Id}}"
	)
	for _, tc := range []struct {
		name    string
		pattern string
		value   string
		escape  bool
		want    string
		err     error
	}{
		// benign values, option off and on
		{name: "plain", pattern: pathPattern, value: "alice", want: "/users/alice/profile"},
		{name: "plain escaped", pattern: pathPattern, value: "alice", escape: true, want: "/users/alice/profile"},
		{name: "pipe", pattern: pathPattern, value: "auth0|123", want: "/users/auth0|123/profile"},
		{name: "pipe escaped", pattern: pathPattern, value: "auth0|123", escape: true, want: "/users/auth0%7C123/profile"},
		{name: "commas", pattern: pathPattern, value: "a,b,c", want: "/users/a,b,c/profile"},
		{name: "commas escaped", pattern: pathPattern, value: "a,b,c", escape: true, want: "/users/a%2Cb%2Cc/profile"},
		{name: "email", pattern: pathPattern, value: "user@example.com", want: "/users/user@example.com/profile"},
		{name: "email escaped", pattern: pathPattern, value: "user@example.com", escape: true, want: "/users/user@example.com/profile"},
		{name: "version", pattern: pathPattern, value: "v1.2", want: "/users/v1.2/profile"},
		{name: "version escaped", pattern: pathPattern, value: "v1.2", escape: true, want: "/users/v1.2/profile"},
		{name: "inner dots", pattern: pathPattern, value: "a..b", want: "/users/a..b/profile"},
		{name: "inner dots escaped", pattern: pathPattern, value: "a..b", escape: true, want: "/users/a..b/profile"},
		{name: "file", pattern: pathPattern, value: "file.txt", want: "/users/file.txt/profile"},
		{name: "triple dot", pattern: pathPattern, value: "...", want: "/users/.../profile"},

		// injection: only escaped with the option
		{name: "question mark", pattern: pathPattern, value: "a?evil=1", want: "/users/a?evil=1/profile"},
		{name: "question mark escaped", pattern: pathPattern, value: "a?evil=1", escape: true, want: "/users/a%3Fevil=1/profile"},
		{name: "hash", pattern: pathPattern, value: "a#b", want: "/users/a#b/profile"},
		{name: "hash escaped", pattern: pathPattern, value: "a#b", escape: true, want: "/users/a%23b/profile"},
		{name: "slash", pattern: pathPattern, value: "a/b", want: "/users/a/b/profile"},
		{name: "slash escaped", pattern: pathPattern, value: "a/b", escape: true, want: "/users/a%2Fb/profile"},
		{name: "encoded slash", pattern: pathPattern, value: "a%2Fb", want: "/users/a%2Fb/profile"},
		{name: "encoded slash escaped (CVE-2022-1561)", pattern: pathPattern, value: "a%2Fb", escape: true, want: "/users/a%252Fb/profile"},

		// dot segments in the path: always rejected
		{name: "dotdot", pattern: pathPattern, value: "..", err: ErrDotSegmentParam},
		{name: "dotdot escaped", pattern: pathPattern, value: "..", escape: true, err: ErrDotSegmentParam},
		{name: "dot", pattern: pathPattern, value: ".", err: ErrDotSegmentParam},
		{name: "dot escaped", pattern: pathPattern, value: ".", escape: true, err: ErrDotSegmentParam},
		{name: "leading dotdot", pattern: pathPattern, value: "../admin", err: ErrDotSegmentParam},
		{name: "leading dotdot escaped", pattern: pathPattern, value: "../admin", escape: true, err: ErrDotSegmentParam},
		{name: "inner dotdot", pattern: pathPattern, value: "a/../b", err: ErrDotSegmentParam},
		{name: "trailing dotdot", pattern: pathPattern, value: "a/..", err: ErrDotSegmentParam},
		{name: "leading dot", pattern: pathPattern, value: "./x", err: ErrDotSegmentParam},
		{name: "encoded dotdot", pattern: pathPattern, value: "%2e%2e", err: ErrDotSegmentParam},
		{name: "encoded dotdot escaped", pattern: pathPattern, value: "%2e%2e", escape: true, err: ErrDotSegmentParam},
		{name: "upper encoded dotdot", pattern: pathPattern, value: "%2E%2E", err: ErrDotSegmentParam},
		{name: "mixed encoded dotdot", pattern: pathPattern, value: ".%2e", err: ErrDotSegmentParam},
		{name: "dotdot encoded slash", pattern: pathPattern, value: "..%2Fadmin", err: ErrDotSegmentParam},
		{name: "dotdot encoded slash escaped", pattern: pathPattern, value: "..%2Fadmin", escape: true, err: ErrDotSegmentParam},
		{name: "dotdot then query", pattern: pathPattern, value: "..?x=", err: ErrDotSegmentParam},
		{name: "dotdot then fragment", pattern: pathPattern, value: "..#", err: ErrDotSegmentParam},
		{name: "traversal then query", pattern: pathPattern, value: "../../internal/metrics?x=", err: ErrDotSegmentParam},
		{name: "dotdot then query escaped", pattern: pathPattern, value: "..?x=", escape: true, want: "/users/..%3Fx=/profile"},
		{name: "double encoded dotdot", pattern: pathPattern, value: "%252e%252e", want: "/users/%252e%252e/profile"},
		{name: "invalid encoding", pattern: pathPattern, value: "%zz", err: ErrInvalidEscapeParam},
		{name: "invalid encoding escaped", pattern: pathPattern, value: "%zz", escape: true, want: "/users/%25zz/profile"},
		{name: "truncated encoding", pattern: pathPattern, value: "a%2", err: ErrInvalidEscapeParam},
		{name: "invalid encoding in the query part of the value", pattern: pathPattern, value: "a?%zz", want: "/users/a?%zz/profile"},
		{name: "query invalid encoding", pattern: queryPattern, value: "%zz", want: "/search?q=%zz"},
		{name: "invalid encoding with dotdot", pattern: pathPattern, value: "%zz/..", err: ErrDotSegmentParam},
		{name: "dotdot with path param", pattern: pathPattern, value: "..;", err: ErrDotSegmentParam},
		{name: "dotdot with path param escaped", pattern: pathPattern, value: "..;", escape: true, err: ErrDotSegmentParam},
		{name: "dot with path param", pattern: pathPattern, value: ".;", err: ErrDotSegmentParam},
		{name: "dotdot with path param value", pattern: pathPattern, value: "..;x=1", err: ErrDotSegmentParam},
		{name: "traversal with path params", pattern: pathPattern, value: "a/..;/..;/admin", err: ErrDotSegmentParam},
		{name: "encoded dotdot with encoded path param", pattern: pathPattern, value: "%2e%2e%3b", err: ErrDotSegmentParam},
		{name: "path param after dots in the segment", pattern: pathPattern, value: "...;", want: "/users/...;/profile"},
		{name: "path param before dotdot", pattern: pathPattern, value: ";..", want: "/users/;../profile"},

		// query position: no dot segment check
		{name: "query dotdot", pattern: queryPattern, value: "..", want: "/search?q=.."},
		{name: "query dotdot escaped", pattern: queryPattern, value: "..", escape: true, want: "/search?q=.."},
		{name: "query traversal", pattern: queryPattern, value: "../admin", want: "/search?q=../admin"},
		{name: "query ampersand", pattern: queryPattern, value: "x&admin=1", want: "/search?q=x&admin=1"},
		{name: "query ampersand escaped", pattern: queryPattern, value: "x&admin=1", escape: true, want: "/search?q=x%26admin%3D1"},
		{name: "query hash escaped", pattern: queryPattern, value: "a#b", escape: true, want: "/search?q=a%23b"},
		{name: "query percent escaped", pattern: queryPattern, value: "a%26b", escape: true, want: "/search?q=a%2526b"},
		{name: "fragment position", pattern: "/a#{{.Id}}", value: "..", want: "/a#.."},

		// host position (EE dynamic host)
		{name: "host", pattern: hostPattern, value: "tenant", want: "http://tenant.example.com/users/tenant"},
		{name: "host escaped", pattern: hostPattern, value: "tenant-1", escape: true, want: "http://tenant-1.example.com/users/tenant-1"},
		{name: "host injection", pattern: hostPattern, value: "evil.com/x?", want: "http://evil.com/x?.example.com/users/evil.com/x?"},
		{name: "host injection escaped", pattern: hostPattern, value: "evil.com/x?", escape: true, err: ErrInvalidHostParam},
		{name: "host userinfo escaped", pattern: hostPattern, value: "evil.com@", escape: true, err: ErrInvalidHostParam},
		{name: "host port escaped", pattern: hostPattern, value: "evil.com:80", escape: true, err: ErrInvalidHostParam},
		{name: "host empty escaped", pattern: hostPattern, value: "", escape: true, err: ErrInvalidHostParam},
		{name: "host dotdot", pattern: hostPattern, value: "..", err: ErrDotSegmentParam},
		{name: "host with a traversal", pattern: "http://{{.Id}}/users", value: "x/../admin", err: ErrDotSegmentParam},
		{name: "host with an encoded traversal", pattern: "http://{{.Id}}/users", value: "x/%2e%2e/admin", err: ErrDotSegmentParam},
		{name: "host with a traversal escaped", pattern: "http://{{.Id}}/users", value: "x/../admin", escape: true, err: ErrInvalidHostParam},
		{name: "host with a path", pattern: "http://{{.Id}}/users", value: "x/admin", want: "http://x/admin/users"},
		{name: "host with a traversal in the query", pattern: "http://{{.Id}}/users", value: "x?/../admin", want: "http://x?/../admin/users"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Request{Path: "untouched", Params: map[string]string{"Id": tc.value}}
			err := NewURLPattern(tc.pattern, URLPatternOptions{EscapeParams: tc.escape}).GeneratePath(&r)
			if err != tc.err {
				t.Errorf("unexpected error. have: %v, want: %v", err, tc.err)
				return
			}
			if err != nil {
				if r.Path != "untouched" {
					t.Errorf("the path was changed on error: %s", r.Path)
				}
				return
			}
			if r.Path != tc.want {
				t.Errorf("unexpected path. have: %s, want: %s", r.Path, tc.want)
			}
		})
	}
}

func TestURLPattern_GeneratePath_params(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pattern string
		params  map[string]string
		escape  bool
		want    string
		err     error
	}{
		{name: "no params", pattern: "/a/{{.Id}}", want: "/a/{{.Id}}"},
		{name: "no placeholders", pattern: "/a", params: map[string]string{"Id": "1"}, want: "/a"},
		{name: "missing param", pattern: "/a/{{.Id}}/{{.Other}}", params: map[string]string{"Id": "1"}, want: "/a/1/{{.Other}}"},
		{name: "unused param with dotdot", pattern: "/a/{{.Id}}", params: map[string]string{"Id": "1", "Unused": "../admin"}, want: "/a/1"},
		{name: "repeated placeholder", pattern: "/a/{{.Id}}/b/{{.Id}}", params: map[string]string{"Id": "1"}, want: "/a/1/b/1"},
		{name: "several placeholders", pattern: "/a/{{.Supu}}/foo/{{.Foo}}/b?c={{.Tupu}}", params: map[string]string{"Supu": "42", "Foo": "bar", "Tupu": "false"}, want: "/a/42/foo/bar/b?c=false"},
		{name: "jwt and sequential keys", pattern: "/u/{{.JWT.sub}}/{{.Resp0_nickname}}", params: map[string]string{"JWT.sub": "alice", "Resp0_nickname": "bob"}, want: "/u/alice/bob"},
		{name: "escape completed by the next param", pattern: "/a/{{.X}}{{.Y}}/b", params: map[string]string{"X": "%2", "Y": "e%2e"}, err: ErrInvalidEscapeParam},
		{name: "escape completed by the literal", pattern: "/a/{{.X}}e/b", params: map[string]string{"X": ".%2"}, err: ErrInvalidEscapeParam},
		{name: "adjacent dots", pattern: "/a/{{.X}}{{.Y}}/b", params: map[string]string{"X": ".", "Y": "."}, err: ErrDotSegmentParam},
		{name: "literal dots between params", pattern: "/compare/{{.A}}..{{.B}}", params: map[string]string{"A": "x/", "B": "/admin"}, err: ErrDotSegmentParam},
		{name: "literal dots between params escaped", pattern: "/compare/{{.A}}..{{.B}}", params: map[string]string{"A": "x/", "B": "/admin"}, escape: true, err: ErrDotSegmentParam},
		{name: "literal dots between empty params", pattern: "/compare/{{.A}}..{{.B}}", params: map[string]string{"A": "", "B": ""}, err: ErrDotSegmentParam},
		{name: "literal dots between empty params escaped", pattern: "/compare/{{.A}}..{{.B}}", params: map[string]string{"A": "", "B": ""}, escape: true, err: ErrDotSegmentParam},
		{name: "literal dots between params ok", pattern: "/compare/{{.A}}..{{.B}}", params: map[string]string{"A": "v1", "B": "v2"}, want: "/compare/v1..v2"},
		{name: "literal dot after a param", pattern: "/files/{{.A}}./b", params: map[string]string{"A": "x/"}, err: ErrDotSegmentParam},
		{name: "literal encoded dot after a param", pattern: "/files/{{.A}}%2e/b", params: map[string]string{"A": "."}, err: ErrDotSegmentParam},
		{name: "literal dot before a param", pattern: "/files/.{{.A}}", params: map[string]string{"A": ";x"}, err: ErrDotSegmentParam},
		{name: "literal extension", pattern: "/files/{{.A}}.json", params: map[string]string{"A": "report"}, want: "/files/report.json"},
		{name: "literal dots in the query", pattern: "/files/{{.A}}?v={{.B}}..", params: map[string]string{"A": "x", "B": "."}, want: "/files/x?v=..."},
		{name: "literal dots with host", pattern: "http://{{.H}}.example.com/files/{{.A}}..", params: map[string]string{"H": "api", "A": ""}, err: ErrDotSegmentParam},
		{name: "literal dot between host params", pattern: "http://{{.A}}.{{.B}}/x", params: map[string]string{"A": "x/", "B": ""}, err: ErrDotSegmentParam},
		{name: "literal dot between host params escaped", pattern: "http://{{.A}}.{{.B}}/x", params: map[string]string{"A": "x/", "B": ""}, escape: true, err: ErrInvalidHostParam},
		{name: "literal dot between host params ok", pattern: "http://{{.A}}.{{.B}}/x", params: map[string]string{"A": "api", "B": "example"}, want: "http://api.example/x"},
		{name: "host with a traversal and a scheme param", pattern: "{{.S}}://{{.H}}/users", params: map[string]string{"S": "http", "H": "x/../admin"}, err: ErrDotSegmentParam},
		{name: "host with a path and a scheme param", pattern: "{{.S}}://{{.H}}/users", params: map[string]string{"S": "http", "H": "x/admin"}, want: "http://x/admin/users"},
		{name: "literal dots with a scheme param", pattern: "{{.S}}://h/{{.A}}..", params: map[string]string{"S": "http", "A": ""}, err: ErrDotSegmentParam},
		{name: "literal dots with a scheme param ok", pattern: "{{.S}}://h/{{.A}}..", params: map[string]string{"S": "http", "A": "v"}, want: "http://h/v.."},
		{name: "host without a slash and a literal dotdot segment", pattern: "http://{{.H}}/v1/../users", params: map[string]string{"H": "api"}, want: "http://api/v1/../users"},
		{name: "host with a slash and a literal dotdot segment", pattern: "http://{{.H}}/v1/../users", params: map[string]string{"H": "api/x"}, err: ErrDotSegmentParam},
		{name: "path param after a host param", pattern: "http://{{.H}}/files/{{.A}}..", params: map[string]string{"H": "api", "A": ""}, err: ErrDotSegmentParam},
		{name: "literal dots with host ok", pattern: "http://{{.H}}.example.com/files/{{.A}}..", params: map[string]string{"H": "api", "A": "v"}, want: "http://api.example.com/files/v.."},
		{name: "value with a placeholder is not substituted again", pattern: "/a/{{.Id}}/{{.Other}}", params: map[string]string{"Id": "{{.Other}}", "Other": "x"}, want: "/a/{{.Other}}/x"},
		{name: "unclosed placeholder", pattern: "/a/{{.Id", params: map[string]string{"Id": "1"}, want: "/a/{{.Id"},
		{name: "adjacent placeholders", pattern: "/a/{{.Id}}{{.Other}}", params: map[string]string{"Id": "1", "Other": "2"}, want: "/a/12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Request{Params: tc.params}
			err := NewURLPattern(tc.pattern, URLPatternOptions{EscapeParams: tc.escape}).GeneratePath(&r)
			if err != tc.err {
				t.Errorf("unexpected error. have: %v, want: %v", err, tc.err)
				return
			}
			if err != nil {
				return
			}
			if r.Path != tc.want {
				t.Errorf("unexpected path. have: %s, want: %s", r.Path, tc.want)
			}
		})
	}
}

func TestURLParamError_StatusCode(t *testing.T) {
	for _, err := range []error{ErrDotSegmentParam, ErrInvalidHostParam, ErrInvalidEscapeParam} {
		e, ok := err.(interface{ StatusCode() int })
		if !ok {
			t.Errorf("%v does not implement StatusCode", err)
			continue
		}
		if sc := e.StatusCode(); sc != 400 {
			t.Errorf("unexpected status code for %v. have: %d, want: 400", err, sc)
		}
	}
}

func TestEscapeURLParams(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra config.ExtraConfig
		want  bool
	}{
		{name: "nil", want: false},
		{name: "no namespace", extra: config.ExtraConfig{"other": map[string]interface{}{escapeURLParamsKey: true}}, want: false},
		{name: "wrong namespace type", extra: config.ExtraConfig{Namespace: true}, want: false},
		{name: "missing key", extra: config.ExtraConfig{Namespace: map[string]interface{}{"shadow": true}}, want: false},
		{name: "wrong key type", extra: config.ExtraConfig{Namespace: map[string]interface{}{escapeURLParamsKey: "true"}}, want: false},
		{name: "false", extra: config.ExtraConfig{Namespace: map[string]interface{}{escapeURLParamsKey: false}}, want: false},
		{name: "true", extra: config.ExtraConfig{Namespace: map[string]interface{}{escapeURLParamsKey: true}}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if have := EscapeURLParams(tc.extra); have != tc.want {
				t.Errorf("have: %v, want: %v", have, tc.want)
			}
		})
	}
}

func TestURLPattern_GeneratePath_backslash(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pattern   string
		value     string
		escape    bool
		backslash bool
		want      string
		err       error
	}{
		{name: "dotdot", pattern: "/a/{{.X}}/b", value: `..\admin`, want: `/a/..\admin/b`},
		{name: "dotdot rejected", pattern: "/a/{{.X}}/b", value: `..\admin`, backslash: true, err: ErrDotSegmentParam},
		{name: "dotdot rejected escaped", pattern: "/a/{{.X}}/b", value: `..\admin`, backslash: true, escape: true, err: ErrDotSegmentParam},
		{name: "dotdot escaped", pattern: "/a/{{.X}}/b", value: `..\admin`, escape: true, want: "/a/..%5Cadmin/b"},
		{name: "trailing dotdot rejected", pattern: "/a/{{.X}}/b", value: `x\..`, backslash: true, err: ErrDotSegmentParam},
		{name: "dot rejected", pattern: "/a/{{.X}}/b", value: `.\x`, backslash: true, err: ErrDotSegmentParam},
		{name: "encoded dotdot rejected", pattern: "/a/{{.X}}/b", value: "..%5Cadmin", backslash: true, err: ErrDotSegmentParam},
		{name: "encoded dotdot lower rejected", pattern: "/a/{{.X}}/b", value: "%2e%2e%5cadmin", backslash: true, err: ErrDotSegmentParam},
		{name: "encoded dotdot", pattern: "/a/{{.X}}/b", value: "..%5Cadmin", want: "/a/..%5Cadmin/b"},
		{name: "dotdot with path param rejected", pattern: "/a/{{.X}}/b", value: `..;\admin`, backslash: true, err: ErrDotSegmentParam},
		{name: "literal dots rejected", pattern: "/a/{{.X}}..{{.Y}}", value: `\`, backslash: true, err: ErrDotSegmentParam},
		{name: "backslash without dots", pattern: "/a/{{.X}}/b", value: `x\y`, backslash: true, want: `/a/x\y/b`},
		{name: "dots inside a segment", pattern: "/a/{{.X}}/b", value: `x..\...`, backslash: true, want: `/a/x..\.../b`},
		{name: "query", pattern: "/a?q={{.X}}", value: `..\admin`, backslash: true, want: `/a?q=..\admin`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Request{Params: map[string]string{"X": tc.value, "Y": tc.value}}
			err := NewURLPattern(tc.pattern, URLPatternOptions{EscapeParams: tc.escape, BackslashSeparator: tc.backslash}).GeneratePath(&r)
			if err != tc.err {
				t.Errorf("unexpected error. have: %v, want: %v", err, tc.err)
				return
			}
			if err == nil && r.Path != tc.want {
				t.Errorf("unexpected path. have: %s, want: %s", r.Path, tc.want)
			}
		})
	}
}

func TestRejectBackslashDotSegments(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra config.ExtraConfig
		want  bool
	}{
		{name: "nil", want: false},
		{name: "wrong key type", extra: config.ExtraConfig{Namespace: map[string]interface{}{rejectBackslashDotSegmentsKey: "true"}}, want: false},
		{name: "false", extra: config.ExtraConfig{Namespace: map[string]interface{}{rejectBackslashDotSegmentsKey: false}}, want: false},
		{name: "true", extra: config.ExtraConfig{Namespace: map[string]interface{}{rejectBackslashDotSegmentsKey: true}}, want: true},
		{name: "other flag", extra: config.ExtraConfig{Namespace: map[string]interface{}{escapeURLParamsKey: true}}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if have := RejectBackslashDotSegments(tc.extra); have != tc.want {
				t.Errorf("have: %v, want: %v", have, tc.want)
			}
		})
	}
}

func TestNewRequestBuilderMiddleware_urlParams(t *testing.T) {
	for _, tc := range []struct {
		name   string
		extra  config.ExtraConfig
		value  string
		want   string
		err    error
		called bool
	}{
		{name: "plain", value: "alice", want: "/users/alice/profile", called: true},
		{name: "dotdot", value: "../../admin", err: ErrDotSegmentParam},
		{name: "query injection", value: "a?evil=1", want: "/users/a?evil=1/profile", called: true},
		{
			name:   "query injection escaped",
			extra:  config.ExtraConfig{Namespace: map[string]interface{}{escapeURLParamsKey: true}},
			value:  "a?evil=1",
			want:   "/users/a%3Fevil=1/profile",
			called: true,
		},
		{name: "backslash dotdot", value: `..\admin`, want: `/users/..\admin/profile`, called: true},
		{
			name:  "backslash dotdot rejected",
			extra: config.ExtraConfig{Namespace: map[string]interface{}{rejectBackslashDotSegmentsKey: true}},
			value: `..\admin`,
			err:   ErrDotSegmentParam,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := config.Backend{
				URLPattern:  "/users/{{.JWT.sub}}/profile",
				Method:      "GET",
				ExtraConfig: tc.extra,
			}
			called := false
			p := NewRequestBuilderMiddleware(&backend)(func(_ context.Context, r *Request) (*Response, error) {
				called = true
				if r.Path != tc.want {
					t.Errorf("unexpected path. have: %s, want: %s", r.Path, tc.want)
				}
				return &Response{IsComplete: true}, nil
			})
			_, err := p(context.Background(), &Request{Params: map[string]string{"JWT.sub": tc.value}})
			if err != tc.err {
				t.Errorf("unexpected error. have: %v, want: %v", err, tc.err)
			}
			if called != tc.called {
				t.Errorf("unexpected call to the next proxy. have: %v, want: %v", called, tc.called)
			}
		})
	}
}

func TestURLPattern_GeneratePath_hostInPattern(t *testing.T) {
	const pattern = "/{{.Id}}.example.com:8080/users/{{.Id}}?q={{.Id}}"
	for _, tc := range []struct {
		name   string
		value  string
		host   bool
		escape bool
		want   string
		err    error
	}{
		{name: "plain", value: "tenant", host: true, want: "/tenant.example.com:8080/users/tenant?q=tenant"},
		{name: "plain escaped", value: "tenant", host: true, escape: true, want: "/tenant.example.com:8080/users/tenant?q=tenant"},
		{name: "host injection", value: "evil.com/x?", host: true, want: "/evil.com/x?.example.com:8080/users/evil.com/x??q=evil.com/x?"},
		{name: "host injection escaped", value: "evil.com/x?", host: true, escape: true, err: ErrInvalidHostParam},
		{name: "host dotdot", value: "..", host: true, err: ErrDotSegmentParam},
		{name: "host with a traversal", value: "x/../admin", host: true, err: ErrDotSegmentParam},
		// without the option the first segment is a path segment
		{name: "path injection escaped", value: "evil.com/x?", escape: true, want: "/evil.com%2Fx%3F.example.com:8080/users/evil.com%2Fx%3F?q=evil.com%2Fx%3F"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Request{Params: map[string]string{"Id": tc.value}}
			err := NewURLPattern(pattern, URLPatternOptions{EscapeParams: tc.escape, HostInPattern: tc.host}).GeneratePath(&r)
			if err != tc.err {
				t.Errorf("unexpected error. have: %v, want: %v", err, tc.err)
				return
			}
			if err == nil && r.Path != tc.want {
				t.Errorf("unexpected path. have: %s, want: %s", r.Path, tc.want)
			}
		})
	}
}

func TestNewRequestBuilderMiddleware_hostInPattern(t *testing.T) {
	backend := config.Backend{
		Host:        []string{"https:/"},
		URLPattern:  "/{{.Tenant}}.example.com/users",
		Method:      "GET",
		ExtraConfig: config.ExtraConfig{Namespace: map[string]interface{}{escapeURLParamsKey: true}},
	}
	p := NewRequestBuilderMiddleware(&backend)(func(_ context.Context, _ *Request) (*Response, error) {
		t.Error("the next proxy should not be called")
		return nil, nil
	})
	if _, err := p(context.Background(), &Request{Params: map[string]string{"Tenant": "evil.com/x?"}}); err != ErrInvalidHostParam {
		t.Errorf("unexpected error. have: %v, want: %v", err, ErrInvalidHostParam)
	}
}
