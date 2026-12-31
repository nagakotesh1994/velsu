// Package mcp exposes opted-in Velsu typed routes as Model Context Protocol
// (MCP) tools over a zero-dependency JSON-RPC 2.0 HTTP endpoint supporting both
// the 2025-03-26 Streamable HTTP revision and the stateless 2026-07-28 revision.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/openapi"
	"github.com/nagakotesh1994/velsu/pkg/response"
	"github.com/nagakotesh1994/velsu/pkg/router"
)

const (
	// ProtocolVersion20250326 is the Streamable HTTP MCP protocol revision.
	ProtocolVersion20250326 = "2025-03-26"
	// ProtocolVersion20260728 is the stateless MCP protocol revision.
	ProtocolVersion20260728 = "2026-07-28"
	// ProtocolVersion is the default MCP protocol version (kept for compatibility).
	ProtocolVersion = ProtocolVersion20250326

	// HeaderProtocolVersion is the HTTP header carrying the MCP protocol revision.
	HeaderProtocolVersion = "MCP-Protocol-Version"
	// HeaderMethod is the HTTP routing header carrying the JSON-RPC method name (2026-07-28).
	HeaderMethod = "Mcp-Method"
	// HeaderName is the HTTP routing header carrying the tool name for tools/call (2026-07-28).
	HeaderName = "Mcp-Name"

	// DefaultPath is the default HTTP route path for the MCP JSON-RPC endpoint.
	DefaultPath = "/mcp"
	// defaultMaxBodyBytes caps incoming JSON-RPC request payloads at 1 MiB.
	defaultMaxBodyBytes int64 = 1 << 20
	// defaultMaxBatchSize caps incoming JSON-RPC 2.0 batch arrays.
	defaultMaxBatchSize = 32
)

var (
	emptyType                 = reflect.TypeOf(router.Empty{})
	supportedProtocolVersions = []string{ProtocolVersion20250326, ProtocolVersion20260728}
)

// Config configures the MCP HTTP endpoint mounted by Register.
type Config struct {
	Name         string
	Version      string
	Path         string
	MaxBodyBytes int64
	// MaxBatchSize limits the number of messages allowed in a single 2025-03-26
	// JSON-RPC batch array. Defaults to 32.
	MaxBatchSize int

	// AllowedOrigins lists origins permitted to call the MCP endpoint from
	// browsers (per MCP 2025-03-26 Streamable HTTP DNS rebinding protection).
	// When a request carries an Origin header, it MUST match an entry in this
	// list or it is rejected with HTTP 403. An empty list rejects all requests
	// that include an Origin header (non-browser clients without Origin are
	// allowed unless RequireOrigin is true).
	AllowedOrigins []string

	// RequireOrigin rejects requests that omit the Origin header with HTTP 403.
	RequireOrigin bool

	// Authenticator optionally authenticates incoming HTTP requests at the MCP
	// transport boundary before any JSON-RPC dispatch. Return a derived context
	// and nil error to allow, or an error (ideally *response.ProblemError) to deny.
	// Non-ProblemError errors are returned as HTTP 401 UNAUTHORIZED.
	Authenticator func(r *http.Request) (context.Context, error)

	// ToolAuthorizer optionally enforces explicit per-tool permissions before
	// invoking the tool handler (in addition to route/group Authorizers).
	ToolAuthorizer func(ctx context.Context, toolName string) error

	// CancelScope returns a caller-isolation key derived from a verified
	// principal or trusted session binding in ctx for matching
	// notifications/cancelled against in-flight request IDs.
	//
	// For security (SEC-02), cross-request notifications/cancelled is disabled
	// for anonymous/unbound callers (when CancelScope is nil or returns "").
	// Raw Authorization and Mcp-Session-Id headers are never hashed as scope.
	// Per-request HTTP disconnect cancellation always remains active.
	CancelScope func(ctx context.Context) string

	// Observer optionally records application-layer MCP tool outcomes and latency
	// (satisfied directly by *telemetry.Collector) so HTTP 200 responses with
	// isError:true or JSON-RPC errors are observable separately from HTTP status (OBS-04).
	Observer ToolObserver
}

