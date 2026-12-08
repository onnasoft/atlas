package routes_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/routes"
)

const cuerpoToolsList = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

// peticionMCP envía un mensaje JSON-RPC a /mcp con el token dado (vacío: sin cabecera).
func peticionMCP(r *gin.Engine, cuerpo, token string) *httptest.ResponseRecorder {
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
	r := appConRastreador(t, routes.Deps{Search: &fakeBusqueda{}, MCPToken: "token-agente-123"})

	sin := peticionMCP(r, cuerpoToolsList, "")
	if sin.Code != http.StatusUnauthorized || !strings.Contains(sin.Header().Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("sin token: %d", sin.Code)
	}
	if mal := peticionMCP(r, cuerpoToolsList, "otro"); mal.Code != http.StatusUnauthorized {
		t.Errorf("token incorrecto: %d", mal.Code)
	}
	bien := peticionMCP(r, cuerpoToolsList, "token-agente-123")
	if bien.Code != http.StatusOK || !strings.Contains(bien.Body.String(), `"search_documents"`) {
		t.Errorf("con token: %d %s", bien.Code, bien.Body.String())
	}
}

func TestMCPNoExisteSinTokenConfigurado(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Search: &fakeBusqueda{}})
	if rec := peticionMCP(r, cuerpoToolsList, "cualquiera"); rec.Code != http.StatusNotFound {
		t.Errorf("sin token configurado el endpoint no debe existir: %d", rec.Code)
	}
}
