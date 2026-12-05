package server

import (
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"svm/pkg/execution"
)

func listPackages() execution.Result {
	names := make([]string, 0, len(canonicalPackages))
	for name := range canonicalPackages {
		names = append(names, name)
	}
	sort.Strings(names)
	var output strings.Builder
	writer := tabwriter.NewWriter(&output, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "PACKAGE\tAPT\tDNF\tAPK")
	for _, name := range names {
		fmt.Fprint(writer, name)
		for _, manager := range []string{"apt", "dnf", "apk"} {
			// Copy before expanding markers; embedded mappings remain unchanged.
			native := append([]string(nil), canonicalPackages[name][manager]...)
			for i := range native {
				if native[i] == sameAsCanonical {
					native[i] = name
				}
			}
			value := strings.Join(native, ", ")
			if value == "" {
				value = "-"
			}
			fmt.Fprintf(writer, "\t%s", value)
		}
		fmt.Fprintln(writer)
	}
	writer.Flush()
	return execution.Result{Stdout: output.String()}
}
