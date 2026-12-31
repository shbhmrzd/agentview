package dashboard

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/shbhmrzd/agentview/internal/observe"
	"github.com/shbhmrzd/agentview/testdata/debugging-demo"
)

// ServeDemo runs the regular observer against a private copy of the sample.
// It takes no caller-supplied roots: content is enabled only for these files.
func ServeDemo(ctx context.Context, address string, out io.Writer) (err error) {
	root, err := os.MkdirTemp("", "agentview-demo-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(root)) }()
	if err := os.CopyFS(root, demo.Sessions); err != nil {
		return err
	}
	return Serve(ctx, address, Options{
		demo:           true,
		Roots:          []Root{{Agent: "codex", Path: root}},
		IncludeContent: true,
		MaxRecordBytes: observe.DefaultMaxRecordBytes,
		Poll:           time.Second,
	}, out)
}
