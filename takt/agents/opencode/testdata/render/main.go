// Command render writes the OpenCode plugins as Takt deploys them, bound to the
// takt-ai binary named by the first argument, under the directory named by the second.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: render <takt-ai binary> <output dir>")
		os.Exit(2)
	}
	bin, out := os.Args[1], os.Args[2]
	for _, artifact := range opencode.PluginArtifacts(bin) {
		path := filepath.Join(out, strings.TrimPrefix(artifact.Path, opencode.ConfigDir()+"/plugins/"))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(path, artifact.Content, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
