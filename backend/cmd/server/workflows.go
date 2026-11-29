package main

import (
	"cmp"
	"os"

	"go.temporal.io/sdk/client"
)

// workflowOptions starts a workflow on the worker queue (QUEUE, default
// "worker"). A non-empty vxID is set as the CustomStringField search
// attribute, unless DEBUG is set.
func workflowOptions(vxID string) client.StartWorkflowOptions {
	opts := client.StartWorkflowOptions{TaskQueue: cmp.Or(os.Getenv("QUEUE"), "worker")}
	if vxID != "" && os.Getenv("DEBUG") == "" {
		opts.SearchAttributes = map[string]any{"CustomStringField": vxID}
	}
	return opts
}
