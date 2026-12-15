// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/luraproject/lura/v3/config"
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
		request := graphql.GraphQLRequest{
			Query:         req.Query.Get("query"),
			OperationName: req.Query.Get("operationName"),
			Variables:     map[string]interface{}{},
		}
		json.Unmarshal([]byte(req.Query.Get("variables")), &request.Variables)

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

			if !reflect.DeepEqual(sharedHeaders, map[string][]string{"Accept": {"application/json"}}) {
				t.Errorf("the shared headers map was modified: %v", sharedHeaders)
			}
			if !reflect.DeepEqual(sharedQuery, url.Values{"trace": {"1"}}) {
				t.Errorf("the shared query strings map was modified: %v", sharedQuery)
			}
		})
	}
}
