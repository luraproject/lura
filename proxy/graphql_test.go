// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luraproject/lura/v3/config"
	"github.com/luraproject/lura/v3/encoding"
	"github.com/luraproject/lura/v3/logging"
	"github.com/luraproject/lura/v3/transport/http/client/graphql"
)

func TestNewGraphQLMiddleware_mutation(t *testing.T) {
	query := "mutation addAuthor($author: [AddAuthorInput!]!) {\n  addAuthor(input: $author) {\n    author {\n      id\n      name\n    }\n  }\n}\n"
	mw := NewGraphQLMiddleware(
		logging.NoOp,
		&config.Backend{
			ExtraConfig: config.ExtraConfig{
				graphql.Namespace: map[string]interface{}{
					"type":  "mutation",
					"query": query,
					"variables": map[string]interface{}{
						"author": map[string]interface{}{
							"name":  "A.N. Author",
							"dob":   "2000-01-01",
							"posts": []interface{}{},
						},
					},
				},
			},
		},
	)

	expectedResponse := &Response{
		Data: map[string]interface{}{"foo": "bar"},
	}
	prxy := mw(func(_ context.Context, req *Request) (*Response, error) {
		b, err := io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			return nil, err
		}
		var request graphql.GraphQLRequest
		if err := json.Unmarshal(b, &request); err != nil {
			return nil, err
		}
		return expectedResponse, nil
	})

	resp, err := prxy(context.Background(), &Request{
		Body: io.NopCloser(strings.NewReader(`{
			"name": "foo",
			"dob": "bar"
		}`)),
		Params:  map[string]string{},
		Headers: map[string][]string{},
	})

	if err != nil {
		t.Error(err)
		return
	}

	if !reflect.DeepEqual(resp, expectedResponse) {
		t.Errorf("unexpected response: %v", resp)
	}
}

func TestNewGraphQLMiddleware_query(t *testing.T) {
	query := "{ q(func: uid(1)) { uid } }"
	mw := NewGraphQLMiddleware(
		logging.NoOp,
		&config.Backend{
			ExtraConfig: config.ExtraConfig{
				graphql.Namespace: map[string]interface{}{
					"method": "get",
					"type":   "query",
					"query":  query,
					"variables": map[string]interface{}{
						"name":  "{foo}",
						"dob":   "{bar}",
						"posts": []interface{}{},
					},
				},
			},
		},
	)

	expectedResponse := &Response{Data: map[string]interface{}{"foo": "bar"}}

	prxy := mw(func(_ context.Context, req *Request) (*Response, error) {
		// the backend gets the operation from the URL
		urlQuery := req.URL.Query()
		request := graphql.GraphQLRequest{
			Query:         urlQuery.Get("query"),
			OperationName: urlQuery.Get("operationName"),
			Variables:     map[string]interface{}{},
		}
		json.Unmarshal([]byte(urlQuery.Get("variables")), &request.Variables)

		if have := urlQuery.Get("trace"); have != "1" {
			t.Errorf("unexpected URL query string trace: have %q, want %q", have, "1")
		}
		// and the components that read the query strings see it too
		if !reflect.DeepEqual(req.Query, urlQuery) {
			t.Errorf("unexpected query strings: have %v, want %v", req.Query, urlQuery)
		}

		if request.Query != query {
			t.Errorf("unexpected query: %s", request.Query)
		}
		if len(request.Variables) != 3 {
			t.Errorf("unexpected variables: %v", request.Variables)
		}
		if v, ok := request.Variables["name"].(string); !ok || v != "foo" {
			t.Errorf("unexpected var name: %v", request.Variables["name"])
		}
		if v, ok := request.Variables["dob"].(string); !ok || v != "bar" {
			t.Errorf("unexpected var dob: %v", request.Variables["dob"])
		}

		return expectedResponse, nil
	})

	resp, err := prxy(context.Background(), &Request{
		Params: map[string]string{
			"Foo": "foo",
			"Bar": "bar",
		},
		// the load balancer builds the URL from the query strings
		URL:     &url.URL{Scheme: "http", Host: "backend.example.com", Path: "/graphql", RawQuery: "trace=1"},
		Query:   url.Values{"trace": {"1"}},
		Body:    io.NopCloser(strings.NewReader("")),
		Headers: map[string][]string{},
	})

	if err != nil {
		t.Error(err)
		return
	}

	if !reflect.DeepEqual(resp, expectedResponse) {
		t.Errorf("unexpected response: %v", resp)
	}
}

