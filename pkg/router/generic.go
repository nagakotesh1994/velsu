package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"sync"

	"github.com/nagakotesh1994/velsu/pkg/response"
	"github.com/nagakotesh1994/velsu/pkg/validate"
)

const maxPooledBufferCap = 64 << 10

var encodeBufPool = sync.Pool{
	New: func() any {
		return new(bytes.Buffer)
	},
}

func getEncodeBuf() *bytes.Buffer {
	buf := encodeBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func putEncodeBuf(buf *bytes.Buffer) {
	if buf.Cap() <= maxPooledBufferCap {
		encodeBufPool.Put(buf)
	}
}

// Empty marks a typed handler request or response as having no JSON body.
type Empty struct{}

var emptyType = reflect.TypeOf(Empty{})

// HandlerFunc is a typed request handler invoked by HandleTyped.
type HandlerFunc[Req, Res any] func(ctx context.Context, req Req) (Res, error)

type handlerConfig struct {
	params                bool
	status                int
	hasStatus             bool
	disallowUnknownFields bool
	skipValidation        bool
	summary               string
	description           string
	tags                  []string
	operationID           string
	mcpEnabled            bool
	mcpName               string
	mcpDescription        string
	allowPublicMCP        bool
	authorizers           []Authorizer
}

// HandlerOption customizes a typed handler registered via HandleTyped.
type HandlerOption func(*handlerConfig)

// WithStatus overrides the HTTP status code returned on success.
func WithStatus(code int) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.status = code
		cfg.hasStatus = true
	}
}

// WithDisallowUnknownFields rejects JSON request payloads containing fields not
// present on the Req struct.
func WithDisallowUnknownFields() HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.disallowUnknownFields = true
	}
}

// WithSkipValidation disables automatic struct-tag validation on the decoded Req.
func WithSkipValidation() HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.skipValidation = true
	}
}

// WithSummary sets a short human-readable summary for route documentation (e.g. OpenAPI).
func WithSummary(summary string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.summary = summary
	}
}

// WithDescription sets a longer description for route documentation (e.g. OpenAPI).
func WithDescription(description string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.description = description
	}
}

// WithTags attaches grouping tags for route documentation (e.g. OpenAPI).
func WithTags(tags ...string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.tags = append(cfg.tags, tags...)
	}
}

// WithOperationID sets an explicit operation identifier for route documentation (e.g. OpenAPI).
func WithOperationID(id string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.operationID = id
	}
}

// WithAuthorizer attaches transport-independent Authorizer policies to this
// typed route. They run identically on both REST and MCP invocations.
func WithAuthorizer(authz ...Authorizer) HandlerOption {
	return func(cfg *handlerConfig) {
		for _, fn := range authz {
			if fn != nil {
				cfg.authorizers = append(cfg.authorizers, fn)
			}
		}
	}
}

// WithMCPTool exposes this typed route as an MCP tool when pkg/mcp is registered.
// The tool reuses the route's Authorizers, Req/Res types, JSON decoding options,
// validation, and handler function.
//
// For security, registering an MCP tool on a non-root route group that has raw
// HTTP middleware panics because opaque HTTP middleware cannot execute over MCP.
// Likewise, if root HTTP middleware is registered, the route must explicitly
// declare either an Authorizer (via Authorize or WithAuthorizer) or
// WithAllowPublicMCP() so REST path-based middleware cannot be silently bypassed
// over /mcp.
func WithMCPTool(name, description string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.mcpEnabled = true
		cfg.mcpName = name
		cfg.mcpDescription = description
	}
}

// WithAllowPublicMCP explicitly opts an MCP-exposed typed route into public
// (no route/group Authorizer) execution when root HTTP middleware is registered.
// Prefer group.Authorize(...) or WithAuthorizer(...) whenever access must be
// restricted on both REST and MCP.
func WithAllowPublicMCP() HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.allowPublicMCP = true
	}
}

