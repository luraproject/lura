// SPDX-License-Identifier: Apache-2.0

package gin

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/luraproject/lura/v3/config"
)

func BenchmarkNewEngine(b *testing.B) {
	engine := NewEngine(config.ServiceConfig{}, EngineOptions{Writer: io.Discard})
	engine.GET("/ok", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	req := httptest.NewRequest(http.MethodGet, "/ok", http.NoBody)

	b.ReportAllocs()
	for b.Loop() {
		engine.ServeHTTP(httptest.NewRecorder(), req)
	}
}
