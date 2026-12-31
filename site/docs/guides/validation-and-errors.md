---
id: validation-and-errors
title: Validation and errors
---

Put rules on the Go fields that receive JSON. Velsu checks them before calling your handler and returns HTTP 422 when a rule fails.

## Validate an item

Use this type as the request argument of a [typed handler](/docs/guides/typed-handlers).

```go
type CreateItemRequest struct {
    Name     string `json:"name" validate:"required,min=2"`
    Category string `json:"category" validate:"oneof=tool weapon relic"`
}
```

```json title="Accepted input"
{"name": "Hammer", "category": "tool"}
```

```json title="Two validation errors"
{"name": "H", "category": "hardware"}
```

The second request fails both `min` and `oneof`. A form can use each [error field](#rfc-9457-problem-details-responses) to show the message beside the corresponding input.

## Supported `validate` Rules

| Rule | Supported Types | Behavior |
| --- | --- | --- |
| `required` | Any | Rejects zero values, whitespace-only strings, nil pointers/interfaces, empty slices/maps/arrays |
| `omitempty` | Any | Skips remaining rules when empty/zero |
| `min=<n>` | `string`, `slice`, `array`, `map`, `int*`, `uint*`, `float*` | Unicode rune count (`string`), length (`slice`/`array`/`map`), or exact numeric lower bound (`int64`/`uint64` — no `float64` precision loss) |
| `max=<n>` | Same as `min` | Exact upper bound |
| `oneof=<a b c>` | `string`, `int*`, `uint*`, `float*` | Space-separated choices. Numeric fields compare by value, so `1.0` matches `1` on a float field. |
| `email` | `string` | Validates via `net/mail.ParseAddress`, requiring exact match and a domain containing `.` |
| `url` | `string` | Requires `http` or `https` scheme and non-empty host |

## Recursive Support & Registration-Time Checks

- Recursively validates **structs, embedded anonymous structs, pointers, slices, arrays, and maps** (with deterministic sorted map keys for reproducible error order) and guards against pointer cycles.
- `validate.CompileType(t)` runs automatically at `velsu.Handle` registration time (unless `WithSkipValidation()` is set) and **panics loudly** on unknown rules, malformed bounds (like `min=1.5` on `int64`), or incompatible types (like `email` on `int`).

## RFC 9457 Problem Details Responses

Validation failures return **HTTP `422 Unprocessable Entity`**:

```json
{
  "title": "Unprocessable Entity",
  "status": 422,
  "code": "VALIDATION_ERROR",
  "detail": "request validation failed",
  "errors": [
    { "field": "name", "rule": "min", "message": "name must be at least 2 characters" },
    { "field": "category", "rule": "oneof", "message": "category must be one of [tool, weapon, relic]" }
  ]
}
```

## Returning Errors from Typed Handlers

```go
// Client-facing domain error
return ItemRes{}, response.NewProblemError(http.StatusNotFound, "ITEM_NOT_FOUND", "item not found")

// Wrap an internal cause for slog logging without exposing it to the client
return ItemRes{}, response.WrapProblemError(http.StatusServiceUnavailable, "DB_DOWN", "service unavailable", err)
```

Any plain Go `error` that is not a `*response.ProblemError` is logged internally via `log/slog` and sanitized to `500 INTERNAL_ERROR` (`"an internal error occurred"`).
