package main

import (
	"github.com/benmyles/atc/internal/atc"
	"github.com/benmyles/atc/internal/runner"
	"os"
)

func main() {
	if runner.Supervise() {
		return
	}
	os.Exit(atc.Main(os.Args[1:]))
}
