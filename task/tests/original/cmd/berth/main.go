// Command berth runs a script of calls against a fresh cluster.
//
//	berth run FILE
package main

import (
	"fmt"
	"os"

	"berth"
)

func main() {
	if len(os.Args) != 3 || os.Args[1] != "run" {
		fmt.Fprintln(os.Stderr, "usage: berth run FILE")
		os.Exit(2)
	}
	if err := run(os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "berth:", err)
		os.Exit(1)
	}
}

func run(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return berth.RunScript(f, os.Stdout)
}
