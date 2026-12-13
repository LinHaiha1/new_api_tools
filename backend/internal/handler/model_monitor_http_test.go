package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/new-api-tools/backend/internal/auth"
	"github.com/new-api-tools/backend/internal/service"
)

func TestMonitorHTTPPrivacy(t *testing.T) {
	t.Setenv("MODEL_MONITOR_BASE_URL", "http://new-api:3000/v1")
	t.Setenv("MODEL_MONITOR_API_KEY", "")
	r := gin.New()
	api := r.Group("/api")
	api.Use(auth.AuthMiddleware())
	RegisterMonitorRoutes(r, api, service.NewModelMonitor(t.TempDir()))
	const path = "/api/model-monitor/config"
	request := func(router http.Handler, method, url, body string, want int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: status %d, want %d", method, url, rec.Code, want)
		}
		return rec.Body.String()
	}
	request(r, "GET", path, "", 401)
	request(r, "PUT", path, "{}", 401)

	// 在独立路由上验证管理接口写入后不回传密钥，且公开接口不包含内部配置。
	admin := gin.New()
	RegisterMonitorRoutes(admin, admin.Group("/api"), service.NewModelMonitor(t.TempDir()))
	const body = `{"name":"demo","group":"internal","model":"example","enabled":false,"probe_enabled":false,"interval_minutes":15,"base_url":"http://new-api:3000/v1","api_key":"sk-example-test-private-1234","question":"test-question","answer":"test-answer"}`
	for _, result := range []string{
		request(admin, "PUT", path, body, 200),
		request(admin, "GET", path, "", 200),
	} {
		var res struct {
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal([]byte(result), &res) != nil || strings.Contains(result, "example-test-private") {
			t.Fatal("invalid or unmasked configuration response")
		}
		mask, _ := res.Data["key_mask"].(string)
		if !strings.Contains(mask, "*") || !strings.HasSuffix(mask, "1234") {
			t.Fatal("expected a masked key")
		}
	}
	public := request(admin, "GET", "/api/public/model-monitor", "", 200)
	for _, private := range []string{"test-answer", "test-question", "sk-", "internal", "new-api:3000", "key_mask"} {
		if strings.Contains(public, private) {
			t.Fatal("unexpected configuration in public response")
		}
	}
}
