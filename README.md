# file-resource

[![Coverage](https://img.shields.io/badge/coverage-100.0%25-brightgreen)](https://github.com/xtreme-nitin-ravindran/file-resource/actions/workflows/tests.yml)

Watches a single URL-addressable file (`http`/`https`/`ftp`/`ftps`/`sftp`)
and turns "is this file different" into a Concourse version. Two modes answer
that question differently:

* **strict** (default) versions on the full-body content hash — a new
  version fires only when the bytes change.
* **non-strict** versions on the server's `ETag` — cheap change detection
  with no body download, firing on republish even when the bytes are
  identical.

With `skip_download: true` the resource becomes trigger-only: Concourse
versions and triggers without ever pulling the payload into the worker,
leaving the fetch to an out-of-band process.


## Source Configuration

* `url`: *Required.* The http(s) URL of the file to watch.

* `strict`: *Optional. Default `true`.* Version on the content hash (SHA-256
  of the full body). When `true`, `check` sends an unconditional `GET` and
  hashes the body on every check — no `If-None-Match`, no `304` shortcuts.
  When `false`, `check` versions on the `ETag` and downloads no body; if the
  server provides no usable `ETag` (missing, weak `W/`), the resource falls
  back to the content hash.

* `skip_download`: *Optional. Default `false`.* When `true`, `get` never
  places the payload; it writes `metadata.json` only, carrying the decision
  record so an out-of-band process can fetch the file itself. This is the
  super-large-file case: `strict: false` + `skip_download: true`.

* `skip_tls_verify`: *Optional. Default `false`.* Skip TLS verification.
  Applies to every hop of a redirect chain.

* `headers`: *Optional.* A map of extra request headers (e.g. static
  authentication), sent on every hop. Auth-bearing headers are dropped
  across cross-origin redirects.

  ```yaml
  headers:
    Authorization: Bearer ...
  ```

* `timeout_seconds`: *Optional. Default `30`.* Per-request timeout, applied
  independently to each hop of a redirect chain.

* `username` / `password`: *Optional.* Credentials for `ftp`/`ftps`/`sftp`
  auth. FTP and FTPS default to an anonymous login when `username` is unset.

* `sftp_private_key`: *Optional.* Unencrypted PEM private key for `sftp`
  public-key auth (an alternative to `password`).

* `sftp_known_hosts`: *Optional.* Inline `authorized_keys`-format entries
  pinning the SFTP server's host key. When unset the key is not verified and
  a warning is emitted.

### Warnings

The resource warns (to stderr, non-fatal) but never refuses to run:

* `strict: true` with `skip_download: true` — `check` pays the full-body
  cost while `get` places nothing.
* A strict `check` whose `Content-Length` is 100 MiB or more — every check
  re-downloads that much.
* A plain `ftp://` source — credentials and payload travel in cleartext.
* An `sftp://` source without `sftp_known_hosts` — the server key is not
  verified.

## Behavior

### `check`: Is the file different?

The first check seeds a baseline version and fires nothing. Afterwards:

* strict: emits `{kind: hash, value: <sha256>}` when the hash changes.
* non-strict: emits `{kind: etag, value: <etag>}` when the `ETag` changes;
  no body is downloaded (`HEAD` requests, retried as conditional `GET`s when
  the server does not implement `HEAD`). Without a usable `ETag` the hash
  fallback applies. A strong `ETag` is trusted only when it is stable across
  two samples — a server that rotates its `ETag` on every request falls back
  to the hash.

Flipping `strict` between runs flips the version kind once — intended.

`ftp`/`ftps`/`sftp` sources are always hash-only: strict and non-strict both
download and hash, because those transports offer no usable cheap validator
(PRD §13.1).

### `in`: Fetch the file (or don't)

Downloads the file and places it in the destination directory alongside
`metadata.json`, which records what was decided and why (`url`, `kind`,
`value`, `etag`, `last_modified`, `content_length`, `hash`, `strict`,
`skip_download`, `reason`). With `skip_download: true`, only `metadata.json`
is written.

#### Parameters

* `destination`: *Optional. Default `.`.* Directory under the resource's
  destination in which to place the payload and `metadata.json`.

* `filename`: *Optional.* Name of the payload file. Defaults to the last
  path segment of `url`, or `download` if the URL has no basename.

### `out`: No-op

Read-only resource. `put` echoes the input version unchanged and writes
nothing upstream. A bare `put` (no version) emits `{kind: "", value: ""}`
with reason `no version supplied`.

## Examples

`file-resource` is not a built-in Concourse resource type: every pipeline
that uses it must register the image first via a `resource_types:` block
(the `registry-image` base type ships with Concourse):

```yaml
resource_types:
- name: file-resource
  type: registry-image
  source:
    repository: xnitinx/file-resource
    tag: latest
```

### Watch a file, strict

```yaml
resource_types:
- name: file-resource
  type: registry-image
  source:
    repository: xnitinx/file-resource
    tag: latest

resources:
- name: feed
  type: file-resource
  source:
    url: https://example.com/feed.bin

jobs:
- name: ingest-feed
  plan:
  - get: feed
    trigger: true
  - task: process
    config: # ...
```

### Cheap republish trigger (non-strict)

```yaml
resource_types:
- name: file-resource
  type: registry-image
  source:
    repository: xnitinx/file-resource
    tag: latest

resources:
- name: republished
  type: file-resource
  source:
    url: https://example.com/feed.bin
    strict: false
```

### Trigger-only for a huge file

```yaml
resource_types:
- name: file-resource
  type: registry-image
  source:
    repository: xnitinx/file-resource
    tag: latest

resources:
- name: huge-feed
  type: file-resource
  source:
    url: https://example.com/huge.bin
    strict: false
    skip_download: true

jobs:
- name: notify-out-of-band-fetch
  plan:
  - get: huge-feed
    trigger: true
```

## Development

### Prerequisites

* Go 1.25 or later.
* Docker, to build the resource image.

### Running the tests

```sh
go test ./...                                          # full Ginkgo suite
go test ./resource -ginkgo.focus 'check' -ginkgo.v     # one area, verbose
```

### Building the image

```sh
docker build -t xnitinx/file-resource .
```

The image publishes `/opt/resource/{check,in,out}` — one binary, symlinked,
dispatching on how it is invoked.

### Publishing to Docker Hub

On every push to `main` (after lint, build, and tests pass), the
`Publish Docker image` job pushes `xnitinx/file-resource` as `latest` plus a
short-SHA tag. It needs two repository secrets:

- `DOCKERHUB_USERNAME` — the `xnitinx` Docker Hub account.
- `DOCKERHUB_TOKEN` — a Docker Hub access token (not the account password).

```sh
gh secret set DOCKERHUB_USERNAME --body xnitinx
gh secret set DOCKERHUB_TOKEN     --body <access-token>
```

### Contributing

Please make all pull requests to the `main` branch and ensure tests pass
locally.

### Branch protection

`main` is protected; all changes land through pull requests. Configure the
repository settings as follows:

- Require a pull request before merging (no direct pushes to `main`).
- Require status checks to pass before merging:
  - `Lint`
  - `Build Docker image`
  - `Tests`
- Block force pushes and branch deletion.

The workflow runs all three checks on every PR and on every push to
`main`, so the required-check names match the workflow's job names exactly.