// ToolObserver receives bounded MCP tool invocation lifecycle events.
// *telemetry.Collector implements this interface directly.
type ToolObserver interface {
	RecordMCPToolStart()
	RecordMCPToolEnd(tool, outcome string, dur time.Duration)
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
	if c.MaxBatchSize <= 0 {
		c.MaxBatchSize = defaultMaxBatchSize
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

type requestMeta struct {
	ProtocolVersion string `json:"protocolVersion,omitempty"`
}

type envelopeParams struct {
	Meta *requestMeta `json:"_meta,omitempty"`
}

type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ServerInfo      serverInfo     `json:"serverInfo"`
}

type discoverResult struct {
	ProtocolVersion           string         `json:"protocolVersion"`
	SupportedProtocolVersions []string       `json:"supportedProtocolVersions"`
	Capabilities              map[string]any `json:"capabilities"`
	ServerInfo                serverInfo     `json:"serverInfo"`
	Meta                      map[string]any `json:"_meta"`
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
	Meta      *requestMeta    `json:"_meta,omitempty"`
}

type cancelParams struct {
	RequestID json.RawMessage `json:"requestId"`
	Reason    string          `json:"reason,omitempty"`
}

type callToolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type callToolResult struct {
	ResultType string            `json:"resultType,omitempty"`
	Content    []callToolContent `json:"content"`
	IsError    bool              `json:"isError"`
}

// ListTools returns the MCP Tool definitions for all opted-in routes registered on r.
// Panics if duplicate tool names exist; use ValidateTools to check without panicking.
func ListTools(r router.Registrar) []Tool {
	registered, err := collectTools(r)
	if err != nil {
		panic(err.Error())
	}
	tools := make([]Tool, len(registered))
	for i, rt := range registered {
		tools[i] = rt.tool
	}
	return tools
}

// ValidateTools verifies that opted-in MCP tools registered on r have unique names.
func ValidateTools(r router.Registrar) error {
	_, err := collectTools(r)
	return err
}

func collectTools(r router.Registrar) ([]registeredTool, error) {
	base := r.BaseRouter()
	hasRootMW := base.HasRootMiddleware()
	routes := base.Routes()
	out := make([]registeredTool, 0)
	seen := make(map[string]string)

	for _, rt := range routes {
		if !rt.IsTyped || !rt.MCPTool || rt.MCPInvoker == nil {
			continue
		}
		name := router.ResolveMCPToolName(rt)
		if hasRootMW && !rt.HasAuthorizer && !rt.AllowPublicMCP {
			return nil, fmt.Errorf("mcp: tool %q (pattern %q) is exposed with root HTTP middleware but declares neither Authorizer nor AllowPublicMCP", name, rt.Pattern)
		}
		if prev, exists := seen[name]; exists {
			return nil, fmt.Errorf("mcp: duplicate tool name %q (patterns %q and %q)", name, prev, rt.Pattern)
		}
		seen[name] = rt.Pattern

		desc := rt.MCPToolDescription
		if desc == "" {
			desc = rt.Summary
		}

		var schema openapi.StandaloneSchema
		invoker := rt.MCPInvoker
		if rt.RequestType != nil && rt.RequestType != emptyType {
			schema = openapi.BuildStandaloneSchema(rt.RequestType)
			if rt.DisallowUnknownFields && schema.Type == "object" && schema.AdditionalProperties == nil {
				schema.AdditionalProperties = false
			}
			// MCP tool inputSchema must be a JSON object (SEC-05). Wrap non-object
			// request types (scalars, slices, arrays) under {"value": ...} and unwrap
			// identically at invocation time.
			if schema.Type != "object" {
				inner := &openapi.Schema{
					Type:                 schema.Type,
					Format:               schema.Format,
					Properties:           schema.Properties,
					Required:             schema.Required,
					Items:                schema.Items,
					AdditionalProperties: schema.AdditionalProperties,
					AnyOf:                schema.AnyOf,
					Enum:                 schema.Enum,
					MinLength:            schema.MinLength,
					MaxLength:            schema.MaxLength,
					Minimum:              schema.Minimum,
					Maximum:              schema.Maximum,
					MinItems:             schema.MinItems,
					MaxItems:             schema.MaxItems,
					MinProperties:        schema.MinProperties,
					MaxProperties:        schema.MaxProperties,
				}
				defs := schema.Defs
				schema = openapi.StandaloneSchema{
					Type: "object",
					Properties: map[string]*openapi.Schema{
						"value": inner,
					},
					Required:             []string{"value"},
					AdditionalProperties: false,
					Defs:                 defs,
				}
				baseInvoker := rt.MCPInvoker
				invoker = func(ctx context.Context, args json.RawMessage) (any, error) {
					trimmed := bytes.TrimSpace(args)
					if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
						return nil, response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "tool arguments object with \"value\" field is required")
					}
					var wrapper struct {
						Value json.RawMessage `json:"value"`
					}
					dec := json.NewDecoder(bytes.NewReader(trimmed))
					dec.DisallowUnknownFields()
					if err := dec.Decode(&wrapper); err != nil {
						return nil, response.WrapProblemError(http.StatusBadRequest, "INVALID_JSON", "tool arguments must be an object with a single \"value\" field", err)
					}
					if len(bytes.TrimSpace(wrapper.Value)) == 0 {
						return nil, response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "tool argument \"value\" is required")
					}
					return baseInvoker(ctx, wrapper.Value)
				}
			}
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
			invoker: invoker,
		})
	}
	return out, nil
}

