// Command demo-export writes the web demo's data: the made-up demo vault in
// English and Chinese, as one deterministic JSON file.
//
//	go run ./cmd/demo-export -o web-demo/data.json
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/soundadam/chatvault/internal/demo"
)

func main() {
	out := flag.String("o", "web-demo/data.json", "file to write (- for stdout)")
	flag.Parse()
	b, err := demo.ExportJSON(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "demo-export:", err)
		os.Exit(1)
	}
	if *out == "-" {
		_, err = os.Stdout.Write(b)
	} else {
		err = os.WriteFile(*out, b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "demo-export:", err)
		os.Exit(1)
	}
}
