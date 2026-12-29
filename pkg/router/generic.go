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

	"github.com/nagakotesh1994/velsu/pkg/response"
	"github.com/nagakotesh1994/velsu/pkg/validate"
)

// Empty marks a typed handler request or response as having no JSON body.
type Empty struct{}

var emptyType = reflect.TypeOf(Empty{})

// HandlerFunc is a typed request handler invoked by HandleTyped.
type HandlerFunc[Req, Res any] func(ctx context.Context, req Req) (Res, error)

type handlerConfig struct {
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

// WithMCPTool exposes this typed route as an MCP tool when pkg/mcp is registered.
// The tool reuses the route's Req/Res types, JSON decoding options, validation,
// and handler function.
func WithMCPTool(name, description string) HandlerOption {
	return func(cfg *handlerConfig) {
		cfg.mcpEnabled = true
		cfg.mcpName = name
		cfg.mcpDescription = description
	}
}

// HandleTyped registers a strongly typed JSON handler on r for pattern.
// When Req is Empty, request body decoding and validation are skipped.
// Otherwise Req is decoded from JSON and validated via pkg/validate unless WithSkipValidation is set.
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

	successStatus := http.StatusOK
	if cfg.hasStatus {
		successStatus = cfg.status
	} else if resIsEmpty {
		successStatus = http.StatusNoContent
	}

	meta := RouteInfo{
		Summary:            cfg.summary,
		Description:        cfg.description,
		Tags:               cfg.tags,
		OperationID:        cfg.operationID,
		SuccessStatus:      successStatus,
		RequestType:        reqType,
		ResponseType:       resType,
		IsTyped:            true,
		MCPTool:            cfg.mcpEnabled,
		MCPToolName:        cfg.mcpName,
		MCPToolDescription: cfg.mcpDescription,
	}

	if cfg.mcpEnabled {
		disallowUnknown := cfg.disallowUnknownFields
		skipValidation := cfg.skipValidation
		meta.MCPInvoker = func(ctx context.Context, args json.RawMessage) (any, error) {
			var input Req
			if !reqIsEmpty {
				trimmed := bytes.TrimSpace(args)
				if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
					return nil, response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "tool arguments are required")
				}
				if err := decodeJSONReader(bytes.NewReader(trimmed), disallowUnknown, &input); err != nil {
					return nil, err
				}
				if !skipValidation {
					if err := validate.Validate(&input); err != nil {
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
		var input Req
		if !reqIsEmpty {
			if err := decodeJSONBody(w, req, maxBody, cfg.disallowUnknownFields, &input); err != nil {
				if writeErr := response.FromError(w, err); writeErr != nil {
					logger.ErrorContext(req.Context(), "failed to write decode error response", slog.Any("error", writeErr))
				}
				return
			}
			if !cfg.skipValidation {
				if err := validate.Validate(&input); err != nil {
					if writeErr := response.FromError(w, err); writeErr != nil {
						logger.ErrorContext(req.Context(), "failed to write validation error response", slog.Any("error", writeErr))
					}
					return
				}
			}
		}

		res, err := fn(req.Context(), input)
		if err != nil {
			var pe *response.ProblemError
			if !errors.As(err, &pe) {
				logger.ErrorContext(req.Context(), "typed handler returned error",
					slog.String("pattern", pattern),
					slog.Any("error", err),
				)
			} else if pe.Err != nil {
				logger.ErrorContext(req.Context(), "typed handler returned problem error",
					slog.String("pattern", pattern),
					slog.Int("status", pe.Problem.Status),
					slog.String("code", pe.Problem.Code),
					slog.Any("error", pe.Err),
				)
			}
			if writeErr := response.FromError(w, err); writeErr != nil {
				logger.ErrorContext(req.Context(), "failed to write handler error response", slog.Any("error", writeErr))
			}
			return
		}

		if resIsEmpty && successStatus == http.StatusNoContent {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err := response.JSON(w, successStatus, res); err != nil {
			logger.ErrorContext(req.Context(), "failed to write JSON response",
				slog.String("pattern", pattern),
				slog.Any("error", err),
			)
		}
	}), meta)
}

func decodeJSONBody(w http.ResponseWriter, req *http.Request, maxBytes int64, disallowUnknown bool, dst any) error {
	if req.Body == nil {
		return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body is required")
	}
	req.Body = http.MaxBytesReader(w, req.Body, maxBytes)
	return decodeJSONReader(req.Body, disallowUnknown, dst)
}

func decodeJSONReader(src io.Reader, disallowUnknown bool, dst any) error {
	dec := json.NewDecoder(src)
	if disallowUnknown {
		dec.DisallowUnknownFields()
	}

	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return response.NewProblemError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body exceeds maximum allowed size")
		}
		if errors.Is(err, io.EOF) {
			return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body must not be empty")
		}
		return response.WrapProblemError(http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body", err)
	}

	// Ensure the payload contains only a single JSON value.
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return response.NewProblemError(http.StatusBadRequest, "INVALID_JSON", "request body must contain a single JSON value")
	}
	return nil
}