// TestNewGraphQLMiddleware_sharedRequestMaps checks that the middleware does
// not write into the headers and query strings maps of the incoming request,
// which a parallel endpoint shares between its backends. It runs the middleware
// concurrently over many requests that share the same maps, like the backends
// of a parallel merge do, and verifies the shared maps are left untouched.
func TestNewGraphQLMiddleware_sharedRequestMaps(t *testing.T) {
	for _, method := range []string{"GET", "POST"} {
		t.Run(method, func(t *testing.T) {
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
			prxy := mw(func(_ context.Context, req *Request) (*Response, error) {
				// read the maps so a concurrent write would be caught by -race
				for range req.Headers {
				}
				for range req.Query {
				}
				return &Response{}, nil
			})

			// the maps a parallel endpoint shares between its backends
			sharedHeaders := map[string][]string{"Accept": {"application/json"}}
			sharedQuery := url.Values{"trace": {"1"}}

			var wg sync.WaitGroup
			for i := 0; i < 50; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					// each backend works on its own Request struct sharing the
					// maps, as proxy.Request.Clone leaves them
					req := &Request{
						Params:  map[string]string{"Id": strconv.Itoa(i)},
						Headers: sharedHeaders,
						Query:   sharedQuery,
					}
					if _, err := prxy(context.Background(), req); err != nil {
						t.Error(err)
					}
				}(i)
			}
			wg.Wait()

			if want := map[string][]string{"Accept": {"application/json"}}; !reflect.DeepEqual(sharedHeaders, want) {
				t.Errorf("the shared headers map was modified: have %v, want %v", sharedHeaders, want)
			}
			if want := (url.Values{"trace": {"1"}}); !reflect.DeepEqual(sharedQuery, want) {
				t.Errorf("the shared query strings map was modified: have %v, want %v", sharedQuery, want)
			}
		})
	}
}

