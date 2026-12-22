// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/luraproject/lura/v3/config"
)

const (
	escapeURLParamsKey            = "escape_url_params"
	rejectBackslashDotSegmentsKey = "reject_backslash_dot_segments"
)

// URLParamError is the error returned when a param can not be substituted in a url pattern.
// It is a client error: its StatusCode is 400.
type URLParamError struct {
	msg string
}

// Error implements the error interface
func (e URLParamError) Error() string { return e.msg }

// StatusCode returns the status code to send to the client: 400
func (URLParamError) StatusCode() int { return http.StatusBadRequest }

var (
	// ErrDotSegmentParam is returned when a param substituted in the path part of a url pattern
	// has a "." or ".." segment, also percent-encoded
	ErrDotSegmentParam error = URLParamError{msg: "dot segment in url param"}
	// ErrInvalidHostParam is returned when the url params are escaped and a param substituted in
	// the host part of a url pattern has characters not allowed in a hostname
	ErrInvalidHostParam error = URLParamError{msg: "invalid hostname in url param"}
	// ErrInvalidEscapeParam is returned when the url params are not escaped and a param substituted
	// in the path part of a url pattern has an invalid percent-encoding, like "%2" or "%zz"
	ErrInvalidEscapeParam error = URLParamError{msg: "invalid escape in url param"}
)

// URLPatternOptions defines how the params are substituted in a URLPattern
type URLPatternOptions struct {
	// EscapeParams escapes every substituted value according to its position in the pattern:
	// url.PathEscape in the path, url.QueryEscape in the query and fragment, and only hostname
	// characters (letters, digits, '.', '-' and '_') in the scheme and host. Default: false
	EscapeParams bool
	// HostInPattern declares that the first segment of the pattern is the host of the backend, as
	// in "/{{.Tenant}}.example.com/users", which completes a host like "https:/". Patterns with a
	// scheme ("ws://{{.Host}}/users") do not need it. Default: false
	HostInPattern bool
	// BackslashSeparator also splits the path segments of the substituted values at '\' (and its
	// percent-encoded form) when looking for dot segments, as IIS and ASP.NET do: "..\admin" is
	// rejected with ErrDotSegmentParam. Default: false
	BackslashSeparator bool
}

// EscapeURLParams returns the value of the escape_url_params flag in the proxy namespace of the
// received extra config. Default: false
func EscapeURLParams(extra config.ExtraConfig) bool {
	return proxyFlag(extra, escapeURLParamsKey)
}

// RejectBackslashDotSegments returns the value of the reject_backslash_dot_segments flag in the
// proxy namespace of the received extra config. Default: false
func RejectBackslashDotSegments(extra config.ExtraConfig) bool {
	return proxyFlag(extra, rejectBackslashDotSegmentsKey)
}

func proxyFlag(extra config.ExtraConfig, key string) bool {
	v, ok := extra[Namespace]
	if !ok {
		return false
	}
	e, ok := v.(map[string]interface{})
	if !ok {
		return false
	}
	b, ok := e[key].(bool)
	return ok && b
}

type paramPosition uint8

const (
	positionPath paramPosition = iota
	positionQuery
	positionHost
)

type urlPatternChunk struct {
	// literal is the text to copy, or the raw placeholder when key is not empty
	literal string
	key     string
	pos     paramPosition
}

// URLPattern is a backend url pattern ("/users/{{.Id}}?q={{.Q}}") parsed once, so the requests
// only pay for the substitution of their params.
//
// Values substituted in the path part are always rejected with ErrDotSegmentParam when they
// have a "." or ".." segment, also percent-encoded. Values in the query part are not checked.
// Params not used by the pattern are ignored, and placeholders without a param are kept as they
// are.
type URLPattern struct {
	pattern string
	chunks  []urlPatternChunk
	escape  bool
	size    int
	// static is true when the pattern has no placeholders
	static bool
	// checkPath is true when the path part of the result is checked for dot segments again, because
	// a path placeholder shares a segment with a literal '.' or '%' ("/{{.A}}..{{.B}}")
	checkPath bool
	// checkHost is true when the host placeholders are not escaped: a host value with a '/' moves part
	// of the value into the path ("http://{{.Host}}/users" with "x/../admin"), so the requests with
	// one of those values get the check of checkPath
	checkHost bool
	hostStart int
	// separators are the characters that end a path segment when looking for dot segments
	separators string
}