type server struct {
	cfg            Config
	logger         *slog.Logger
	allowedOrigins map[string]struct{}
	cancels        *cancellationRegistry

	once    sync.Once
	tools   []Tool
	toolMap map[string]registeredTool
	initErr error
	base    *router.Router
}

func (s *server) initIndex() error {
	s.once.Do(func() {
		s.base.Freeze()
		collected, err := collectTools(s.base)
		if err != nil {
			s.initErr = err
			return
		}
		s.tools = make([]Tool, len(collected))
		s.toolMap = make(map[string]registeredTool, len(collected))
		for i, item := range collected {
			s.tools[i] = item.tool
			s.toolMap[item.tool.Name] = item
		}
	})
	return s.initErr
}

// Register mounts POST <Path> (default /mcp) serving MCP JSON-RPC 2.0 requests
// for both the 2025-03-26 Streamable HTTP revision and the stateless 2026-07-28 revision.
// On the first request, Register freezes the router and indexes opted-in tools
// so REST and MCP cannot drift out of sync.
func Register(r router.Registrar, cfg Config) {
	cfg.applyDefaults()
	base := r.BaseRouter()

	allowedOrigins := make(map[string]struct{}, len(cfg.AllowedOrigins))
	for _, raw := range cfg.AllowedOrigins {
		if norm, ok := normalizeOrigin(raw); ok {
			allowedOrigins[norm] = struct{}{}
		}
	}

	srv := &server{
		cfg:            cfg,
		logger:         base.Logger(),
		allowedOrigins: allowedOrigins,
		cancels:        newCancellationRegistry(),
		base:           base,
	}

	base.Post(cfg.Path, srv.handleHTTP)
}

