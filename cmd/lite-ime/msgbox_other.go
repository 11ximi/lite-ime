//go:build !windows

package main

import "fmt"
import "os"

func showFatalDialog(title, body string) {
	fmt.Fprintf(os.Stderr, "[%s] %s\n", title, body)
}
