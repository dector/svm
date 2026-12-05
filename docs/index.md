# SVM configuration architecture

## Goals

`svm config [name]` will provide a local REPL for configuring a guest VM.
VM backend selection and guest OS differences should not leak into REPL syntax.
The REPL itself is not implemented yet.

There are two independent kinds of portability:

- Backend adapters handle VM lifecycle, deployment, and guest connections.
- Guest execution implementations handle OS-specific configuration behavior.

A guest worker is the first execution implementation, not a requirement of the
REPL. A future direct-SSH interpreter can implement the same execution interface
without installing a worker.

## Boundaries

```text
REPL input
  -> interpreter (syntax -> execution requests)
  -> execution.Executor
       -> worker.Client -> protocol -> guest worker -> guest commands
       -> future SSH interpreter -> guest commands
```

- `pkg/execution`: worker-independent requests, results, and `Executor` interface.
  No JSON messages, worker versions, backend handles, or REPL parsing belong here.
- `pkg/worker`: client API, connection ownership, handshake, and exchanges.
- `pkg/worker/protocol`: wire messages and codec boundary shared by both endpoints.
- `worker/`: separate Go module containing the guest executable and server.
- `internal/backend`: VM management adapters and the optional `Guest` capability
  for non-terminal command execution and persistent process connections.
- `internal/workerdeploy`: inspect the guest, select a packaged worker, ensure a
  valid cached executable, launch it, and connect the protocol client.
- `internal/workerassets`: embedded Linux worker binaries and their build generator.

Deployment is not part of `execution.Executor`. A future SSH-only executor can
skip worker deployment entirely.

The guest module depends on the shared packages in the main module through a
local `replace svm => ..`. The main module does not depend on the guest module.
Build each module separately; no workspace is required.

## Initial operation

`Executor.Execute` currently accepts an argv vector and returns buffered stdout,
stderr, and an exit code. Combined stdout/stderr capture is limited to 16 MiB
per operation. Exceeding the limit cancels the command and returns an operation
error; the session remains usable. No partial output is returned on that error.
Cancellation stops the direct child, not necessarily every descendant.
Execution is direct: shell metacharacters have no
special meaning unless the caller explicitly invokes a shell. Command stdin is
closed. A nonzero command exit is a result, not a transport failure. Failure to
launch a command is an operation error.

This is a low-level starting point, not yet portable package management.
Portable operations such as “ensure package installed” should be modeled in the
execution contract, with OS-specific implementations underneath it. Package
name mappings, service managers, privilege policy, and desired-state semantics
remain design work. Do not put apt/dnf selection into the REPL.

## Connection and deployment

`worker.Connect(ctx, transport)` accepts an already-open `io.ReadWriteCloser`.
The caller must supply a transport whose Close interrupts pending reads/writes.
The client owns and closes it, including when connection setup fails.

The intended first transport is a backend-launched process with stdin/stdout
pipes and **no PTY**. Keep stderr separate for diagnostics. No network listener,
permanent daemon, or additional authentication protocol is needed for this path;
access control comes from the backend connection.

`workerdeploy.Connect(ctx, guest, name, stderr)` is the deployment entry point.
It inspects the guest with non-interactive commands, selects a packaged Linux
`amd64` or `arm64` worker, ensures the cached executable exists, opens a process
connection, and performs the protocol handshake. The context must remain valid
for the whole session. Close the returned client when finished.

The guest and host need not share an architecture. Workers are built with
`CGO_ENABLED=0`, so they do not depend on the guest's glibc or musl installation.
The configured guest execution identity is preserved: there is no sudo, user
creation, or privilege escalation. An image configured to run as root still
executes as root.

The smolvm adapter uses `machine exec -i --stream` without `-t`. Stderr remains
separate from stdout. Closing the transport closes its local pipes and reaps
the local backend process with a bounded grace period. This does not guarantee
termination of a remote command or its descendants.

Worker deployment is available as an internal API; no CLI or REPL invokes it yet.

### Guest cache

The executable lives at:

```text
${XDG_CACHE_HOME:-$HOME/.cache}/svm/workers/<sha256>/svm-worker
```

The hash identifies the exact binary, not just its protocol version. Each
connection checks its ownership, executable permissions, and checksum before
reuse. A cache miss uploads through stdin into a private temporary file, verifies
its checksum, sets mode `0700`, then atomically renames it into place. Parallel
sessions can reuse the same content without replacing a running executable with
a different build.

