---
id: installation
title: Installation
---

## Prerequisites

- **Go `1.24` or newer** (core `go.mod` currently specifies `go 1.24` for compatibility; GitHub Actions CI runs supported Go **`1.26`** and **`1.27`** with `-race` across core and `integrations/*`).
- **No C compiler (CGO) required** for building or running Velsu. Running `go test -race` locally requires GCC/Clang on Windows (CI runs `-race` automatically on Ubuntu).
- **No Docker required.**

:::note Go Version Note
Go `1.24` reached end-of-life in February 2026. The module currently keeps `go 1.24` in `go.mod` to avoid silently breaking older callers, while CI tests supported `1.26` and `1.27`. Bumping the minimum declaration in `go.mod` is tracked on the [Roadmap](/docs/roadmap).
:::

## Create a New Project

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
  <TabItem value="bash" label="Linux / macOS (bash)">

```bash
mkdir my-velsu-api && cd my-velsu-api
go mod init example.com/my-velsu-api
go get github.com/nagakotesh1994/velsu
```

  </TabItem>
  <TabItem value="ps" label="Windows (PowerShell)">

```powershell
New-Item -ItemType Directory -Path my-velsu-api | Set-Location
go mod init example.com/my-velsu-api
go get github.com/nagakotesh1994/velsu
```

  </TabItem>
</Tabs>

## Verify Zero External Dependencies

After running `go get github.com/nagakotesh1994/velsu`, your app's `go.mod` only adds Velsu itself—no transitive framework bloat.

## Clone Velsu Locally to Run Examples

```bash
git clone https://github.com/nagakotesh1994/velsu.git
cd velsu
go vet ./...
go test -cover ./...
go build ./...
go run ./examples/basic
```
