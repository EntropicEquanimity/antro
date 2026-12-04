// Command sign writes <file>.sig, an ed25519 signature of file, using the
// base64 seed in the SIGNING_KEY environment variable. The release workflow
// runs it on SHA256SUMS (docs/SPEC.md §15.1).
package main

import (
	"fmt"
	"os"

	"github.com/EntropicEquanimity/antro/internal/update"
)

func main() {
	if len(os.Args) != 2 || os.Getenv("SIGNING_KEY") == "" {
		fmt.Fprintln(os.Stderr, "usage: SIGNING_KEY=<base64 seed> sign <file>")
		os.Exit(2)
	}
	msg, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	sig, err := update.Sign(os.Getenv("SIGNING_KEY"), msg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(os.Args[1]+".sig", []byte(sig+"\n"), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
