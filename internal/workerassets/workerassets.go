// Package workerassets provides embedded Linux worker executables.
package workerassets

import (
	"embed"
	"fmt"
	"io/fs"
	"runtime"
)

//go:generate go run ./generate

//go:embed assets
var assets embed.FS

// Retain keeps packaged workers in the host binary before the configuration CLI
// references the deployment API. Otherwise the linker can discard the assets.
func Retain() { runtime.KeepAlive(assets) }

// Lookup returns a packaged worker executable for the requested platform.
func Lookup(goos, goarch string) ([]byte, error) {
	if goos != "linux" || (goarch != "amd64" && goarch != "arm64") {
		return nil, fmt.Errorf("unsupported worker platform %s/%s", goos, goarch)
	}

	data, err := fs.ReadFile(assets, "assets/svm-worker-"+goos+"-"+goarch)
	if err != nil {
		return nil, fmt.Errorf("worker binary for %s/%s is not packaged; run make generate: %w", goos, goarch, err)
	}
	return data, nil
}
