// Package mcp exposes opted-in Velsu typed routes as Model Context Protocol
// (MCP) tools over a zero-dependency JSON-RPC 2.0 HTTP endpoint.
package mcp

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync"

	"github.com/nagakotesh1994/velsu/pkg/openapi"
	"github.com/nagakotesh1994/velsu/pkg/response"
	"github.com/nagakotesh1994/velsu/pkg/router"
)

const (
	// ProtocolVersion is the MCP protocol version reported during initialize.
	ProtocolVersion = "2025-03-26"
	// DefaultPath is the default HTTP route path for the MCP JSON-RPC endpoint.
	DefaultPath = "/mcp"
	// defaultMaxBodyBytes caps incoming JSON-RPC request payloads at 1 MiB.
	defaultMaxBodyBytes int64 = 1 << 20
)

// JSON-RPC 2.0 standard error codes.
const (
	errCodeParseError     = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
)

var emptyType = reflect.TypeOf(router.Empty{})

// Config configures the MCP HTTP endpoint mounted by Register.
type Config struct {
	Name         string
	Version      string
	Path         string
	MaxBodyBytes int64
}

func (c *Config) applyDefaults() {
	if c.Name == "" {
		c.Name = "velsu-mcp-server"
	}
	if c.Version == "" {
		c.Version = "0.1.0"
	}
	if c.Path == "" {
		c.Path = DefaultPath
	}
	if c.MaxBodyBytes <= 0 {
		c.MaxBodyBytes = defaultMaxBodyBytes
	}
}

// Tool describes an MCP tool derived from a Velsu route.
type Tool struct {
	Name        string                   `json:"name"`
	Description string                   `json:"description,omitempty"`
	InputSchema openapi.StandaloneSchema `json:"inputSchema"`
}

type registeredTool struct {
	tool    Tool
	invoker router.MCPInvoker
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      serverInfo     `json:"serverInfo"`
}

type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type listToolsResult struct {
	Tools []Tool `json:"tools"`
}

type callToolParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type callToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	Content []callToolContent `json:"content"`
	IsError bool              `json:"isError"`
}

// ListTools returns the MCP Tool definitions for all opted-in routes registered on r.
func ListTools(r router.Registrar) []Tool {
	registered := collectTools(r)
	tools := make([]Tool, len(registered))
	for i, rt := range registered {
		tools[i] = rt.tool
	}
	return tools
}

func collectTools(r router.Registrar) []registeredTool {
	routes := r.BaseRouter().Routes()
	out := make([]registeredTool, 0)
	for _, rt := range routes {
		if !rt.IsTyped || !rt.MCPTool || rt.MCPInvoker == nil {
			continue
		}
		name := rt.MCPToolName
		if name == "" {
			name = deriveToolName(rt)
		}
		desc := rt.MCPToolDescription
		if desc == "" {
			desc = rt.Summary
		}

		var schema openapi.StandaloneSchema
		if rt.RequestType != nil && rt.RequestType != emptyType {
			schema = openapi.BuildStandaloneSchema(rt.RequestType)
		} else {
			schema = openapi.StandaloneSchema{
				Type:       "object",
				Properties: map[string]*openapi.Schema{},
			}
		}

		out = append(out, registeredTool{
			tool: Tool{
				Name:        name,
				Description: desc,
				InputSchema: schema,
			},
			invoker: rt.MCPInvoker,
		})
	}
	return out
}

func deriveToolName(rt router.RouteInfo) string {
	if rt.OperationID != "" {
		return rt.OperationID
	}
	replacer := strings.NewReplacer("/", "_", "{", "", "}", "", " ", "_")
	return strings.Trim(strings.ToLower(rt.Method+"_"+replacer.Replace(rt.Path)), "_")
}

