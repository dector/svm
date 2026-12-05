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
- `internal/backend`: existing VM management adapters. Later these can deploy and
  launch a worker, or supply an SSH-based executor.

The guest module depends on the shared packages in the main module through a
local `replace svm => ..`. The main module does not depend on the guest module.
Build each module separately; no workspace is required.

## Initial operation

`Executor.Execute` currently accepts an argv vector and returns buffered stdout,
stderr, and an exit code. Execution is direct: shell metacharacters have no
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

Deployment is not implemented yet. A backend can detect the guest platform,
copy a compatible worker binary from the host, then launch it. Host and guest
may require different OS/architecture builds. Launching and uploading are not
responsibilities of the protocol client.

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
- Current output and JSON messages are buffered/unbounded. This initial protocol
  assumes a trusted local guest connection and bounded command output; resource
  limits and streaming are needed before supporting untrusted peers or large output.
- No interactive commands, request multiplexing, installation, OS detection,
  package adapters, REPL, or CLI command are included in this foundation.

## Building

From the repository root:

```sh
go build ./...
(cd worker && go build -o /tmp/svm-worker ./cmd/svm-worker)
```

Run the worker with protocol traffic on stdin/stdout. It is not a user-facing
shell. Consumers should depend on `execution.Executor`, not directly on the
worker implementation, wherever worker-specific connection setup is unnecessary.
