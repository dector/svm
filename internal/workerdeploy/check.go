package workerdeploy

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"svm/internal/backend"
	"svm/pkg/worker"
)

// Check reports whether an existing, trusted cached worker speaks our protocol.
// It never installs a worker or sends an execution request.
func Check(ctx context.Context, guest backend.Guest, name string, stderr io.Writer) error {
	result, err := run(ctx, guest, name, checkScript, nil, stderr)
	if err != nil {
		return fmt.Errorf("worker cache inspection: %w", err)
	}
	if result == "" {
		return fmt.Errorf("no trusted cached worker found; install a worker first")
	}
	if !strings.HasSuffix(result, "\n") {
		return fmt.Errorf("worker cache inspection: invalid response %q", result)
	}
	paths := strings.Split(strings.TrimSuffix(result, "\n"), "\n")
	// Validate all metadata before launching any guest-supplied path.
	for _, path := range paths {
		parts := strings.Split(path, "/")
		if len(parts) < 5 {
			return fmt.Errorf("worker cache inspection: invalid path %q", path)
		}
		hash := parts[len(parts)-2]
		if len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" {
			return fmt.Errorf("worker cache inspection: invalid hash %q", hash)
		}
		if _, _, err := parseResult("hit\n"+path+"\n", hash); err != nil {
			return fmt.Errorf("worker cache inspection: %w", err)
		}
	}
	var lastErr error
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		transport, err := guest.Open(attempt, name, []string{path}, stderr)
		if err == nil {
			// Connect owns the transport even on failure. Close only closes the
			// transport; no Execute request (and thus no database setup) is sent.
			client, connectErr := worker.Connect(attempt, transport)
			err = connectErr
			if err == nil {
				_ = client.Close()
				cancel()
				return nil
			}
		}
		cancel()
		lastErr = fmt.Errorf("%s: %w", path, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("no compatible cached worker found (tried %d): %w", len(paths), lastErr)
}

// Walk only existing directories. Ancestors must be trusted, and the private
// cache and each candidate must meet the same ownership/mode rules as deployment.
const checkScript = `set -eu
fail() { printf 'worker cache: %s\n' "$*" >&2; exit 1; }
for tool in id stat sha256sum; do
    command -v "$tool" >/dev/null 2>&1 || fail "required tool $tool is missing; install it in the guest"
done
uid=$(id -u) || fail 'cannot determine guest uid'
case "$uid" in ''|*[!0-9]*) fail 'invalid guest uid';; esac
cache=${XDG_CACHE_HOME:-${HOME:?worker cache requires HOME or XDG_CACHE_HOME}/.cache}
case "$cache" in /*) ;; *) fail 'cache path must be absolute';; esac
cr=$(printf '\r')
case "$cache" in *'
'*|*"$cr"*) fail 'cache path must not contain newlines';; esac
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
    if [ ! -e "$dir" ] && [ ! -L "$dir" ]; then exit 0; fi
    check_dir
    case "$rest" in */*) rest=${rest#*/}; [ -n "$rest" ] || fail 'cache path has a trailing slash';; *) rest=;; esac
done
private=yes
for component in svm workers; do
    if [ "$dir" = / ]; then dir=/$component; else dir=$dir/$component; fi
    if [ ! -e "$dir" ] && [ ! -L "$dir" ]; then exit 0; fi
    check_dir
done
workers=$dir
for dir in "$workers"/*; do
    hash=${dir##*/}
    [ "${#hash}" -eq 64 ] || continue
    case "$hash" in *[!0-9a-f]*) continue;; esac
    # A bad candidate must not hide a different compatible worker.
    (
        check_dir
        target=$dir/svm-worker
        [ ! -L "$target" ] || fail 'cached worker must not be a symlink'
        [ -f "$target" ] && [ -x "$target" ] || fail 'cached worker must be a regular executable file'
        info=$(stat -c '%u %a' -- "$target") || fail 'cannot stat cached worker'
        [ "$info" = "$uid 700" ] || fail 'cached worker must be owned by the guest uid with mode 0700'
        actual=$(sha256sum < "$target") || fail 'cannot hash cached worker'
        actual=${actual%% *}
        [ "$actual" = "$hash" ] || fail 'cached worker checksum mismatch'
        printf '%s\n' "$target"
    ) || continue
done
`
