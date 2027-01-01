---
id: installation
title: Installation
---

## Prerequisites

- **Go `1.26` or newer** (core `go.mod` specifies `go 1.26`; GitHub Actions CI runs supported Go **`1.26`** and **`1.27`** with `-race`, live PostgreSQL/MySQL/SQLite services, zero-dep enforcement, and `govulncheck`).
- **No C compiler (CGO) required** for building or running Velsu. Running `go test -race` locally requires GCC/Clang on Windows (CI runs `-race` automatically on Ubuntu).
- **No Docker required.**

## Create a New Project

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
  <TabItem value="bash" label="Linux / macOS (bash)">

```bash
mkdir my-velsu-api && cd my-velsu-api
go mod init example.com/my-velsu-api
go get github.com/nagakotesh1994/velsu@main
```

  </TabItem>
  <TabItem value="ps" label="Windows (PowerShell)">

```powershell
mkdir my-velsu-api
cd my-velsu-api
go mod init example.com/my-velsu-api
go get github.com/nagakotesh1994/velsu@main
```

  </TabItem>
</Tabs>

Continue to [write your first handler](/docs/getting-started/quickstart#2-add-the-handler).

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