func (s *server) handleHTTP(w http.ResponseWriter, req *http.Request) {
	if err := validateOrigin(req, s.allowedOrigins, s.cfg.RequireOrigin); err != nil {
		if writeErr := response.FromError(w, err); writeErr != nil {
			s.logger.ErrorContext(req.Context(), "failed to write MCP origin rejection response", slog.Any("error", writeErr))
		}
		return
	}

	ctx := req.Context()
	if s.cfg.Authenticator != nil {
		authedCtx, err := s.cfg.Authenticator(req)
		if err != nil {
			var pe *response.ProblemError
			if !errors.As(err, &pe) {
				err = response.WrapProblemError(http.StatusUnauthorized, "UNAUTHORIZED", "authentication required", err)
			}
			if writeErr := response.FromError(w, err); writeErr != nil {
				s.logger.ErrorContext(ctx, "failed to write MCP auth error response", slog.Any("error", writeErr))
			}
			return
		}
		if authedCtx != nil {
			ctx = authedCtx
			req = req.WithContext(ctx)
		}
	}

	headerVersion := strings.TrimSpace(req.Header.Get(HeaderProtocolVersion))
	if headerVersion != "" && !isSupportedVersion(headerVersion) {
		if writeErr := response.Error(w, http.StatusBadRequest, "UNSUPPORTED_PROTOCOL_VERSION", "unsupported MCP-Protocol-Version header"); writeErr != nil {
			s.logger.ErrorContext(ctx, "failed to write MCP version error response", slog.Any("error", writeErr))
		}
		return
	}

	if err := s.initIndex(); err != nil {
		s.logger.ErrorContext(ctx, "failed to initialize MCP tool registry", slog.Any("error", err))
		if writeErr := response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "an internal error occurred"); writeErr != nil {
			s.logger.ErrorContext(ctx, "failed to write MCP init error response", slog.Any("error", writeErr))
		}
		return
	}

	body, err := readBoundedBody(req.Body, s.cfg.MaxBodyBytes)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			if writeErr := response.Error(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds maximum allowed size"); writeErr != nil {
				s.logger.ErrorContext(ctx, "failed to write MCP payload-too-large response", slog.Any("error", writeErr))
			}
			return
		}
		s.writeJSON(w, req, makeRPCError(nullID, errCodeParseError, "failed to read request body"))
		return
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		s.writeJSON(w, req, makeRPCError(nullID, errCodeParseError, "empty JSON body"))
		return
	}

	headerMethod := strings.TrimSpace(req.Header.Get(HeaderMethod))
	headerName := strings.TrimSpace(req.Header.Get(HeaderName))

	if isBatchPayload(trimmed) {
		// Stateless 2026-07-28 revision does not use JSON-RPC batch arrays.
		if headerVersion == ProtocolVersion20260728 {
			s.writeJSON(w, req, makeRPCError(nullID, errCodeInvalidRequest, "batch requests are not supported in MCP "+ProtocolVersion20260728))
			return
		}
		s.handleBatch(w, req, trimmed, headerVersion, headerMethod, headerName)
		return
	}

	resp, hasResp := s.handleMessage(req, trimmed, headerVersion, headerMethod, headerName)
	if !hasResp {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	s.writeJSON(w, req, resp)
}

func (s *server) handleBatch(w http.ResponseWriter, req *http.Request, trimmed []byte, headerVersion, headerMethod, headerName string) {
	items, err := parseBatchItems(trimmed)
	if err != nil {
		s.writeJSON(w, req, makeRPCError(nullID, errCodeParseError, "invalid JSON"))
		return
	}
	if len(items) == 0 {
		s.writeJSON(w, req, makeRPCError(nullID, errCodeInvalidRequest, "empty JSON-RPC batch"))
		return
	}
	if len(items) > s.cfg.MaxBatchSize {
		s.writeJSON(w, req, makeRPCError(nullID, errCodeInvalidRequest, fmt.Sprintf("batch exceeds maximum size of %d", s.cfg.MaxBatchSize)))
		return
	}

	responses := make([]rpcResponse, 0, len(items))
	for _, rawItem := range items {
		resp, hasResp := s.handleMessage(req, bytes.TrimSpace(rawItem), headerVersion, headerMethod, headerName)
		if hasResp {
			responses = append(responses, resp)
		}
	}
	if len(responses) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	s.writeJSON(w, req, responses)
}