// HandleTyped registers a strongly typed JSON handler on r for pattern.
// When Req is Empty, request body decoding and validation are skipped.
// Otherwise Req types and `validate` tags are verified at registration time,
// and decoded payloads are validated via pkg/validate unless WithSkipValidation is set.
// When Res is Empty and WithStatus is not specified, 204 No Content is returned.
func HandleTyped[Req, Res any](r Registrar, pattern string, fn HandlerFunc[Req, Res], opts ...HandlerOption) {
	if r == nil {
		panic("router: nil registrar for pattern " + pattern)
	}
	if fn == nil {
		panic("router: nil typed handler for pattern " + pattern)
	}
	base := r.BaseRouter()

	var cfg handlerConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	reqType := reflect.TypeOf((*Req)(nil)).Elem()
	resType := reflect.TypeOf((*Res)(nil)).Elem()
	reqIsEmpty := reqType == emptyType
	resIsEmpty := resType == emptyType

	if !reqIsEmpty {
		if err := validateSupportedRequestType(reqType); err != nil {
			panic("router: " + pattern + ": " + err.Error())
		}
		if !cfg.skipValidation {
			if err := validate.CompileType(reqType); err != nil {
				panic("router: " + pattern + ": " + err.Error())
			}
		}
	}

	base.mu.RLock()
	hasGroupHTTPMW := !base.isRoot && hasMiddleware(base.middlewares)
	hasRootHTTPMW := hasMiddleware(base.root.middlewares)
	var combinedAuthz []Authorizer
	if len(base.authorizers) > 0 || len(cfg.authorizers) > 0 {
		combinedAuthz = make([]Authorizer, 0, len(base.authorizers)+len(cfg.authorizers))
		combinedAuthz = append(combinedAuthz, slices.Clone(base.authorizers)...)
		combinedAuthz = append(combinedAuthz, cfg.authorizers...)
	}
	base.mu.RUnlock()

	if cfg.mcpEnabled && hasGroupHTTPMW {
		panic("router: cannot expose MCP tool on route " + pattern + " inside a group with raw HTTP middleware; use group.Authorize(...) or WithAuthorizer(...) so REST and MCP enforce identical policy")
	}
	if cfg.mcpEnabled && hasRootHTTPMW && len(combinedAuthz) == 0 && !cfg.allowPublicMCP {
		panic("router: cannot expose MCP tool on route " + pattern + " while root HTTP middleware is registered without an Authorizer or explicit WithAllowPublicMCP(); raw HTTP middleware does not run on /mcp")
	}

	successStatus := http.StatusOK
	if cfg.hasStatus {
		successStatus = cfg.status
	} else if resIsEmpty {
		successStatus = http.StatusNoContent
	}

	meta := RouteInfo{
		Summary:               cfg.summary,
		Description:           cfg.description,
		Tags:                  cfg.tags,
		OperationID:           cfg.operationID,
		SuccessStatus:         successStatus,
		RequestType:           reqType,
		ResponseType:          resType,
		IsTyped:               true,
		DisallowUnknownFields: cfg.disallowUnknownFields,
		MCPTool:               cfg.mcpEnabled,
		MCPToolName:           cfg.mcpName,
		MCPToolDescription:    cfg.mcpDescription,
		HasAuthorizer:         len(combinedAuthz) > 0,
		AllowPublicMCP:        cfg.allowPublicMCP,
	}

	var bindings []paramBinding
	bodyIndex := -1
	if cfg.params {
		if cfg.mcpEnabled {
			panic("router: WithParams cannot be combined with MCP")
		}
		_, path, _ := joinPattern(base.prefix, pattern)
		bindings, bodyIndex = compileParams(reqType, path)
		if bodyIndex >= 0 {
			meta.BodyType = reqType.Field(bodyIndex).Type
		} else if cfg.disallowUnknownFields {
			panic("router: strict JSON decoding requires a body field")
		}
		for _, b := range bindings {
			param := b.param
			if cfg.skipValidation {
				param.Validation = ""
			}
			meta.Parameters = append(meta.Parameters, param)
		}
	}
	if cfg.mcpEnabled {
		disallowUnknown := cfg.disallowUnknownFields
		skipValidation := cfg.skipValidation
		meta.MCPInvoker = func(ctx context.Context, args json.RawMessage) (any, error) {
			if err := runAuthorizers(ctx, combinedAuthz); err != nil {
				return nil, err
			}
			var input Req
			if !reqIsEmpty {
				trimmed := bytes.TrimSpace(args)
				if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
					return nil, response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "tool arguments are required")
				}
				if err := decodeJSONReader(bytes.NewReader(trimmed), disallowUnknown, &input); err != nil {
					return nil, err
				}
				if err := rejectNilDecoded(&input); err != nil {
					return nil, err
				}
				if !skipValidation {
					if err := validateInput(&input); err != nil {
						return nil, err
					}
				}
			}
			res, err := fn(ctx, input)
			if err != nil {
				return nil, err
			}
			if resIsEmpty {
				return map[string]string{"status": "ok"}, nil
			}
			return res, nil
		}
	}

	maxBody := base.maxBodyBytes
	logger := base.logger

	base.handleWithMeta(pattern, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if err := runAuthorizers(req.Context(), combinedAuthz); err != nil {
			logHandlerError(logger, req.Context(), pattern, err)
			if writeErr := response.FromError(w, err); writeErr != nil {
				logger.ErrorContext(req.Context(), "failed to write authorization error response", slog.Any("error", writeErr))
			}
			return
		}

		var input Req
		if !reqIsEmpty {
			var err error
			if bindings != nil {
				err = bindParams(req, &input, bindings)
				if err == nil && bodyIndex >= 0 {
					body := reflect.ValueOf(&input).Elem().Field(bodyIndex).Addr().Interface()
					err = decodeJSONBody(w, req, maxBody, cfg.disallowUnknownFields, body)
				}
			} else {
				err = decodeJSONBody(w, req, maxBody, cfg.disallowUnknownFields, &input)
			}
			if err != nil {
				if writeErr := response.FromError(w, err); writeErr != nil {
					logger.ErrorContext(req.Context(), "failed to write decode error response", slog.Any("error", writeErr))
				}
				return
			}
			if err := rejectNilDecoded(&input); err != nil {
				if writeErr := response.FromError(w, err); writeErr != nil {
					logger.ErrorContext(req.Context(), "failed to write decode error response", slog.Any("error", writeErr))
				}
				return
			}
			if !cfg.skipValidation {
				if err := validateInput(&input); err != nil {
					if writeErr := response.FromError(w, err); writeErr != nil {
						logger.ErrorContext(req.Context(), "failed to write validation error response", slog.Any("error", writeErr))
					}
					return
				}
			}
		}

		res, err := fn(req.Context(), input)
		if err != nil {
			logHandlerError(logger, req.Context(), pattern, err)
			if writeErr := response.FromError(w, err); writeErr != nil {
				logger.ErrorContext(req.Context(), "failed to write handler error response", slog.Any("error", writeErr))
			}
			return
		}

		if resIsEmpty && successStatus == http.StatusNoContent {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Encode completely into a pooled buffer before writing headers so
		// serialization failures return a sanitized RFC 9457 HTTP 500 instead
		// of 200 with an empty body.
		buf := getEncodeBuf()
		if err := json.NewEncoder(buf).Encode(res); err != nil {
			putEncodeBuf(buf)
			logger.ErrorContext(req.Context(), "failed to encode JSON response",
				slog.String("pattern", pattern),
				slog.Any("error", err),
			)
			if writeErr := response.Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "an internal error occurred"); writeErr != nil {
				logger.ErrorContext(req.Context(), "failed to write encode error response", slog.Any("error", writeErr))
			}
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(successStatus)
		_, writeErr := w.Write(buf.Bytes())
		putEncodeBuf(buf)
		if writeErr != nil {
			logger.ErrorContext(req.Context(), "failed to write JSON response",
				slog.String("pattern", pattern),
				slog.Any("error", writeErr),
			)
		}
	}), meta)
}