// TestNewGraphQLMiddleware_queryThroughStack checks that the backends of a GET
// operation receive it in their URL, going through the whole proxy stack.
func TestNewGraphQLMiddleware_queryThroughStack(t *testing.T) {
	for _, backends := range []int{1, 2} {
		t.Run(strconv.Itoa(backends), func(t *testing.T) {
			received := make(chan url.Values, backends)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received <- r.URL.Query()
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"data":{}}`))
			}))
			defer ts.Close()

			cfg := &config.EndpointConfig{
				Endpoint:    "/user/{id}",
				Method:      "GET",
				Timeout:     time.Second,
				QueryString: []string{"trace"},
			}
			for i := 0; i < backends; i++ {
				cfg.Backend = append(cfg.Backend, &config.Backend{
					URLPattern: "/graphql",
					Host:       []string{ts.URL},
					Method:     "GET",
					Group:      "user" + strconv.Itoa(i),
					Decoder:    encoding.JSONDecoder,
					ExtraConfig: config.ExtraConfig{
						graphql.Namespace: map[string]interface{}{
							"type":      "query",
							"method":    "get",
							"query":     "query getUser($id: ID!) { user(id: $id) { id } }",
							"variables": map[string]interface{}{"id": "{id}"},
						},
					},
				})
			}
			prxy, err := DefaultFactory(logging.NoOp).New(cfg)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := prxy(context.Background(), &Request{
				Method:  "GET",
				Params:  map[string]string{"Id": "42"},
				Headers: map[string][]string{},
				Query:   url.Values{"trace": {"1"}},
			}); err != nil {
				t.Fatal(err)
			}

			for i := 0; i < backends; i++ {
				q := <-received
				if have, want := q.Get("query"), "query getUser($id: ID!) { user(id: $id) { id } }"; have != want {
					t.Errorf("backend #%d: unexpected query: have %q, want %q", i, have, want)
				}
				if have, want := q.Get("variables"), `{"id":"42"}`; have != want {
					t.Errorf("backend #%d: unexpected variables: have %q, want %q", i, have, want)
				}
				if have := q.Get("trace"); have != "1" {
					t.Errorf("backend #%d: unexpected trace: have %q, want %q", i, have, "1")
				}
			}
		})
	}
}

// TestNewGraphQLMiddleware_clientOperationThroughStack checks that the backends
// of a GET operation get the configured operation instead of the one the client
// sends, and the rest of the URL query as it was.
func TestNewGraphQLMiddleware_clientOperationThroughStack(t *testing.T) {
	const query = "query getUser($id: ID!) { user(id: $id) { id } }"
	for _, tc := range []struct {
		name      string
		variables map[string]interface{}
		want      url.Values
	}{
		{
			name:      "with variables",
			variables: map[string]interface{}{"id": "{id}"},
			want:      url.Values{"query": {query}, "variables": {`{"id":"42"}`}},
		},
		{
			name: "without variables",
			want: url.Values{"query": {query}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan string, 1)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received <- r.URL.RawQuery
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"data":{}}`))
			}))
			defer ts.Close()

			extra := map[string]interface{}{
				"type":   "query",
				"method": "get",
				"query":  query,
			}
			if tc.variables != nil {
				extra["variables"] = tc.variables
			}
			cfg := &config.EndpointConfig{
				Endpoint:    "/user/{id}",
				Method:      "GET",
				Timeout:     time.Second,
				QueryString: []string{"query", "operationName", "variables", "trace"},
				Backend: []*config.Backend{{
					URLPattern:  "/graphql?z=1&flag&s=a%20b",
					Host:        []string{ts.URL},
					Method:      "GET",
					Decoder:     encoding.JSONDecoder,
					ExtraConfig: config.ExtraConfig{graphql.Namespace: extra},
				}},
			}
			prxy, err := DefaultFactory(logging.NoOp).New(cfg)
			if err != nil {
				t.Fatal(err)
			}

			if _, err := prxy(context.Background(), &Request{
				Method:  "GET",
				Params:  map[string]string{"Id": "42"},
				Headers: map[string][]string{},
				Query: url.Values{
					"query":         {"{ users { id } }"},
					"operationName": {"other"},
					"variables":     {`{"id":"1"}`},
					"trace":         {"1"},
				},
			}); err != nil {
				t.Fatal(err)
			}

			if have, want := <-received, "z=1&flag&s=a%20b&trace=1&"+tc.want.Encode(); have != want {
				t.Errorf("unexpected backend query: have %q, want %q", have, want)
			}
		})
	}
}

// TestNewGraphQLMiddleware_clientOperationQueryStrings checks that the query
// strings keep the operation the client sends, followed by the configured one,
// for the components that read them.
func TestNewGraphQLMiddleware_clientOperationQueryStrings(t *testing.T) {
	const query = "{ me { id } }"
	mw := NewGraphQLMiddleware(logging.NoOp, &config.Backend{
		ExtraConfig: config.ExtraConfig{
			graphql.Namespace: map[string]interface{}{
				"method": "get",
				"type":   "query",
				"query":  query,
			},
		},
	})

	prxy := mw(func(_ context.Context, req *Request) (*Response, error) {
		want := url.Values{
			"query":         {"{ users { id } }", query},
			"operationName": {"other"},
			"trace":         {"1"},
		}
		if !reflect.DeepEqual(req.Query, want) {
			t.Errorf("unexpected query strings: have %v, want %v", req.Query, want)
		}
		if have, want := req.URL.RawQuery, "trace=1&query=%7B+me+%7B+id+%7D+%7D"; have != want {
			t.Errorf("unexpected URL query: have %q, want %q", have, want)
		}
		return &Response{}, nil
	})

	if _, err := prxy(context.Background(), &Request{
		URL: &url.URL{
			Scheme:   "http",
			Host:     "backend.example.com",
			Path:     "/graphql",
			RawQuery: "operationName=other&query=%7B+users+%7B+id+%7D+%7D&trace=1",
		},
		Query: url.Values{
			"query":         {"{ users { id } }"},
			"operationName": {"other"},
			"trace":         {"1"},
		},
		Body:    io.NopCloser(strings.NewReader("")),
		Headers: map[string][]string{},
	}); err != nil {
		t.Fatal(err)
	}
}
