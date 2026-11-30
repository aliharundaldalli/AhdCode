package main

import (
	"fmt"
	"io"
	"runtime"

	"ahdcode/internal/build"
	"ahdcode/internal/mobile"
)

// runDoctor is `ahdcode doctor mobile`: it reports the Android and iOS build
// tools on this computer and installs or changes nothing. It exits 1 when the
// Android toolchain is incomplete.
func runDoctor(arguments []string, output, errorOutput io.Writer) int {
	if len(arguments) != 1 || arguments[0] != "mobile" {
		fmt.Fprintln(errorOutput, "usage: ahdcode doctor mobile")
		return 2
	}
	goTool, _ := build.FindGoToolchain()
	checks, ready := mobile.Doctor(mobile.Host(runtime.GOOS, goTool))
	fmt.Fprint(output, mobile.Format(checks, ready))
	if !ready {
		return 1
	}
	return 0
}
