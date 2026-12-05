package server

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// sameAsCanonical marks a native package with the same name as its canonical key.
const sameAsCanonical = "="

//go:embed package-mappings.json
var canonicalPackagesJSON []byte

var canonicalPackages = func() map[string]map[string][]string {
	var packages map[string]map[string][]string
	if err := json.Unmarshal(canonicalPackagesJSON, &packages); err != nil {
		panic(fmt.Errorf("load embedded package mappings: %w", err))
	}
	return packages
}()
