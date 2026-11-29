// Command file-resource is a read-only Concourse resource that watches a
// single URL-addressable file. It dispatches on the name it is invoked as:
// check, in (get), or out (put).
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

func main() {
	command := filepath.Base(os.Args[0])
	if err := run(command); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(command string) error {
	switch command {
	case "check":
		var req resource.CheckRequest
		if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
			return err
		}
		versions, err := resource.Check(req, os.Stderr)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(versions)
	case "in":
		var req resource.GetRequest
		if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
			return err
		}
		dir := "."
		if len(os.Args) > 1 {
			dir = os.Args[1]
		}
		resp, err := resource.In(req, dir, os.Stderr)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(resp)
	case "out":
		var req resource.PutRequest
		if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
			return err
		}
		resp, err := resource.Out(req, os.Stderr)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(resp)
	default:
		return fmt.Errorf("unknown command %q: invoke this binary as check, in, or out", command)
	}
}
