// Command demo builds the browser demo and serves it on this machine.
//
//	go run ./cmd/demo            build and serve on http://localhost:8080
//	go run ./cmd/demo -build     build only, into web/
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	buildOnly := flag.Bool("build", false, "build into web/ and exit")
	addr := flag.String("addr", "localhost:8080", "address to serve on")
	flag.Parse()
	log.SetFlags(0)

	if err := build(); err != nil {
		log.Fatal(err)
	}
	if *buildOnly {
		return
	}
	fmt.Printf("demo on http://%s\n", *addr)
	log.Fatal(http.ListenAndServe(*addr, http.FileServer(http.Dir("web"))))
}

func build() error {
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", filepath.Join("web", "main.wasm"), "./cmd/wasm")
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("build main.wasm: %w (run this from the root of the repository)", err)
	}
	// The loader has to come from the same Go release as the compiler.
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	loader, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(root)), "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join("web", "wasm_exec.js"), loader, 0o644)
}