func (s *server) handleMessage(req *http.Request, data []byte, headerVersion, headerMethod, headerName string) (rpcResponse, bool) {
	if len(data) == 0 || data[0] != '{' {
		return makeRPCError(nullID, errCodeInvalidRequest, "invalid JSON-RPC 2.0 request"), true
	}

	var rpcReq rpcRequest
	if err := decodeSingleJSON(data, &rpcReq); err != nil {
		return makeRPCError(nullID, errCodeParseError, "invalid JSON"), true
	}

	rawID, isNotification, idOK := validateRPCID(rpcReq.ID)
	if !idOK {
		return makeRPCError(nullID, errCodeInvalidRequest, "invalid JSON-RPC 2.0 id"), true
	}

	if rpcReq.JSONRPC != "2.0" || rpcReq.Method == "" {
		return makeRPCError(rawID, errCodeInvalidRequest, "invalid JSON-RPC 2.0 request"), true
	}

	if headerMethod != "" && headerMethod != rpcReq.Method {
		return makeRPCError(rawID, errCodeInvalidRequest, "Mcp-Method header does not match JSON-RPC method"), true
	}

	version, err := resolveVersion(headerVersion, rpcReq.Method, rpcReq.Params)
	if err != nil {
		if isNotification {
			return rpcResponse{}, false
		}
		return makeRPCError(rawID, errCodeInvalidParams, err.Error()), true
	}

	scope, trackable := s.deriveCancelScope(req)

	if isNotification {
		if rpcReq.Method == "notifications/cancelled" && trackable {
			var cp cancelParams
			if err := json.Unmarshal(rpcReq.Params, &cp); err == nil {
				if targetID, targetIsNotif, ok := validateRPCID(cp.RequestID); ok && !targetIsNotif {
					s.cancels.cancel(scope, targetID)
				}
			}
		}
		return rpcResponse{}, false
	}

	switch rpcReq.Method {
	case "server/discover":
		return makeRPCResult(rawID, discoverResult{
			ProtocolVersion:           ProtocolVersion20260728,
			SupportedProtocolVersions: supportedProtocolVersions,
			Capabilities: map[string]any{
				"tools": map[string]any{},
			},
			ServerInfo: serverInfo{
				Name:    s.cfg.Name,
				Version: s.cfg.Version,
			},
			Meta: map[string]any{
				"protocolVersion": ProtocolVersion20260728,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
			},
		}), true

	case "initialize":
		// Stateless 2026-07-28 revision removes initialize in favor of server/discover.
		if version == ProtocolVersion20260728 {
			return makeRPCError(rawID, errCodeMethodNotFound, "initialize is not used in MCP "+ProtocolVersion20260728+"; use server/discover"), true
		}
		return makeRPCResult(rawID, initializeResult{
			ProtocolVersion: ProtocolVersion20250326,
			Capabilities: map[string]any{
				"tools": map[string]any{},
			},
			ServerInfo: serverInfo{
				Name:    s.cfg.Name,
				Version: s.cfg.Version,
			},
		}), true

	case "ping":
		// Stateless 2026-07-28 revision removes ping.
		if version == ProtocolVersion20260728 {
			return makeRPCError(rawID, errCodeMethodNotFound, "ping is not used in MCP "+ProtocolVersion20260728), true
		}
		return makeRPCResult(rawID, map[string]any{}), true

	case "tools/list":
		return makeRPCResult(rawID, listToolsResult{Tools: s.tools}), true

	case "tools/call":
		start := time.Now()
		var params callToolParams
		if err := json.Unmarshal(rpcReq.Params, &params); err != nil || params.Name == "" {
			s.observeTool("unknown", "invalid", time.Since(start))
			return makeRPCError(rawID, errCodeInvalidParams, "invalid tools/call params"), true
		}
		if headerName != "" && headerName != params.Name {
			s.observeTool("unknown", "invalid", time.Since(start))
			return makeRPCError(rawID, errCodeInvalidRequest, "Mcp-Name header does not match tool name"), true
		}
		entry, ok := s.toolMap[params.Name]
		if !ok {
			// Collapse unregistered tool names to "unknown" to prevent cardinality blowup.
			s.observeTool("unknown", "unknown_tool", time.Since(start))
			return makeRPCError(rawID, errCodeInvalidParams, "unknown tool: "+params.Name), true
		}

		if s.cfg.Observer != nil {
			s.cfg.Observer.RecordMCPToolStart()
		}
		// Default to non-success ("internal") so panics never report "ok" (R-04).
		outcome := "internal"
		defer func() {
			if s.cfg.Observer != nil {
				s.cfg.Observer.RecordMCPToolEnd(params.Name, outcome, time.Since(start))
			}
		}()

		// Track (trustedScope, requestID) so notifications/cancelled or HTTP
		// disconnect aborts only the caller's own in-flight execution.
		// Anonymous callers (trackable == false) still get req.Context() cancel.
		callCtx, cleanup, err := s.cancels.track(req.Context(), scope, rawID)
		if err != nil {
			if errors.Is(err, errDuplicateRequestID) {
				outcome = "invalid"
				return makeRPCError(rawID, errCodeInvalidRequest, "duplicate active request id"), true
			}
			outcome = "internal"
			return makeRPCError(rawID, -32000, "server busy: too many active requests"), true
		}
		defer cleanup()

		if s.cfg.ToolAuthorizer != nil {
			if err := s.cfg.ToolAuthorizer(callCtx, params.Name); err != nil {
				outcome = "denied"
				return s.buildToolError(callCtx, rawID, params.Name, version, normalizeForbiddenError(err)), true
			}
		}

		val, err := entry.invoker(callCtx, params.Arguments)
		if err != nil {
			outcome = classifyMCPError(err)
			return s.buildToolError(callCtx, rawID, params.Name, version, err), true
		}

		raw, err := json.Marshal(val)
		if err != nil {
			outcome = "internal"
			s.logger.ErrorContext(callCtx, "failed to marshal MCP tool result",
				slog.String("tool", params.Name),
				slog.Any("error", err),
			)
			res := callToolResult{
				Content: []callToolContent{{Type: "text", Text: "failed to encode tool result"}},
				IsError: true,
			}
			if version == ProtocolVersion20260728 {
				res.ResultType = "error"
			}
			return makeRPCResult(rawID, res), true
		}

		res := callToolResult{
			Content: []callToolContent{{Type: "text", Text: string(raw)}},
			IsError: false,
		}
		if version == ProtocolVersion20260728 {
			res.ResultType = "tool_result"
		}
		outcome = "ok"
		return makeRPCResult(rawID, res), true

	default:
		return makeRPCError(rawID, errCodeMethodNotFound, "method not found: "+rpcReq.Method), true
	}
}

