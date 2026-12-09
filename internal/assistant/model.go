// Package assistant proposes evaluation queries from the documents Atlas has indexed. The proposals are
// candidates: a person approves them before they are used to measure relevance.
package assistant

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

// Model completes a chat: a system and a user message go in, the model's text comes out.
type Model interface {
	Complete(ctx context.Context, system, user string) (string, error)
}

// OpenAI calls any service that implements the OpenAI chat completions format: OpenRouter, OpenAI and
// other providers. The provider is chosen by the base URL (for example https://openrouter.ai/api/v1).
// The API key is only sent in the Authorization header and is never part of an error message.
type OpenAI struct {
	baseURL string
	apiKey  string
	model   string
	http    *http.Client
}

// NewOpenAI creates a client. baseURL is the provider's base URL, without /chat/completions.
func NewOpenAI(baseURL, apiKey, model string) *OpenAI {
	return &OpenAI{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		http:    &http.Client{Timeout: 4 * time.Minute},
	}
}

// HTTPError is a non-2xx response from the provider. Message is the start of its body.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("the model provider responded %d: %s", e.Status, e.Message)
}

// Complete sends the two messages and returns the text of the first choice.
func (c *OpenAI) Complete(ctx context.Context, system, user string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"model": c.model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("connecting to the model provider: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode/100 != 2 {
		msg := string(data)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return "", &HTTPError{Status: resp.StatusCode, Message: msg}
	}

	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", fmt.Errorf("the provider returned invalid JSON: %w", err)
	}
	if out.Error != nil {
		return "", fmt.Errorf("the model provider reported an error: %s", out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", errors.New("the model provider returned no choices")
	}
	return out.Choices[0].Message.Content, nil
}

// Stored is a candidate query as the database holds it, with its review status.
type Stored struct {
	Candidate
	Status string // candidate, approved or rejected
	// Evaluated is true once a person closed the query: every result it returned has a grade.
	Evaluated bool
}
