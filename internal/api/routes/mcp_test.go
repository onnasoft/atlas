package routes_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/routes"
)

const toolsListBody = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

// mcpRequest sends a JSON-RPC message to /mcp with the given token (empty: no header).
func mcpRequest(r *gin.Engine, cuerpo, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(cuerpo))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestMCPRequiereTokenYResponde(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: &fakeSearch{}, MCPToken: "token-agente-123"})

	unauth := mcpRequest(r, toolsListBody, "")
	if unauth.Code != http.StatusUnauthorized || !strings.Contains(unauth.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("no token: %d", unauth.Code)
	}
	if bad := mcpRequest(r, toolsListBody, "other"); bad.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", bad.Code)
	}
	good := mcpRequest(r, toolsListBody, "token-agente-123")
	if good.Code != http.StatusOK || !strings.Contains(good.Body.String(), `"search_documents"`) {
		t.Errorf("with token: %d %s", good.Code, good.Body.String())
	}
}

func TestMCPNoExisteSinTokenConfigurado(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: &fakeSearch{}})
	if rec := mcpRequest(r, toolsListBody, "cualquiera"); rec.Code != http.StatusNotFound {
		t.Errorf("without a configured token the endpoint must not exist: %d", rec.Code)
	}
}
