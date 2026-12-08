package embedding

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// servidorOpenAI imita POST /v1/embeddings: exige la clave y devuelve un vector de dims dimensiones por texto.
func servidorOpenAI(t *testing.T, clave string, dims int, peticiones *int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		*peticiones++
		if r.Header.Get("Authorization") != "Bearer "+clave {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"API key incorrecta"}}`))
			return
		}
		var in request
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Errorf("cuerpo inválido: %v", err)
		}
		type item struct {
			Object    string    `json:"object"`
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, 0, len(in.Input))
		for i, text := range in.Input {
			v := make([]float32, dims)
			v[0] = float32(len(text))
			data = append(data, item{Object: "embedding", Index: i, Embedding: v})
		}
		// Se devuelven en orden inverso para comprobar que el cliente ordena por índice.
		for i, j := 0, len(data)-1; i < j; i, j = i+1, j-1 {
			data[i], data[j] = data[j], data[i]
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data, "model": in.Model})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestOpenAIEnviaClaveYOrdenaVectores(t *testing.T) {
	var n int
	srv := servidorOpenAI(t, "clave", 4, &n)
	p, err := NewOpenAI(Config{BaseURL: srv.URL + "/v1/", APIKey: "clave", Model: "bge", Dimensions: 4})
	if err != nil {
		t.Fatal(err)
	}
	vs, err := p.Embed(context.Background(), []string{"uno", "dos tres"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || vs[0][0] != 3 || vs[1][0] != 8 {
		t.Errorf("vectores en orden incorrecto: %v", vs)
	}
	if p.Model() != "bge" || p.Dimensions() != 4 {
		t.Errorf("metadatos: %s %d", p.Model(), p.Dimensions())
	}
}

func TestOpenAIPartePorLotes(t *testing.T) {
	var n int
	srv := servidorOpenAI(t, "clave", 2, &n)
	p, _ := NewOpenAI(Config{BaseURL: srv.URL + "/v1", APIKey: "clave", Model: "m", Dimensions: 2})
	textos := make([]string, 150)
	for i := range textos {
		textos[i] = fmt.Sprint(i)
	}
	vs, err := p.Embed(context.Background(), textos)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 150 || n != 3 {
		t.Errorf("vectores=%d peticiones=%d; quiero 150 y 3", len(vs), n)
	}
}

func TestOpenAIErroresDelServicio(t *testing.T) {
	var n int
	srv := servidorOpenAI(t, "clave", 2, &n)
	mala, _ := NewOpenAI(Config{BaseURL: srv.URL + "/v1", APIKey: "otra", Model: "m", Dimensions: 2})
	if _, err := mala.Embed(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "API key incorrecta") {
		t.Errorf("error de clave: %v", err)
	}

	// Dimensión distinta a la configurada: se rechaza, no se mezclan vectores.
	dimsMal, _ := NewOpenAI(Config{BaseURL: srv.URL + "/v1", APIKey: "clave", Model: "m", Dimensions: 8})
	if _, err := dimsMal.Embed(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "dimensiones") {
		t.Errorf("error de dimensión: %v", err)
	}
}

func TestOpenAIRechazaOtroModelo(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"object":"list","model":"otro","data":[{"index":0,"embedding":[1,2]}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p, _ := NewOpenAI(Config{BaseURL: srv.URL + "/v1", APIKey: "k", Model: "bge", Dimensions: 2})
	if _, err := p.Embed(context.Background(), []string{"x"}); err == nil || !strings.Contains(err.Error(), "otro") {
		t.Errorf("debe rechazar un vector de otro modelo: %v", err)
	}
}

func TestNewOpenAIValida(t *testing.T) {
	casos := []Config{
		{APIKey: "k", Model: "m", Dimensions: 2},
		{BaseURL: "http://x", Model: "m", Dimensions: 2},
		{BaseURL: "http://x", APIKey: "k", Dimensions: 2},
		{BaseURL: "http://x", APIKey: "k", Model: "m"},
	}
	for _, c := range casos {
		if _, err := NewOpenAI(c); err == nil {
			t.Errorf("debe fallar: %+v", c)
		}
	}
	if _, err := NewOpenAI(Config{BaseURL: "http://x", APIKey: "k", Model: "m", Dimensions: 2, Timeout: time.Second}); err != nil {
		t.Error(err)
	}
}

// Prueba de integración contra un servidor real (atlas-embeddings). Solo corre si se define
// ATLAS_EMBEDDINGS_TEST_URL, ATLAS_EMBEDDINGS_TEST_KEY y ATLAS_EMBEDDINGS_TEST_MODEL.
func TestOpenAIServidorReal(t *testing.T) {
	url := os.Getenv("ATLAS_EMBEDDINGS_TEST_URL")
	if url == "" {
		t.Skip("sin ATLAS_EMBEDDINGS_TEST_URL")
	}
	p, err := NewOpenAI(Config{
		BaseURL:    url,
		APIKey:     os.Getenv("ATLAS_EMBEDDINGS_TEST_KEY"),
		Model:      os.Getenv("ATLAS_EMBEDDINGS_TEST_MODEL"),
		Dimensions: 768,
	})
	if err != nil {
		t.Fatal(err)
	}
	vs, err := p.Embed(context.Background(), []string{"La caché del navegador", "Cómo cocinar pasta"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 || len(vs[0]) != 768 {
		t.Fatalf("vectores: %d, dimensiones %d", len(vs), len(vs[0]))
	}
	var norma float64
	for _, x := range vs[0] {
		norma += float64(x) * float64(x)
	}
	if norma < 0.99 || norma > 1.01 {
		t.Errorf("el servidor debe devolver vectores normalizados; norma² = %f", norma)
	}
}
