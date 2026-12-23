package mcp

import (
	"context"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// partition_work tells the agent to split the work with graphlume partition,
// to keep a partition whose independence is unproven with the work its reason
// names, and to show the plan before starting anyone.
func TestPartitionPromptKeepsUnprovenPartitionsTogether(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	fs := newFullServer(t, seedChain)
	got, err := fs.sess.GetPrompt(ctx, &sdk.GetPromptParams{
		Name:      "partition_work",
		Arguments: map[string]string{"symbols": "entry, leaf", "task": "rename the flow"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := got.Messages[0].Content.(*sdk.TextContent).Text
	for _, want := range []string{
		"graphlume partition entry leaf --json",
		"independence_unproven",
		"callers",
		"verify",
		"Do not start a sub-agent yet",
		"rename the flow",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("partition_work is missing %q:\n%s", want, text)
		}
	}
	// A name the shell would expand is quoted.
	got, err = fs.sess.GetPrompt(ctx, &sdk.GetPromptParams{
		Name:      "partition_work",
		Arguments: map[string]string{"symbols": "Outer$Inner.run,entry"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if text := got.Messages[0].Content.(*sdk.TextContent).Text; !strings.Contains(text, "graphlume partition 'Outer$Inner.run' entry --json") {
		t.Errorf("partition_work did not quote a name with $ in it:\n%s", text)
	}
	if _, err := fs.sess.GetPrompt(ctx, &sdk.GetPromptParams{Name: "partition_work"}); err == nil {
		t.Error("partition_work without symbols must be an error")
	}
}