func resolveVersion(headerVersion, method string, rawParams json.RawMessage) (string, error) {
	var metaVersion string
	if len(rawParams) > 0 {
		var ep envelopeParams
		if err := json.Unmarshal(rawParams, &ep); err == nil && ep.Meta != nil && ep.Meta.ProtocolVersion != "" {
			if !isSupportedVersion(ep.Meta.ProtocolVersion) {
				return "", fmt.Errorf("unsupported protocolVersion %q", ep.Meta.ProtocolVersion)
			}
			metaVersion = ep.Meta.ProtocolVersion
		}
	}
	// Reject contradictory protocol version declarations between HTTP header and
	// JSON-RPC _meta.protocolVersion (SEC-04).
	if headerVersion != "" && metaVersion != "" && headerVersion != metaVersion {
		return "", fmt.Errorf("conflicting protocol versions: header %q != _meta.protocolVersion %q", headerVersion, metaVersion)
	}
	if metaVersion != "" {
		return metaVersion, nil
	}
	if headerVersion != "" {
		return headerVersion, nil
	}
	if method == "server/discover" {
		return ProtocolVersion20260728, nil
	}
	return ProtocolVersion20250326, nil
}

func isSupportedVersion(v string) bool {
	return v == ProtocolVersion20250326 || v == ProtocolVersion20260728
}