func runAuthorizers(ctx context.Context, authz []Authorizer) error {
	for _, fn := range authz {
		if err := fn(ctx); err != nil {
			var pe *response.ProblemError
			if errors.As(err, &pe) {
				return err
			}
			return response.WrapProblemError(http.StatusForbidden, "FORBIDDEN", "access denied", err)
		}
	}
	return nil
}

func logHandlerError(logger *slog.Logger, ctx context.Context, pattern string, err error) {
	var pe *response.ProblemError
	if !errors.As(err, &pe) {
		logger.ErrorContext(ctx, "typed handler returned error",
			slog.String("pattern", pattern),
			slog.Any("error", err),
		)
	} else if pe.Err != nil {
		logger.ErrorContext(ctx, "typed handler returned problem error",
			slog.String("pattern", pattern),
			slog.Int("status", pe.Problem.Status),
			slog.String("code", pe.Problem.Code),
			slog.Any("error", pe.Err),
		)
	}
}

func validateSupportedRequestType(t reflect.Type) error {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Slice, reflect.Array, reflect.Map,
		reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64,
		reflect.Interface:
		return nil
	default:
		return errors.New("unsupported request type " + t.String())
	}
}

func rejectNilDecoded(inputPtr any) error {
	rv := reflect.ValueOf(inputPtr).Elem()
	switch rv.Kind() {
	case reflect.Ptr, reflect.Slice, reflect.Map, reflect.Interface:
		if rv.IsNil() {
			return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body must not be null")
		}
	}
	return nil
}

func validateInput(inputPtr any) error {
	rv := reflect.ValueOf(inputPtr).Elem()
	switch rv.Kind() {
	case reflect.Ptr, reflect.Slice, reflect.Array, reflect.Map, reflect.Interface:
		return validate.Validate(rv.Interface())
	default:
		return validate.Validate(inputPtr)
	}
}

func decodeJSONBody(w http.ResponseWriter, req *http.Request, maxBytes int64, disallowUnknown bool, dst any) error {
	if req.Body == nil {
		return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body is required")
	}
	req.Body = http.MaxBytesReader(w, req.Body, maxBytes)
	return decodeJSONReader(req.Body, disallowUnknown, dst)
}

func decodeJSONReader(src io.Reader, disallowUnknown bool, dst any) error {
	// Read full bounded payload into a pooled buffer so top-level literal JSON
	// "null" can be rejected consistently for structs, scalars, slices, maps,
	// and pointers (SEC-03) without extra slice-growth allocations.
	buf := getEncodeBuf()
	defer putEncodeBuf(buf)
	if _, err := buf.ReadFrom(src); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return response.NewProblemError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds maximum allowed size")
		}
		return response.WrapProblemError(http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body", err)
	}
	trimmed := bytes.TrimSpace(buf.Bytes())
	if len(trimmed) == 0 {
		return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body must not be empty")
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body must not be null")
	}

	if !disallowUnknown {
		// json.Unmarshal rejects trailing tokens / extra JSON values in a single
		// pass with fewer allocations than json.NewDecoder.
		if err := json.Unmarshal(trimmed, dst); err != nil {
			return response.WrapProblemError(http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body", err)
		}
		return nil
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body must not be empty")
		}
		return response.WrapProblemError(http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body", err)
	}

	// Ensure the payload contains only a single JSON value.
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body must contain a single JSON value")
	}
	return nil
}
