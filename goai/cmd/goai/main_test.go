package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunEmitWritesRelativeOutputUnderCallerDirectory(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/spec\n\ngo 1.27\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "cmd", "goaispec"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "cmd", "goaispec", "main.go"), []byte(`package main

import (
	"flag"
	"os"
)

func main() {
	output := flag.String("o", "", "")
	flag.Parse()
	if err := os.WriteFile(*output, []byte("openapi: 3.0.3\n"), 0o644); err != nil {
		panic(err)
	}
}
`), 0o644))

	caller := t.TempDir()
	t.Chdir(caller)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")

	require.NoError(t, runEmit([]string{"--root", root, "-o", "openapi.yaml"}))
	assert.FileExists(t, filepath.Join(caller, "openapi.yaml"))
	assert.NoFileExists(t, filepath.Join(root, "openapi.yaml"))

	absolute := filepath.Join(t.TempDir(), "absolute.yaml")
	require.NoError(t, runEmit([]string{"--root", root, "-o", absolute}))
	assert.FileExists(t, absolute)

	// "-" means stdout to the delegate, so it is forwarded unchanged; this delegate writes it as a file under --root.
	require.NoError(t, runEmit([]string{"--root", root, "-o", "-"}))
	assert.FileExists(t, filepath.Join(root, "-"))
}
