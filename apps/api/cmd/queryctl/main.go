// Command queryctl is the operator's tool for the backend: migrations, seeding
// and one-off data jobs.
package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
)

// commands is every subcommand, by name. Each prints to out and returns its own
// usage as an error when it is called wrong.
var commands = map[string]func(ctx context.Context, args []string, out io.Writer) error{
	"cleanup":              cleanupCommand,
	"export-clickhouse":    exportClickhouseCommand,
	"migrate":              migrateCommand,
	"move-photos":          movePhotosCommand,
	"move-project-resumes": moveResumesCommand,
	"seed":                 seedCommand,
	"session":              sessionCommand,
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "queryctl:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 0 {
		if command, ok := commands[args[0]]; ok {
			return command(ctx, args[1:], out)
		}
	}
	return fmt.Errorf("usage: queryctl <command>, one of: %s", strings.Join(slices.Sorted(maps.Keys(commands)), ", "))
}
