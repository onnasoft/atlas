// Package embedding calcula los vectores de los textos. Atlas es dueño del modelo: los vectores de
// todos los documentos y de todas las consultas los produce el mismo Provider, así que son comparables.
// El almacenamiento solo guarda y busca vectores; nunca genera ninguno.
package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Provider calcula vectores de embedding con un modelo fijo.
type Provider interface {
	// Model es el nombre del modelo que produce los vectores. Se guarda junto a cada vector.
	Model() string
	// Dimensions es el tamaño de cada vector.
	Dimensions() int
	// Embed devuelve un vector por texto, en el mismo orden.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// maxBatch textos por petición. El servidor acepta más, pero lotes pequeños limitan el tamaño de cada cuerpo.
const maxBatch = 64

// OpenAI habla con cualquier servicio que implemente POST /v1/embeddings de la API de OpenAI:
// la de OpenAI misma o un servidor propio (atlas-embeddings) con la URL base cambiada.
type OpenAI struct {
	baseURL string
	apiKey  string
	model   string
	dims    int
	http    *http.Client
}

// Config configura el cliente de OpenAI.
type Config struct {
	BaseURL    string // por ejemplo http://127.0.0.1:8081/v1
	APIKey     string
	Model      string
	Dimensions int
	Timeout    time.Duration
}

// Validate comprueba que la configuración esté completa.
func (cfg Config) Validate() error {
	switch {
	case strings.TrimSpace(cfg.BaseURL) == "":
		return errors.New("embeddings: falta base_url")
	case cfg.APIKey == "":
		return errors.New("embeddings: falta api_key")
	case cfg.Model == "":
		return errors.New("embeddings: falta model")
	case cfg.Dimensions < 1:
		return errors.New("embeddings: dimensions debe ser al menos 1")
	}
	return nil
}

// NewOpenAI valida la configuración y crea el cliente.
func NewOpenAI(cfg Config) (*OpenAI, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &OpenAI{
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		apiKey:  cfg.APIKey,
		model:   cfg.Model,
		dims:    cfg.Dimensions,
		http:    &http.Client{Timeout: timeout},
	}, nil
}

func (o *OpenAI) Model() string   { return o.model }
func (o *OpenAI) Dimensions() int { return o.dims }

// Embed envía los textos en lotes. Un vector con otra dimensión o una respuesta de otro modelo es un error.
func (o *OpenAI) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += maxBatch {
		end := min(start+maxBatch, len(texts))
		vectors, err := o.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, vectors...)
	}
	return out, nil
}

type request struct {
	Model          string   `json:"model"`
	Input          []string `json:"input"`
	EncodingFormat string   `json:"encoding_format"`
}

type response struct {
	Object string `json:"object"`
	Model  string `json:"model"`
	Data   []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
}

func (o *OpenAI) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	data, err := json.Marshal(request{Model: o.model, Input: texts, EncodingFormat: "float"})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/embeddings", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.apiKey)

	resp, err := o.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embeddings: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("embeddings: leyendo respuesta: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, apiError(resp.StatusCode, body)
	}

	var out response
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("embeddings: respuesta inválida: %w", err)
	}
	if out.Model != "" && out.Model != o.model {
		return nil, fmt.Errorf("embeddings: el servicio respondió con el modelo %q, se pidió %q", out.Model, o.model)
	}
	if len(out.Data) != len(texts) {
		return nil, fmt.Errorf("embeddings: %d vectores para %d textos", len(out.Data), len(texts))
	}

	vectors := make([][]float32, len(texts))
	for _, d := range out.Data {
		if d.Index < 0 || d.Index >= len(texts) || vectors[d.Index] != nil {
			return nil, fmt.Errorf("embeddings: índice %d inválido o repetido", d.Index)
		}
		if len(d.Embedding) != o.dims {
			return nil, fmt.Errorf("embeddings: vector de %d dimensiones, se configuró %d", len(d.Embedding), o.dims)
		}
		vectors[d.Index] = d.Embedding
	}
	return vectors, nil
}

func apiError(status int, body []byte) error {
	var payload struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &payload)
	msg := payload.Error.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	return fmt.Errorf("embeddings: HTTP %d: %s", status, msg)
}
