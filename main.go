// Command zeromac builds, signs and ships native Swift/SwiftUI iOS apps to
// TestFlight and App Store Connect from Windows or Linux, without a Mac.
package main

import (
	"os"

	"github.com/Mrgon134/zeromac/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}
