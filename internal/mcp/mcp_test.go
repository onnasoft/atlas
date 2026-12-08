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

// fakeSearcher records the last query and answers with a fixed page or an error.
type fakeSearcher struct {
	ultima  search.Query
	hibrida bool
	err     error
}

func (b *fakeSearcher) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	b.ultima, b.hibrida = q, false
	if b.err != nil {
		return search.Page{}, b.err
	}
	return search.Page{Hits: []search.Hit{{
		DocumentID: "d1", URL: "https://a.org/guia", Title: "Guide", Heading: "Intro", Language: "es",
		Snippet: "the <mark>cache</mark> of the browser",
	}}, Total: 1}, nil
}

func (b *fakeSearcher) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	page, err := b.LexicalSearch(ctx, q)
	b.hibrida = true
	return page, err
}

// rpc sends a JSON-RPC message to the server and returns the HTTP code and the decoded body.
func rpc(t *testing.T, s *Server, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("non-JSON response: %s", rec.Body.String())
		}
	}
	return rec.Code, out
}

func TestInitializeAnunciaHerramientas(t *testing.T) {
	s := &Server{Searcher: &fakeSearcher{}}
	code, out := rpc(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`)
	res := out["result"].(map[string]any)
	if code != http.StatusOK || res["protocolVersion"] != "2024-11-05" {
		t.Fatalf("initialize: %d %v", code, out)
	}
	if _, ok := res["capabilities"].(map[string]any)["tools"]; !ok {
		t.Errorf("must announce the tools capability: %v", res)
	}
	// An unknown version receives ours.
	_, out = rpc(t, s, `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`)
	if out["result"].(map[string]any)["protocolVersion"] != ProtocolVersion {
		t.Errorf("unknown version: %v", out)
	}
}

func TestNotificacionNoTieneRespuesta(t *testing.T) {
	code, out := rpc(t, &Server{Searcher: &fakeSearcher{}}, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != http.StatusAccepted || out != nil {
		t.Errorf("notification: %d %v", code, out)
	}
}

func TestToolsListDescribeSearch(t *testing.T) {
	_, out := rpc(t, &Server{Searcher: &fakeSearcher{}}, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	herramientas := out["result"].(map[string]any)["tools"].([]any)
	if len(herramientas) != 1 || herramientas[0].(map[string]any)["name"] != toolSearch {
		t.Errorf("tools/list = %v", out)
	}
}

func TestToolsCallBusquedaLexicaFormateaResultados(t *testing.T) {
	b := &fakeSearcher{}
	s := &Server{Searcher: b}
	_, out := rpc(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"search_documents","arguments":{"query":"cache","limit":3,"language":"es-MX"}}}`)
	res := out["result"].(map[string]any)
	texto := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if res["isError"] != false || b.ultima.Text != "cache" || b.ultima.Limit != 3 || b.ultima.Language != "es" || b.hibrida {
		t.Fatalf("consulta: %+v hibrida=%v res=%v", b.ultima, b.hibrida, res)
	}
	for _, want := range []string{"URL: https://a.org/guia", "Section: Intro", "Language: es", "the cache of the browser"} {
		if !strings.Contains(texto, want) {
			t.Errorf("missing %q in the text: %s", want, texto)
		}
	}
	if strings.Contains(texto, "<mark>") {
		t.Error("the text for the agent must not contain HTML markup")
	}
}

func TestToolsCallHibridaYValidacion(t *testing.T) {
	b := &fakeSearcher{}
	s := &Server{Searcher: b}
	rpc(t, s, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"search_documents","arguments":{"query":"x","mode":"hybrid"}}}`)
	if !b.hibrida {
		t.Error("mode=hybrid must use hybrid search")
	}

	casos := map[string]string{
		"no query":         `{"query":"  "}`,
		"limit fuera":      `{"query":"x","limit":99}`,
		"invalid mode":     `{"query":"x","mode":"magic"}`,
		"invalid language": `{"query":"x","language":"!!"}`,
	}
	for nombre, args := range casos {
		_, out := rpc(t, s, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"search_documents","arguments":`+args+`}}`)
		res := out["result"].(map[string]any)
		if res["isError"] != true {
			t.Errorf("%s: must return isError: %v", nombre, out)
		}
	}
}

func TestToolsCallFalloDelAlmacenamientoEsErrorDeHerramienta(t *testing.T) {
	s := &Server{Searcher: &fakeSearcher{err: errors.New("down")}}
	_, out := rpc(t, s, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"search_documents","arguments":{"query":"x"}}}`)
	res := out["result"].(map[string]any)
	if res["isError"] != true || !strings.Contains(res["content"].([]any)[0].(map[string]any)["text"].(string), "storage service") {
		t.Errorf("storage failure: %v", out)
	}
}

func TestErroresDeProtocolo(t *testing.T) {
	s := &Server{Searcher: &fakeSearcher{}}
	casos := []struct {
		nombre, cuerpo string
		codigo         int
	}{
		{"JSON roto", `{"jsonrpc":`, errParse},
		{"no jsonrpc 2.0", `{"id":1,"method":"ping"}`, errInvalidReq},
		{"unknown method", `{"jsonrpc":"2.0","id":1,"method":"nope"}`, errMethodMissing},
		{"unknown tool", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"other"}}`, errInvalidParams},
	}
	for _, c := range casos {
		_, out := rpc(t, s, c.cuerpo)
		err, _ := out["error"].(map[string]any)
		if err == nil || int(err["code"].(float64)) != c.codigo {
			t.Errorf("%s: %v (want code %d)", c.nombre, out, c.codigo)
		}
	}
}

func TestSoloPOST(t *testing.T) {
	rec := httptest.NewRecorder()
	(&Server{Searcher: &fakeSearcher{}}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}