// NewURLPattern parses the received url pattern, as stored in config.Backend.URLPattern
func NewURLPattern(pattern string, opts URLPatternOptions) *URLPattern {
	u := &URLPattern{pattern: pattern, escape: opts.EscapeParams, separators: "/"}
	if opts.BackslashSeparator {
		u.separators = `/\`
	}
	defer u.setCheckPath()

	// hostStart is where the host starts: the literal before it can not end the host
	pos := positionPath
	hostStart := 0
	if i := strings.Index(pattern, "://"); i > 0 && !strings.ContainsAny(pattern[:i], "/?#") {
		pos = positionHost
		hostStart = i + 3
	} else if opts.HostInPattern && strings.HasPrefix(pattern, "/") {
		pos = positionHost
		hostStart = 1
	}
	u.hostStart = hostStart

	rest := pattern
	offset := 0
	for {
		start := strings.Index(rest, "{{.")
		if start < 0 {
			break
		}
		end := strings.Index(rest[start+3:], "}}")
		if end < 0 {
			break
		}
		end += start + 3 + 2

		if start > 0 {
			pos = positionAfter(pos, rest[:start], offset, hostStart)
			u.chunks = append(u.chunks, urlPatternChunk{literal: rest[:start]})
			u.size += start
		}
		u.chunks = append(u.chunks, urlPatternChunk{
			literal: rest[start:end],
			key:     rest[start+3 : end-2],
			pos:     pos,
		})
		offset += end
		rest = rest[end:]
	}
	if rest != "" {
		u.chunks = append(u.chunks, urlPatternChunk{literal: rest})
		u.size += len(rest)
	}
	u.static = len(u.chunks) == 0 || (len(u.chunks) == 1 && u.chunks[0].key == "")
	return u
}

// setCheckPath enables the check of the path part of the result when a path placeholder is next to
// a literal with a '.' or a '%' in the same segment, and the check of the requests with a '/' in a
// host value when the host placeholders are not escaped
func (u *URLPattern) setCheckPath() {
	for i, c := range u.chunks {
		if c.key == "" {
			continue
		}
		switch {
		case c.pos == positionHost && !u.escape:
			u.checkHost = true
		case c.pos == positionPath && !u.checkPath:
			u.checkPath = strings.ContainsAny(u.segmentBefore(i), ".%") || strings.ContainsAny(u.segmentAfter(i), ".%")
		}
	}
}

// segmentBefore returns the part of the path segment of the chunk i in the literal before it
func (u *URLPattern) segmentBefore(i int) string {
	if i == 0 || u.chunks[i-1].key != "" {
		return ""
	}
	l := u.chunks[i-1].literal
	if j := strings.LastIndexByte(l, '/'); j >= 0 {
		l = l[j+1:]
	}
	return l
}

// segmentAfter returns the part of the path segment of the chunk i in the literal after it
func (u *URLPattern) segmentAfter(i int) string {
	if i+1 >= len(u.chunks) || u.chunks[i+1].key != "" {
		return ""
	}
	l := u.chunks[i+1].literal
	if j := strings.IndexAny(l, "/?#"); j >= 0 {
		l = l[:j]
	}
	return l
}

// pathPart returns the path part of the generated url: after the host, when the pattern has one,
// and before the query string
func (u *URLPattern) pathPart(p string) string {
	if u.hostStart > 0 {
		start := u.hostStart
		if start > 1 {
			// a placeholder in the scheme moves the host: the first "://" of the result ends the scheme
			j := strings.Index(p, "://")
			if j < 0 {
				return ""
			}
			start = j + 3
		}
		if start > len(p) {
			return ""
		}
		i := strings.IndexAny(p[start:], "/?#")
		if i < 0 || p[start+i] != '/' {
			return ""
		}
		p = p[start+i:]
	}
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return p
}

// positionAfter returns the position of the pattern after the received literal, that starts at
// offset in the pattern
func positionAfter(pos paramPosition, literal string, offset, hostStart int) paramPosition {
	if pos == positionQuery {
		return pos
	}
	if strings.ContainsAny(literal, "?#") {
		return positionQuery
	}
	if pos == positionHost {
		// the "://" of the scheme, or the leading "/" of a host in the pattern, does not end the host
		from := hostStart - offset
		if from < 0 {
			from = 0
		}
		if from < len(literal) && strings.Contains(literal[from:], "/") {
			return positionPath
		}
	}
	return pos
}

// GeneratePath substitutes the params of the request in the pattern and stores the result in
// r.Path. It returns a URLParamError, and leaves r.Path untouched, when a param is rejected.
func (u *URLPattern) GeneratePath(r *Request) error {
	if u.static || len(r.Params) == 0 {
		r.Path = u.pattern
		return nil
	}

	// values is presized for the usual patterns, with few placeholders
	var values [8]string
	vs := values[:0]
	size := u.size
	check := u.checkPath
	for _, c := range u.chunks {
		if c.key == "" {
			continue
		}
		v, moved, err := u.value(r.Params, c)
		if err != nil {
			return err
		}
		check = check || moved
		vs = append(vs, v)
		size += len(v)
	}

	var sb strings.Builder
	sb.Grow(size)
	i := 0
	for _, c := range u.chunks {
		if c.key == "" {
			sb.WriteString(c.literal)
			continue
		}
		sb.WriteString(vs[i])
		i++
	}
	result := sb.String()
	if check {
		if err := u.checkResult(result); err != nil {
			return err
		}
	}
	r.Path = result
	return nil
}

// value returns the text for the placeholder chunk c: its substituted param, or the placeholder
// when the param is missing. moved is true when an unescaped host value has a '/', which moves the
// rest of the value into the path.
func (u *URLPattern) value(params map[string]string, c urlPatternChunk) (v string, moved bool, err error) {
	v, ok := params[c.key]
	if !ok {
		return c.literal, false, nil
	}
	if v, err = u.substitute(v, c.pos); err != nil {
		return "", false, err
	}
	return v, u.checkHost && c.pos == positionHost && strings.IndexByte(v, '/') >= 0, nil
}

// checkResult returns ErrDotSegmentParam when the path part of the generated url has a dot segment,
// also percent-encoded
func (u *URLPattern) checkResult(result string) error {
	p := u.pathPart(result)
	if isDotSegment(p, u.separators) {
		return ErrDotSegmentParam
	}
	if !strings.Contains(p, "%") {
		return nil
	}
	// an invalid escape of the literals is left to url.Parse, as with any other pattern
	if d, err := url.PathUnescape(p); err == nil && isDotSegment(d, u.separators) {
		return ErrDotSegmentParam
	}
	return nil
}

func (u *URLPattern) substitute(v string, pos paramPosition) (string, error) {
	switch pos {
	case positionPath:
		if err := checkPathParam(v, u.escape, u.separators); err != nil {
			return "", err
		}
		if u.escape {
			return url.PathEscape(v), nil
		}
	case positionQuery:
		if u.escape {
			return url.QueryEscape(v), nil
		}
	case positionHost:
		if u.escape && !isHostname(v) {
			return "", ErrInvalidHostParam
		}
	}
	return v, nil
}

// checkPathParam returns ErrDotSegmentParam when the value, or its percent-decoded form, has a
// "." or ".." segment. When the value is not escaped, a '?' or '#' ends the path part of the value,
// and an invalid escape returns ErrInvalidEscapeParam: the next chunk of the pattern could complete
// it ("%2" + "e%2e" is "%2e%2e"), and url.Parse would reject it later anyway.
func checkPathParam(v string, escaped bool, separators string) error {
	if !strings.ContainsAny(v, ".%") {
		return nil
	}
	if !escaped {
		if i := strings.IndexAny(v, "?#"); i >= 0 {
			v = v[:i]
		}
	}
	if isDotSegment(v, separators) {
		return ErrDotSegmentParam
	}
	if !strings.Contains(v, "%") {
		return nil
	}
	d, err := url.PathUnescape(v)
	if err != nil {
		if escaped {
			// escaping encodes the '%', so the value can not be completed by the next chunk
			return nil
		}
		return ErrInvalidEscapeParam
	}
	if isDotSegment(d, separators) {
		return ErrDotSegmentParam
	}
	return nil
}

// isDotSegment reports whether any segment of v is "." or "..", ignoring its path parameters:
// servers like Tomcat drop them before removing dot segments, so "..;x=1" is read as "..".
// The segments end at any of the received separators.
func isDotSegment(v, separators string) bool {
	for {
		var i int
		if len(separators) == 1 {
			i = strings.IndexByte(v, separators[0])
		} else {
			i = strings.IndexAny(v, separators)
		}
		if i < 0 {
			return isDot(v)
		}
		if isDot(v[:i]) {
			return true
		}
		v = v[i+1:]
	}
}

func isDot(s string) bool {
	if i := strings.IndexByte(s, ';'); i >= 0 {
		s = s[:i]
	}
	return s == "." || s == ".."
}

func isHostname(v string) bool {
	for i := 0; i < len(v); i++ {
		c := v[i]
		if ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') ||
			c == '.' || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return v != ""
}

// GeneratePathWithOptions substitutes the params of the request in the url pattern and stores
// the result in r.Path. It parses the pattern on every call: build a URLPattern with
// NewURLPattern when the pattern is reused.
func (r *Request) GeneratePathWithOptions(urlPattern string, opts URLPatternOptions) error {
	return NewURLPattern(urlPattern, opts).GeneratePath(r)
}
