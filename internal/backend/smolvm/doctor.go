package smolvm

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The streaming transport was verified against smolvm v1.24.0.
const minimumVersion = "1.24.0"

var releaseVersion = regexp.MustCompile(`^smolvm\s+v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(\+[0-9A-Za-z.-]+)?$`)

func (Backend) CheckVersion(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	output, err := doctorOutput(ctx, "--version")
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(output)
	match := releaseVersion.FindStringSubmatch(version)
	if match == nil {
		return version, fmt.Errorf("cannot verify release version %q; requires smolvm >= %s", version, minimumVersion)
	}
	var parts [3]uint64
	for i := range parts {
		parts[i], err = strconv.ParseUint(match[i+1], 10, 64)
		if err != nil {
			return version, fmt.Errorf("invalid smolvm version %q", version)
		}
	}
	if parts[0] < 1 || (parts[0] == 1 && parts[1] < 24) {
		return version, fmt.Errorf("%s is too old; requires smolvm >= %s", version, minimumVersion)
	}
	for _, check := range []struct {
		args  []string
		flags []string
	}{
		{[]string{"machine", "ls", "--help"}, []string{"--json"}},
		{[]string{"machine", "exec", "--help"}, []string{"--name", "--interactive", "--stream"}},
	} {
		help, err := doctorOutput(ctx, check.args...)
		if err != nil {
			return version, err
		}
		// Match whole option tokens, not prefixes such as --stream-format.
		tokens := strings.FieldsFunc(help, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == ',' || r == '=' })
		for _, flag := range check.flags {
			found := false
			for _, token := range tokens {
				if token == flag {
					found = true
					break
				}
			}
			if !found {
				return version, fmt.Errorf("%s lacks required %s capability for %s", version, flag, strings.Join(check.args[:2], " "))
			}
		}
	}
	return version, nil
}

func doctorOutput(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "smolvm", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return "", operationError(ctx, err, stderr.String())
	}
	return string(output), nil
}
