# Routing verification

This local comparison uses Go 1.27.5 on Windows amd64. The baseline is commit `7397d89`. These measurements are specific to this machine, compiler and workload. They are not production latency estimates.

## Previous and updated Velsu

Earlier baseline comparison (median of 10 runs per build, alternating build order on the same logical CPU, `-cpu=1 -benchtime=350ms -benchmem`) against commit `7397d89`:

| Benchmark | Previous ns/op | After metadata cache ns/op | Previous allocs | After metadata cache allocs |
| --- | ---: | ---: | ---: | ---: |
| VelsuStatic | 658 | 673.4 | 10 | 10 |
| VelsuTypedJSONPost | 6094 | 5085.5 | 39 | 36 |

Follow-up comparison after pooling the bounded JSON request/response buffer, switching the permissive JSON path to `json.Unmarshal`, skipping `url.ParseQuery` when `RawQuery` is empty, and pre-stripping the HTTP method from the canonical route path published to `middleware.SetRoutePattern` (median of 5 runs, `-cpu=1 -benchtime=350ms -benchmem`, same machine/Go version):

| Benchmark | Median ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| StdMuxStatic | 626.0 | 1024 | 10 |
| VelsuStatic | 678.3 | 1024 | 10 |
| StdMuxPathParam | 1433 | 1200 | 14 |
| VelsuPathParam | 1457 | 1200 | 14 |
| StdMuxJSONPost | 4121 | 6841 | 29 |
| VelsuTypedJSONPost | 4494 | 6569 | 27 |

Compared with commit `7397d89`, `VelsuTypedJSONPost` dropped from **6,094 ns / 39 allocs** to **4,494 ns / 27 allocs** (-26.3% latency, -30.8% allocations), using 2 fewer allocations and 272 B/op less than the raw `StdMuxJSONPost` baseline while performing body size limiting, null/trailing-JSON rejection, struct validation, and buffered RFC 9457 error encoding. Note that `VelsuStatic` and `VelsuPathParam` include `httptest.NewRecorder()` overhead inside the loop. The separate static-dispatch gap vs Gin/Echo remains open (ServeMux matcher replacement is not yet attempted).

To repeat, run this command on each checkout with the same Go version and machine load.

```sh
go test ./pkg/router -run '^$' -bench 'Velsu(Static|TypedJSONPost)$' -benchmem -cpu=1 -count=10 -benchtime=350ms
go test . -run '^$' -bench BenchmarkTypedRoutes -benchmem -cpu=1 -count=10 -benchtime=350ms
```

The second benchmark exists in the updated checkout. It compares the same handler registered by method helper and by `Handle`. Both used 13 allocations on GET and 26 on POST, including the recorder. Timing varied between runs. These helpers build a method pattern once during registration.

## Separate dispatch comparison

A temporary external Go module compared a single GET route, a reused request and a minimal response writer returning 204. The parameter case also read and checked a single path value. No application middleware, JSON, validation, database or network traffic was included. Medians of seven 200 ms runs with one Go CPU follow.

| Router | Static ns/op | Parameter ns/op | Static / parameter allocations |
| --- | ---: | ---: | ---: |
| Echo v4.16.6 | 43.19 | 53.31 | 0 / 0 |
| Gin v1.13.0 | 46.44 | 51.56 | 0 / 0 |
| Go ServeMux | 100.4 | 165.1 | 0 / 1 |
| Velsu | 114.8 | 170.6 | 0 / 1 |
| Chi v5.5.0 | 350 | 631 | 2 / 4 |

The two tables use different response writers and workloads. Compare rows within each table only. This narrow test does not rank whole frameworks. Replacing the matcher would require separate compatibility tests for method handling, redirects, escaped paths, authorization and telemetry.

## Compiled validation

Using the same five-field product benchmark on `fb318cf` and the updated validator, median time fell from 532 to 323 ns/op. Allocations fell from 216 bytes in three allocations to zero. This measures successful validation after type compilation, excluding HTTP dispatch and JSON decoding.

Both binaries ran on one pinned CPU with Go 1.27.5 on Windows amd64. Eight pairs alternated execution order. To repeat the workload, use the same `pkg/validate/validate_bench_test.go` in both checkouts and run:

```sh
go test ./pkg/validate -run '^$' -bench CompiledValidation -benchmem -cpu 1 -benchtime 400ms -count 8
```

## Verification scope

- Standard Go build, vet and tests, including validation, malformed input, route metadata and authorization regression cases.
- Race detector on Linux using WSL for all core test packages. MCP SDK and disposable MySQL, PostgreSQL and SQLite integration tests ran separately on Windows.
- Go vulnerability scan including tests on the root and both integration modules. No reachable findings. The MCP SDK module graph contained an advisory outside the scanned call paths.
- The documentation site has separate Node dependencies. See [site maintenance notes](../site/README.md) for the compatibility packages and audit procedure. Neither the tests nor the dependency scans establish absence of vulnerabilities.