func (s *server) buildToolError(ctx context.Context, rawID json.RawMessage, toolName, version string, err error) rpcResponse {
	resultType := ""
	if version == ProtocolVersion20260728 {
		resultType = "error"
	}

	var pe *response.ProblemError
	if errors.As(err, &pe) {
		if pe.Err != nil {
			s.logger.ErrorContext(ctx, "MCP tool returned problem error",
				slog.String("tool", toolName),
				slog.Any("error", pe.Err),
			)
		}
		raw, marshalErr := json.Marshal(pe.Problem)
		text := pe.Problem.Detail
		if marshalErr == nil {
			text = string(raw)
		}
		return makeRPCResult(rawID, callToolResult{
			ResultType: resultType,
			Content:    []callToolContent{{Type: "text", Text: text}},
			IsError:    true,
		})
	}

	s.logger.ErrorContext(ctx, "MCP tool returned internal error",
		slog.String("tool", toolName),
		slog.Any("error", err),
	)
	return makeRPCResult(rawID, callToolResult{
		ResultType: resultType,
		Content:    []callToolContent{{Type: "text", Text: "an internal error occurred"}},
		IsError:    true,
	})
}

func (s *server) deriveCancelScope(req *http.Request) (string, bool) {
	if s.cfg.CancelScope == nil {
		return "", false
	}
	scope := s.cfg.CancelScope(req.Context())
	if scope == "" {
		return "", false
	}
	return scope, true
}

func (s *server) writeJSON(w http.ResponseWriter, req *http.Request, payload any) {
	if err := response.JSON(w, http.StatusOK, payload); err != nil {
		s.logger.ErrorContext(req.Context(), "failed to write MCP JSON response", slog.Any("error", err))
	}
}

func validateOrigin(req *http.Request, allowed map[string]struct{}, requireOrigin bool) error {
	origins := req.Header.Values("Origin")
	if len(origins) == 0 {
		if requireOrigin {
			return response.NewProblemError(http.StatusForbidden, "ORIGIN_FORBIDDEN", "Origin header is required")
		}
		return nil
	}
	if len(origins) > 1 {
		return response.NewProblemError(http.StatusForbidden, "ORIGIN_FORBIDDEN", "multiple Origin headers are not allowed")
	}
	norm, ok := normalizeOrigin(origins[0])
	if !ok {
		return response.NewProblemError(http.StatusForbidden, "ORIGIN_FORBIDDEN", "invalid Origin header")
	}
	if _, permitted := allowed[norm]; !permitted {
		return response.NewProblemError(http.StatusForbidden, "ORIGIN_FORBIDDEN", "origin is not allowed")
	}
	return nil
}

func normalizeOrigin(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "*" {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), true
}

func normalizeForbiddenError(err error) error {
	var pe *response.ProblemError
	if errors.As(err, &pe) {
		return err
	}
	return response.WrapProblemError(http.StatusForbidden, "FORBIDDEN", "access denied", err)
}

func (s *server) observeTool(tool, outcome string, dur time.Duration) {
	if s.cfg.Observer == nil {
		return
	}
	s.cfg.Observer.RecordMCPToolStart()
	s.cfg.Observer.RecordMCPToolEnd(tool, outcome, dur)
}

func classifyMCPError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var pe *response.ProblemError
	if errors.As(err, &pe) {
		switch pe.Problem.Status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "denied"
		case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusRequestEntityTooLarge:
			return "invalid"
		case http.StatusRequestTimeout, http.StatusGatewayTimeout:
			return "timeout"
		}
	}
	return "internal"
}
