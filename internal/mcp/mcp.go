// Package mcp exposes Atlas's search to AI agents over the MCP (Model Context Protocol),
// in its HTTP variant: each request is one JSON-RPC 2.0 message sent by POST.
//
// Herramientas:
//   - search_documents: searches the text of the indexed pages (lexical or hybrid), with a language filter.
package mcp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/search"
)

// ProtocolVersion is the protocol version the server announces. If the client asks for a version
// we do not know, we answer with this one.
const ProtocolVersion = "2025-06-18"

var supportedVersions = map[string]bool{"2025-06-18": true, "2025-03-26": true, "2024-11-05": true}

const (
	toolSearch       = "search_documents"
	maxQueryLength   = 500
	defaultLimit     = 5
	maxLimit         = 20
	maxBodyBytes     = 64 << 10
	errParse         = -32700
	errInvalidReq    = -32600
	errMethodMissing = -32601
	errInvalidParams = -32602
)

// Searcher is what the tool needs from the storage. *storage.Client fulfills it.
type Searcher interface {
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
	HybridSearch(ctx context.Context, q search.Query) (search.Page, error)
}

// Server atiende mensajes MCP.
type Server struct {
	Searcher Searcher
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ServeHTTP handles a JSON-RPC message. Notifications (without id) get a 202 with no body.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil || len(body) > maxBodyBytes {
		writeJSON(w, http.StatusBadRequest, response{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: errInvalidReq, Message: "request too large or unreadable"}})
		return
	}
	var req request
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, response{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: errParse, Message: "parse error"}})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeJSON(w, http.StatusBadRequest, response{JSONRPC: "2.0", ID: idOrNull(req.ID),
			Error: &rpcError{Code: errInvalidReq, Message: "invalid JSON-RPC request"}})
		return
	}
	if req.ID == nil { // notification: no response
		w.WriteHeader(http.StatusAccepted)
		return
	}

	result, rpcErr := s.dispatch(r.Context(), req)
	resp := response{JSONRPC: "2.0", ID: req.ID}
	if rpcErr != nil {
		resp.Error = rpcErr
	} else {
		resp.Result = result
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) dispatch(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return initialize(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": []any{searchTool()}}, nil
	case "tools/call":
		return s.callTool(ctx, req.Params)
	default:
		return nil, &rpcError{Code: errMethodMissing, Message: "method not found: " + req.Method}
	}
}

func initialize(params json.RawMessage) map[string]any {
	version := ProtocolVersion
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &p) == nil && supportedVersions[p.ProtocolVersion] {
		version = p.ProtocolVersion
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo":      map[string]any{"name": "atlas", "version": "0.1.0"},
		"instructions": "Search the pages Atlas has downloaded. Use search_documents with the user's " +
			"query; the result includes the title, URL, section and a snippet to cite the source.",
	}
}

func searchTool() map[string]any {
	return map[string]any{
		"name":        toolSearch,
		"description": "Searches the text of the pages indexed by Atlas. Returns the most relevant chunks with their URL.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":    map[string]any{"type": "string", "description": "Texto a buscar. Las frases van entre comillas.", "maxLength": maxQueryLength},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": maxLimit, "default": defaultLimit},
				"mode":     map[string]any{"type": "string", "enum": []string{"lexical", "hybrid"}, "default": "lexical", "description": "lexical: word matching. hybrid: words and meaning; slower."},
				"language": map[string]any{"type": "string", "description": "Language code, for example \"es\" or \"en\". Empty: all."},
			},
			"required": []string{"query"},
		},
		"annotations": map[string]any{"readOnlyHint": true},
	}
}

type searchArgs struct {
	Query    string `json:"query"`
	Limit    *int   `json:"limit"`
	Mode     string `json:"mode"`
	Language string `json:"language"`
}

func (s *Server) callTool(ctx context.Context, params json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: errInvalidParams, Message: "invalid tools/call params"}
	}
	if p.Name != toolSearch {
		return nil, &rpcError{Code: errInvalidParams, Message: "unknown tool: " + p.Name}
	}
	var args searchArgs
	if len(p.Arguments) > 0 {
		if err := json.Unmarshal(p.Arguments, &args); err != nil {
			return nil, &rpcError{Code: errInvalidParams, Message: "invalid arguments"}
		}
	}
	q, limit, mode, lang, msg := validate(args)
	if msg != "" {
		return toolError(msg), nil
	}

	query := search.Query{Text: q, Limit: limit, Language: lang}
	var page search.Page
	var err error
	if mode == "hybrid" {
		page, err = s.Searcher.HybridSearch(ctx, query)
	} else {
		page, err = s.Searcher.LexicalSearch(ctx, query)
	}
	if err != nil {
		logger.Default.With("error", err.Error()).Error("MCP search failed")
		return toolError("Search failed: the storage service did not respond."), nil
	}
	return toolText(formatHits(q, page.Hits)), nil
}

// validate normalizes the arguments and returns a message for the agent if any of them is invalid.
func validate(a searchArgs) (q string, limit int, mode, lang, msg string) {
	q = strings.TrimSpace(a.Query)
	if q == "" {
		return "", 0, "", "", "query is required."
	}
	if len(q) > maxQueryLength {
		return "", 0, "", "", fmt.Sprintf("query must be at most %d characters.", maxQueryLength)
	}
	limit = defaultLimit
	if a.Limit != nil {
		if *a.Limit < 1 || *a.Limit > maxLimit {
			return "", 0, "", "", fmt.Sprintf("limit must be between 1 and %d.", maxLimit)
		}
		limit = *a.Limit
	}
	mode = a.Mode
	if mode == "" {
		mode = "lexical"
	}
	if mode != "lexical" && mode != "hybrid" {
		return "", 0, "", "", `mode must be "lexical" or "hybrid".`
	}
	if a.Language != "" {
		lang = document.NormalizeLanguage(a.Language)
		if lang == "" {
			return "", 0, "", "", `language must be a language code such as "es" or "en-US".`
		}
	}
	return q, limit, mode, lang, ""
}

var markTag = regexp.MustCompile(`</?mark>`)

// formatHits writes the results as text for the agent, with the chunks without HTML markup.
func formatHits(q string, hits []search.Hit) string {
	if len(hits) == 0 {
		return fmt.Sprintf("No results for %q.", q)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d result(s) for %q:\n", len(hits), q)
	for i, h := range hits {
		title := h.Title
		if title == "" {
			title = "Untitled"
		}
		fmt.Fprintf(&b, "\n%d. %s\n   URL: %s\n", i+1, title, h.URL)
		if h.Heading != "" {
			fmt.Fprintf(&b, "   Section: %s\n", h.Heading)
		}
		if h.Language != "" {
			fmt.Fprintf(&b, "   Language: %s\n", h.Language)
		}
		fmt.Fprintf(&b, "   Excerpt: %s\n", strings.TrimSpace(markTag.ReplaceAllString(h.Snippet, "")))
	}
	return b.String()
}

func toolText(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": false}
}

func toolError(text string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": true}
}

func idOrNull(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Authorize requires the token in the "Authorization: Bearer <token>" header. The comparison is in
// constant time. With no token configured, nobody gets in: the endpoint must not be left open.
func Authorize(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if token == "" || subtle.ConstantTimeCompare(got, want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="atlas-mcp"`)
			writeJSON(w, http.StatusUnauthorized, response{JSONRPC: "2.0", ID: json.RawMessage("null"),
				Error: &rpcError{Code: errInvalidReq, Message: "unauthorized"}})
			return
		}
		next.ServeHTTP(w, r)
	})
}
