package main

import (
	"embed"
	"errors"
	"io"
	"strings"

	"github.com/puffball1567/koichiro/internal/mcp"
)

// What the MCP server gives an agent to read: the references of the skill and the verified examples.
//
//go:embed integrations/agent/koichiro/references/annotations.md
//go:embed integrations/agent/koichiro/references/safety.md
//go:embed demo/juliet demo/juliet_annotated demo/juliet_rewritten demo/safety_three_state
var material embed.FS

const mcpUsage = "usage: koichiro mcp   (an MCP client starts it and talks to it on standard input and output)"

func serveMCP(args []string, in io.Reader, out, errOut io.Writer) error {
	if len(args) > 0 {
		return errors.New("mcp: unknown argument '" + args[0] + "'\n" + mcpUsage)
	}
	reference := func(name string) (string, error) {
		text, err := material.ReadFile("integrations/agent/koichiro/references/" + name)
		return strings.ReplaceAll(string(text), "\r\n", "\n"), err
	}
	annotations, err := reference("annotations.md")
	if err != nil {
		return err
	}
	safety, err := reference("safety.md")
	if err != nil {
		return err
	}
	return mcp.Serve(in, out, errOut, &mcp.Material{Annotations: annotations, Safety: safety, Files: material})
}
