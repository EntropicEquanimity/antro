package launcher

import "strings"

// quoteArgsForTest exposes the quoting rule used for the Run key and shortcut
// (implemented per OS) so it can be tested everywhere.
func quoteArgsForTest(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t") {
			a = `"` + a + `"`
		}
		q[i] = a
	}
	return strings.Join(q, " ")
}
