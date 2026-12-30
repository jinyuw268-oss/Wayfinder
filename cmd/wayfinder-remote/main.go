// Command wayfinder-remote runs the management extension's local ingress.
package main

import (
	"fmt"
	"os"
)

func main() {
	handled, err := productCommand(os.Args[1:])
	if !handled {
		fmt.Fprintln(os.Stderr, "wayfinder-remote: expected a supported product command")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "wayfinder-remote:", err)
		os.Exit(1)
	}
}