Cache paths must be absolute, without symlink components, dot components, or
newlines. Ancestors must belong to root or the execution uid and must not be
group/world writable. SVM's own cache directories require ownership by that uid
and mode `0700`. Consequently a cache beneath `/tmp` is rejected even when the
sticky bit is set. This protects against other guest users, not a malicious
process with the same uid or root. Old cache entries are not cleaned up yet.

The initial Linux deployment scripts require `/bin/sh`, `uname`, `id`, `stat`
(with `-c`), `mkdir`, `sha256sum`, and, for uploads, `mktemp`, `cat`, `chmod`, `mv`,
and `rm`. Missing tools or unsafe cache permissions fail explicitly; the host
does not install tools or change existing directory permissions automatically.

The streaming behavior was checked against upstream smolvm v1.24.0's
[CLI dispatch](https://github.com/smol-machines/smolvm/blob/v1.24.0/src/cli/machine.rs)
and [interactive client](https://github.com/smol-machines/smolvm/blob/v1.24.0/src/agent/client.rs).
`-i` selects the byte-stream path; it does not allocate a terminal, and takes
precedence over `--stream`. This source check is not a live VM deployment check.

## Protocol v1

Protocol versions are integers, independent of application release versions.
There is no backwards compatibility or version fallback yet.

1. Worker sends `{"type":"hello","max_protocol_version":1}`.
2. Client requires the advertised maximum to equal its own protocol version.
3. Client sends `{"type":"accept","protocol_version":1}`.
4. Worker validates the version and sends
   `{"type":"ready","protocol_version":1}`.
5. Client and worker exchange one execute request and result/error at a time.

A mismatch fails connection setup and closes the transport. Advertising a
higher maximum is also a mismatch, even if a future worker supports older
versions. Neither endpoint can execute commands before a successful handshake.

Messages currently use newline-delimited JSON on stdout; diagnostics must never
share that stream. Serialization is behind `protocol.Codec`. A later protobuf
codec should not change the execution interface or the public client methods.
Both endpoints will need updating for that wire migration. Preserve a mutually
readable bootstrap or introduce explicit framing/codec negotiation when changing
encoding: a version field alone cannot make JSON and protobuf understand one
another.

## Lifetime, errors, and limitations

- One session serves sequential operations; concurrent client calls serialize.
- An operation error from the worker leaves the connection usable.
- A transport/protocol error closes the session; there is no automatic retry.
- Cancelling an active client exchange closes the entire connection. Cancelling
  a call still waiting for its turn does not interrupt another call.
- Connection loss does not prove that the remote operation stopped. Do not retry
  mutations blindly. Remote cancellation acknowledgements and reconnectable
  operation IDs are future work.
- Closing an idle client produces EOF and lets the worker exit. A running
  command is not guaranteed to stop immediately on disconnect. The launcher
  must manage process lifetime; worker termination signals cancel its command.
- The worker executes with its launching user's privileges. No implicit sudo.
- Command output is buffered with a combined 16 MiB capture limit; JSON messages
  themselves are not size-limited. Serialization and decoding can allocate more
  memory than the raw output budget. This initial protocol assumes a trusted
  guest connection; message limits and streaming remain future work.
- The executable uses pollable copies of its protocol descriptors so signal
  cancellation closes both directions, including a blocked stdout write.
- No interactive commands, request multiplexing, package adapters, REPL, or
  configuration CLI command are included yet.

## Building

From the repository root:

```sh
make build       # Generate both Linux workers, then build bin/svm.
make generate    # Refresh the embedded workers without building the host.
go build ./...   # Compile only; does not regenerate worker binaries.
(cd worker && go build -o /tmp/svm-worker ./cmd/svm-worker)
```

Workers target baseline amd64 v1 and arm64 v8.0 CPUs rather than inheriting
host-specific CPU build settings. The host explicitly retains the embedded
assets even before the configuration CLI is wired in.

Generated worker binaries are ignored by Git. A clean checkout still compiles,
but deployment returns an actionable error if the requested worker was not
packaged. Regenerate after changing guest code or shared protocol types. Future
release builds must use `make build`, not a bare `go build`.

Run the worker with protocol traffic on stdin/stdout. It is not a user-facing
shell. Consumers should depend on `execution.Executor`, not directly on the
worker implementation, wherever worker-specific connection setup is unnecessary.