// Register mounts POST <Path> (default /mcp) serving MCP JSON-RPC 2.0 requests.
// Tools are indexed lazily on the first request so routes registered before or
// after Register are both discovered.
func Register(r router.Registrar, cfg Config) {
	cfg.applyDefaults()
	base := r.BaseRouter()
	logger := base.Logger()

	var (
		once    sync.Once
		tools   []Tool
		toolMap map[string]registeredTool
	)

	initIndex := func() {
		once.Do(func() {
			collected := collectTools(base)
			tools = make([]Tool, len(collected))
			toolMap = make(map[string]registeredTool, len(collected))
			for i, item := range collected {
				tools[i] = item.tool
				toolMap[item.tool.Name] = item
			}
		})
	}

	base.Post(cfg.Path, func(w http.ResponseWriter, req *http.Request) {
		initIndex()

		req.Body = http.MaxBytesReader(w, req.Body, cfg.MaxBodyBytes)
		var rpcReq rpcRequest
		if err := json.NewDecoder(req.Body).Decode(&rpcReq); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				if writeErr := response.Error(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds maximum allowed size"); writeErr != nil {
					logger.ErrorContext(req.Context(), "failed to write MCP payload-too-large response", slog.Any("error", writeErr))
				}
				return
			}
			writeRPCError(logger, w, req, nil, errCodeParseError, "invalid JSON")
			return
		}

		if rpcReq.JSONRPC != "2.0" || rpcReq.Method == "" {
			writeRPCError(logger, w, req, parseID(rpcReq.ID), errCodeInvalidRequest, "invalid JSON-RPC 2.0 request")
			return
		}

		// JSON-RPC notifications have no id (or null) and must not return a response body.
		isNotification := len(rpcReq.ID) == 0 || string(rpcReq.ID) == "null"
		if isNotification {
			w.WriteHeader(http.StatusAccepted)
			return
		}

		id := parseID(rpcReq.ID)
		switch rpcReq.Method {
		case "initialize":
			writeRPCResult(logger, w, req, id, initializeResult{
				ProtocolVersion: ProtocolVersion,
				Capabilities: map[string]any{
					"tools": map[string]any{},
				},
				ServerInfo: serverInfo{
					Name:    cfg.Name,
					Version: cfg.Version,
				},
			})

		case "ping":
			writeRPCResult(logger, w, req, id, map[string]any{})

		case "tools/list":
			writeRPCResult(logger, w, req, id, listToolsResult{Tools: tools})

		case "tools/call":
			var params callToolParams
			if err := json.Unmarshal(rpcReq.Params, &params); err != nil || params.Name == "" {
				writeRPCError(logger, w, req, id, errCodeInvalidParams, "invalid tools/call params")
				return
			}
			entry, ok := toolMap[params.Name]
			if !ok {
				writeRPCError(logger, w, req, id, errCodeInvalidParams, "unknown tool: "+params.Name)
				return
			}

			val, err := entry.invoker(req.Context(), params.Arguments)
			if err != nil {
				var pe *response.ProblemError
				if errors.As(err, &pe) {
					if pe.Err != nil {
						logger.ErrorContext(req.Context(), "MCP tool returned problem error",
							slog.String("tool", params.Name),
							slog.Any("error", pe.Err),
						)
					}
					raw, marshalErr := json.Marshal(pe.Problem)
					text := pe.Problem.Detail
					if marshalErr == nil {
						text = string(raw)
					}
					writeRPCResult(logger, w, req, id, callToolResult{
						Content: []callToolContent{{Type: "text", Text: text}},
						IsError: true,
					})
					return
				}

				logger.ErrorContext(req.Context(), "MCP tool returned internal error",
					slog.String("tool", params.Name),
					slog.Any("error", err),
				)
				writeRPCResult(logger, w, req, id, callToolResult{
					Content: []callToolContent{{Type: "text", Text: "an internal error occurred"}},
					IsError: true,
				})
				return
			}

			raw, err := json.Marshal(val)
			if err != nil {
				logger.ErrorContext(req.Context(), "failed to marshal MCP tool result",
					slog.String("tool", params.Name),
					slog.Any("error", err),
				)
				writeRPCResult(logger, w, req, id, callToolResult{
					Content: []callToolContent{{Type: "text", Text: "failed to encode tool result"}},
					IsError: true,
				})
				return
			}

			writeRPCResult(logger, w, req, id, callToolResult{
				Content: []callToolContent{{Type: "text", Text: string(raw)}},
				IsError: false,
			})

		default:
			writeRPCError(logger, w, req, id, errCodeMethodNotFound, "method not found: "+rpcReq.Method)
		}
	})
}

func parseID(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var id any
	if err := json.Unmarshal(raw, &id); err != nil {
		return nil
	}
	return id
}

func writeRPCResult(logger *slog.Logger, w http.ResponseWriter, req *http.Request, id, result any) {
	if err := response.JSON(w, http.StatusOK, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}); err != nil {
		logger.ErrorContext(req.Context(), "failed to write MCP RPC result", slog.Any("error", err))
	}
}

func writeRPCError(logger *slog.Logger, w http.ResponseWriter, req *http.Request, id any, code int, msg string) {
	if err := response.JSON(w, http.StatusOK, rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &rpcError{
			Code:    code,
			Message: msg,
		},
	}); err != nil {
		logger.ErrorContext(req.Context(), "failed to write MCP RPC error", slog.Any("error", err))
	}
}
