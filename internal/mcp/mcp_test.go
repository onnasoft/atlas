package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/search"
)

// buscadorFalso registra la última consulta y responde con una página fija o un error.
type buscadorFalso struct {
	ultima  search.Query
	hibrida bool
	err     error
}

func (b *buscadorFalso) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	b.ultima, b.hibrida = q, false
	if b.err != nil {
		return search.Page{}, b.err
	}
	return search.Page{Hits: []search.Hit{{
		DocumentID: "d1", URL: "https://a.org/guia", Title: "Guía", Heading: "Intro", Language: "es",
		Snippet: "la <mark>caché</mark> del navegador",
	}}, Total: 1}, nil
}

func (b *buscadorFalso) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	page, err := b.LexicalSearch(ctx, q)
	b.hibrida = true
	return page, err
}

// rpc envía un mensaje JSON-RPC al servidor y devuelve el código HTTP y el cuerpo decodificado.
func rpc(t *testing.T, s *Server, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("respuesta no JSON: %s", rec.Body.String())
		}
	}
	return rec.Code, out
}

func TestInitializeAnunciaHerramientas(t *testing.T) {
	s := &Server{Searcher: &buscadorFalso{}}
	code, out := rpc(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`)
	res := out["result"].(map[string]any)
	if code != http.StatusOK || res["protocolVersion"] != "2024-11-05" {
		t.Fatalf("initialize: %d %v", code, out)
	}
	if _, ok := res["capabilities"].(map[string]any)["tools"]; !ok {
		t.Errorf("debe anunciar la capacidad tools: %v", res)
	}
	// Una versión desconocida recibe la nuestra.
	_, out = rpc(t, s, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if out["result"].(map[string]any)["protocolVersion"] != ProtocolVersion {
		t.Errorf("versión desconocida: %v", out)
	}
}

func TestNotificacionNoTieneRespuesta(t *testing.T) {
	code, out := rpc(t, &Server{Searcher: &buscadorFalso{}}, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != http.StatusAccepted || out != nil {
		t.Errorf("notificación: %d %v", code, out)
	}
}

func TestToolsListDescribeSearch(t *testing.T) {
	_, out := rpc(t, &Server{Searcher: &buscadorFalso{}}, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	herramientas := out["result"].(map[string]any)["tools"].([]any)
	if len(herramientas) != 1 || herramientas[0].(map[string]any)["name"] != toolSearch {
		t.Errorf("tools/list = %v", out)
	}
}

func TestToolsCallBusquedaLexicaFormateaResultados(t *testing.T) {
	b := &buscadorFalso{}
	s := &Server{Searcher: b}
	_, out := rpc(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_documents","arguments":{"query":"caché","limit":3,"language":"es-MX"}}}`)
	res := out["result"].(map[string]any)
	texto := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if res["isError"] != false || b.ultima.Text != "caché" || b.ultima.Limit != 3 || b.ultima.Language != "es" || b.hibrida {
		t.Fatalf("consulta: %+v hibrida=%v res=%v", b.ultima, b.hibrida, res)
	}
	for _, want := range []string{"URL: https://a.org/guia", "Section: Intro", "Language: es", "la caché del navegador"} {
		if !strings.Contains(texto, want) {
			t.Errorf("falta %q en el texto: %s", want, texto)
		}
	}
	if strings.Contains(texto, "<mark>") {
		t.Error("el texto para el agente no debe llevar marcas HTML")
	}
}

func TestToolsCallHibridaYValidacion(t *testing.T) {
	b := &buscadorFalso{}
	s := &Server{Searcher: b}
	rpc(t, s, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"search_documents","arguments":{"query":"x","mode":"hybrid"}}}`)
	if !b.hibrida {
		t.Error("mode=hybrid debe usar la búsqueda híbrida")
	}

	casos := map[string]string{
		"sin query":       `{"query":"  "}`,
		"limit fuera":     `{"query":"x","limit":99}`,
		"modo inválido":   `{"query":"x","mode":"magia"}`,
		"idioma inválido": `{"query":"x","language":"!!"}`,
	}
	for nombre, args := range casos {
		_, out := rpc(t, s, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"search_documents","arguments":`+args+`}}`)
		res := out["result"].(map[string]any)
		if res["isError"] != true {
			t.Errorf("%s: debe devolver isError: %v", nombre, out)
		}
	}
}

func TestToolsCallFalloDelAlmacenamientoEsErrorDeHerramienta(t *testing.T) {
	s := &Server{Searcher: &buscadorFalso{err: errors.New("caído")}}
	_, out := rpc(t, s, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"search_documents","arguments":{"query":"x"}}}`)
	res := out["result"].(map[string]any)
	if res["isError"] != true || !strings.Contains(res["content"].([]any)[0].(map[string]any)["text"].(string), "storage service") {
		t.Errorf("fallo del almacenamiento: %v", out)
	}
}

func TestErroresDeProtocolo(t *testing.T) {
	s := &Server{Searcher: &buscadorFalso{}}
	casos := []struct {
		nombre, cuerpo string
		codigo         int
	}{
		{"JSON roto", `{"jsonrpc":`, errParse},
		{"sin jsonrpc 2.0", `{"id":1,"method":"ping"}`, errInvalidReq},
		{"método inexistente", `{"jsonrpc":"2.0","id":1,"method":"nope"}`, errMethodMissing},
		{"herramienta desconocida", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"otra"}}`, errInvalidParams},
	}
	for _, c := range casos {
		_, out := rpc(t, s, c.cuerpo)
		err, _ := out["error"].(map[string]any)
		if err == nil || int(err["code"].(float64)) != c.codigo {
			t.Errorf("%s: %v (quiero código %d)", c.nombre, out, c.codigo)
		}
	}
}

func TestSoloPOST(t *testing.T) {
	rec := httptest.NewRecorder()
	(&Server{Searcher: &buscadorFalso{}}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}
