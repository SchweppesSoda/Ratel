package main

import (
	"github.com/SchweppesSoda/Ratel/internal/cli"
	"os"
)

func main() { os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
