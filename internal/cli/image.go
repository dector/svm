package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

// verifyImage checks registry access to the manifest without downloading layers.
func verifyImage(ctx context.Context, image string) error {
	invalid := func(cause error) error {
		return &commandError{
			message: fmt.Sprintf("Invalid registry image %q.", image),
			hint:    "Use a registry image such as `alpine:latest` or `ghcr.io/owner/image:tag`, not a path, archive, or URL.",
			detail:  cause.Error(),
			cause:   cause,
		}
	}

	lower := strings.ToLower(image)
	if image == "" || image == "-" || strings.TrimSpace(image) != image ||
		strings.HasPrefix(image, "/") || strings.HasPrefix(image, "./") ||
		strings.HasPrefix(image, "../") || strings.HasPrefix(image, "~") ||
		strings.ContainsAny(image, "\\") || strings.Contains(image, "://") ||
		(len(image) >= 3 && image[1] == ':' && image[2] == '/') {
		return invalid(errors.New("Only registry image references are supported"))
	}
	for _, prefix := range []string{"docker-archive:", "oci-archive:"} {
		if strings.HasPrefix(lower, prefix) {
			return invalid(errors.New("Image transport schemes are not supported"))
		}
	}
	for _, suffix := range []string{".tar", ".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst", ".tgz", ".zip", ".oci"} {
		if strings.HasSuffix(lower, suffix) {
			return invalid(errors.New("Image archives are not supported"))
		}
	}
	if _, err := os.Stat(image); err == nil {
		return invalid(errors.New("Local filesystem paths are not supported"))
	}

	// Weak validation supplies Docker Hub, library/, and the latest tag.
	ref, err := name.ParseReference(image, name.WeakValidation)
	if err != nil {
		return invalid(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err = remote.Get(ref, remote.WithContext(ctx), remote.WithAuthFromKeychain(authn.DefaultKeychain))
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return &commandError{
			message: fmt.Sprintf("Verification of registry image %q timed out.", image),
			hint:    "Check your network connection and registry availability, then retry.",
			detail:  err.Error(),
			cause:   err,
		}
	}
	if ctx.Err() != nil {
		return &commandError{message: "Image verification canceled.", detail: ctx.Err().Error(), cause: err}
	}

	failure := &commandError{
		message: fmt.Sprintf("Could not verify registry image %q.", image),
		hint:    "Check the image reference and registry availability, then retry.",
		detail:  err.Error(),
		cause:   err,
	}
	var registryError *transport.Error
	var networkError net.Error
	switch {
	case errors.As(err, &registryError):
		switch registryError.StatusCode {
		case http.StatusNotFound:
			failure.message = fmt.Sprintf("Registry image %q was not found.", image)
			failure.hint = "Check the repository name and tag or digest. For private images, authenticate with `docker login` and retry."
		case http.StatusUnauthorized, http.StatusForbidden:
			failure.message = fmt.Sprintf("Access denied to registry image %q.", image)
			failure.hint = "Authenticate with `docker login` for this registry and check that your account has pull access."
		}
	case errors.As(err, &networkError):
		failure.message = fmt.Sprintf("Could not connect to the registry for image %q.", image)
		failure.hint = "Check your network connection, DNS, proxy, and registry TLS configuration, then retry."
	}
	return failure
}
