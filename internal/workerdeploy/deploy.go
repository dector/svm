// Package workerdeploy installs and connects to a per-user guest worker.
package workerdeploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"

	"svm/internal/backend"
	"svm/internal/workerassets"
	"svm/pkg/worker"
)

// Connect reuses or installs the embedded worker and starts a single session.
// ctx must remain valid for the entire session, not just installation.
func Connect(ctx context.Context, guest backend.Guest, name string, stderr io.Writer) (*worker.Client, error) {
	metadata, err := run(ctx, guest, name, inspectScript, nil, stderr)
	if err != nil {
		return nil, fmt.Errorf("worker inspect: %w", err)
	}
	fields := strings.Split(metadata, "\n")
	if len(fields) != 3 || fields[2] != "" || fields[0] != "Linux" {
		return nil, fmt.Errorf("worker inspect: unsupported or invalid guest platform %q", metadata)
	}
	var arch string
	switch fields[1] {
	case "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	default:
		return nil, fmt.Errorf("worker inspect: unsupported Linux architecture %q", fields[1])
	}
	data, err := workerassets.Lookup("linux", arch)
	if err != nil {
		return nil, fmt.Errorf("worker source: %w", err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("worker source: embedded Linux/%s worker is empty; regenerate worker assets", arch)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	result, err := run(ctx, guest, name, prepareScript+probeScript, nil, stderr, hash)
	if err != nil {
		return nil, fmt.Errorf("worker cache: %w", err)
	}
	status, path, err := parseResult(result, hash)
	if err != nil {
		return nil, fmt.Errorf("worker cache: %w", err)
	}
	if status == "miss" {
		result, err = run(ctx, guest, name, prepareScript+uploadScript, bytes.NewReader(data), stderr, hash)
		if err != nil {
			return nil, fmt.Errorf("worker upload: %w", err)
		}
		uploadStatus, uploadPath, err := parseResult(result, hash)
		if err != nil {
			return nil, fmt.Errorf("worker upload: %w", err)
		}
		if uploadStatus != "hit" || uploadPath != path {
			return nil, fmt.Errorf("worker upload: inconsistent cache response")
		}
	}
	transport, err := guest.Open(ctx, name, []string{path}, stderr)
	if err != nil {
		return nil, fmt.Errorf("worker launch: %w", err)
	}
	client, err := worker.Connect(ctx, transport)
	if err != nil {
		return nil, fmt.Errorf("worker handshake: %w", err)
	}
	return client, nil
}

// Metadata is deliberately bounded even when a guest command misbehaves.
type boundedOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	const limit = 8192
	n := len(p)
	if len(p) > limit-b.buffer.Len() {
		b.overflow = true
		p = p[:limit-b.buffer.Len()]
	}
	_, _ = b.buffer.Write(p)
	// Discard excess so a backend cannot deadlock on an undrained pipe.
	return n, nil
}

func run(ctx context.Context, guest backend.Guest, name, script string, stdin io.Reader, stderr io.Writer, args ...string) (string, error) {
	var output, diagnostics boundedOutput
	var errorOutput io.Writer = &diagnostics
	if stderr != nil {
		errorOutput = io.MultiWriter(&diagnostics, stderr)
	}
	argv := append([]string{"/bin/sh", "-c", script, "svm-worker-deploy"}, args...)
	err := guest.Exec(ctx, name, argv, backend.Streams{Stdin: stdin, Stdout: &output, Stderr: errorOutput})
	if output.overflow {
		return "", fmt.Errorf("guest metadata exceeds 8192 bytes")
	}
	if err != nil {
		if detail := strings.TrimSpace(diagnostics.buffer.String()); detail != "" {
			return "", fmt.Errorf("%w: %s", err, detail)
		}
		return "", err
	}
	return output.buffer.String(), nil
}

func parseResult(result, hash string) (string, string, error) {
	parts := strings.Split(result, "\n")
	if len(parts) != 3 || parts[2] != "" || (parts[0] != "hit" && parts[0] != "miss") {
		return "", "", fmt.Errorf("invalid cache response %q", result)
	}
	path := parts[1]
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\x00\r") ||
		!strings.HasSuffix(path, "/svm/workers/"+hash+"/svm-worker") {
		return "", "", fmt.Errorf("invalid cache path %q", path)
	}
	for _, component := range strings.Split(path[1:], "/") {
		if component == "" || component == "." || component == ".." {
			return "", "", fmt.Errorf("invalid cache path %q", path)
		}
	}
	return parts[0], path, nil
}

const inspectScript = `set -eu
command -v uname >/dev/null 2>&1 || { printf '%s\n' 'worker inspect: install uname in the guest' >&2; exit 1; }
uname -s
uname -m
`

// All paths are resolved inside the guest. Only the hexadecimal content hash is
// supplied as a positional argument; no guest path is interpolated into shell.
const prepareScript = `set -eu
umask 077
fail() { printf 'worker cache: %s\n' "$*" >&2; exit 1; }
for tool in id stat mkdir sha256sum; do
    command -v "$tool" >/dev/null 2>&1 || fail "required tool $tool is missing; install it in the guest"
done
hash=${1-}
[ "${#hash}" -eq 64 ] || fail 'invalid worker hash'
case "$hash" in *[!0-9a-f]*) fail 'invalid worker hash';; esac
uid=$(id -u) || fail 'cannot determine guest uid'
case "$uid" in ''|*[!0-9]*) fail 'invalid guest uid';; esac
cache=${XDG_CACHE_HOME:-${HOME:?worker cache requires HOME or XDG_CACHE_HOME}/.cache}
case "$cache" in /*) ;; *) fail 'cache path must be absolute';; esac
cr=$(printf '\r')
case "$cache" in *'
'*|*"$cr"*) fail 'cache path must not contain newlines';; esac
# Check ancestors before descending: root and this uid are trusted, never
# another uid or a group/world-writable directory, even with the sticky bit.
check_dir() {
    [ ! -L "$dir" ] || fail "symlink directory rejected: $dir"
    [ -d "$dir" ] || fail "not a directory: $dir"
    info=$(stat -c '%u %a' -- "$dir") || fail "cannot stat directory: $dir"
    owner=${info%% *}
    mode=${info#* }
    case "$owner" in "$uid"|0) ;; *) fail "directory has an untrusted owner: $dir";; esac
    case "$mode" in ''|*[!0-7]*) fail "invalid directory mode: $dir";; esac
    [ "$((0$mode & 0022))" -eq 0 ] || fail "directory is group/world writable: $dir"
    if [ "$private" = yes ]; then
        [ "$owner" = "$uid" ] && [ "$mode" = 700 ] || fail "directory must be owned by the guest uid with mode 0700: $dir"
    fi
}
dir=/
private=no
check_dir
rest=${cache#/}
while [ -n "$rest" ]; do
    component=${rest%%/*}
    case "$component" in ''|.|..) fail 'cache path has an empty, dot, or dot-dot component';; esac
    if [ "$dir" = / ]; then dir=/$component; else dir=$dir/$component; fi
    if [ ! -e "$dir" ] && [ ! -L "$dir" ]; then
        mkdir -m 700 -- "$dir" 2>/dev/null || [ -d "$dir" ] || fail "cannot create cache directory: $dir"
    fi
    check_dir
    case "$rest" in */*) rest=${rest#*/}; [ -n "$rest" ] || fail 'cache path has a trailing slash';; *) rest=;; esac
done
private=yes
for component in svm workers "$hash"; do
    if [ "$dir" = / ]; then dir=/$component; else dir=$dir/$component; fi
    if [ ! -e "$dir" ] && [ ! -L "$dir" ]; then
        mkdir -m 700 -- "$dir" 2>/dev/null || [ -d "$dir" ] || fail "cannot create private directory: $dir"
    fi
    check_dir
done
target=$dir/svm-worker
[ ! -L "$target" ] || fail 'cached worker must not be a symlink'
if [ -e "$target" ]; then
    [ -f "$target" ] || fail 'cached worker must be a regular file'
fi
`

const probeScript = `status=miss
if [ -f "$target" ] && [ -x "$target" ]; then
    info=$(stat -c '%u %a' -- "$target") || fail 'cannot stat cached worker'
    if [ "$info" = "$uid 700" ]; then
        actual=$(sha256sum < "$target") || fail 'cannot hash cached worker'
        actual=${actual%% *}
        [ "$actual" != "$hash" ] || status=hit
    fi
fi
printf '%s\n%s\n' "$status" "$target"
`

const uploadScript = `for tool in mktemp cat chmod mv rm; do
    command -v "$tool" >/dev/null 2>&1 || fail "required tool $tool is missing; install it in the guest"
done
tmp=$(mktemp "$dir/.upload.XXXXXXXXXX") || fail 'cannot create private upload file'
trap 'rm -f -- "$tmp"' 0
trap 'exit 1' HUP INT TERM
cat > "$tmp" || fail 'cannot write worker upload'
actual=$(sha256sum < "$tmp") || fail 'cannot hash worker upload'
actual=${actual%% *}
[ "$actual" = "$hash" ] || fail 'uploaded worker checksum mismatch'
chmod 700 -- "$tmp" || fail 'cannot make uploaded worker executable'
mv -f -- "$tmp" "$target" || fail 'cannot atomically publish worker'
printf 'hit\n%s\n' "$target"
`
