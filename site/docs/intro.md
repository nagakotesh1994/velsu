---
id: intro
title: Build an API with Velsu
sidebar_label: Overview
description: Learn how a Go handler validates JSON, returns errors and generates OpenAPI documentation.
---

import Link from '@docusaurus/Link';
import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<div className="docs-lead">Write a Go function. Velsu reads the JSON, checks your input and sends the response using Go’s standard HTTP server.</div>

<div className="docs-actions">
<Link className="docs-start" to="/docs/getting-started/quickstart">Build your first API <span aria-hidden="true">→</span></Link>
<Link to="/docs/getting-started/installation">Install Velsu</Link>
</div>

## How a request works

This endpoint greets someone by name. Switch tabs to see what happens when the name is valid, too short, or missing from the JSON.

<div className="endpoint"><b>POST</b> /greet</div>

<Tabs>
<TabItem value="go" label="Go handler">

```go
type Input struct {
    Name string `json:"name" validate:"required,min=2"`
}

type Reply struct {
    Message string `json:"message"`
}

func greet(ctx context.Context, in Input) (Reply, error) {
    return Reply{Message: "Hello, " + in.Name + "!"}, nil
}
```

Register the function inside `main` with `velsu.Handle(app, "POST /greet", greet)`. The [quickstart](/docs/getting-started/quickstart) includes the imports and server setup.

</TabItem>
<TabItem value="ok" label="200 OK">

```json title="Request body"
{"name": "Mira"}
```

```json title="Response body"
{"message": "Hello, Mira!"}
```

Velsu decodes the body into `Input`. The name passes both rules, so Velsu calls `greet` and encodes the returned `Reply` as JSON.

</TabItem>
<TabItem value="invalid" label="422 Invalid input">

```json title="Request body"
{"name": "M"}
```

```json title="Response excerpt"
{
  "code": "VALIDATION_ERROR",
  "errors": [
    {"field": "name", "rule": "min", "message": "name must be at least 2 characters"}
  ]
}
```

The name is too short. Send `{}` instead and the `required` rule fails. In both cases the handler never runs.

</TabItem>
</Tabs>

## Choose your next step

<div className="docs-paths">
{[
  ['01', 'Organize routes', 'Group endpoints and add middleware.', 'tutorials/routing-middleware-errors'],
  ['02', 'Validate requests', 'Check nested fields and return useful errors.', 'tutorials/validation-and-openapi'],
  ['03', 'Publish an OpenAPI spec', 'Generate a schema and browse your routes.', 'guides/openapi'],
  ['04', 'Expose an MCP tool', 'Reuse a Go handler in an AI client.', 'tutorials/mcp-tools'],
  ['05', 'Stream live updates', 'Send events as work progresses.', 'tutorials/sse-streaming'],
  ['06', 'Run migrations', 'Create and roll back a database change.', 'tutorials/migrations-and-cli'],
].map(([n, title, description, path]) => (
<Link key={path} to={'/docs/' + path}><small>{n}</small><strong>{title} ↗</strong><span>{description}</span></Link>
))}
</div>

Velsu is pre-release software. Before updating an existing service, check the [upgrade notes](/docs/upgrade-notes).
