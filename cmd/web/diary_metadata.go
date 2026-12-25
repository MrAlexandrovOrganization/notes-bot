package main

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/internal/diaryreview"
)

// Explicit operator command. Never run a backfill from startup or migration.
func diaryMetadataCommand(ctx context.Context, host, port string, args []string) error {
	token := ""
	switch {
	case len(args) == 1 && args[0] == "plan":
	case len(args) == 2 && (args[0] == "apply" || args[0] == "rollback"):
		token = args[1]
	default:
		return diaryreview.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	pool, err := openDatabase(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	client, err := clients.NewCoreClient(host, port)
	if err != nil {
		return err
	}
	defer client.Close()
	report, err := diaryreview.New(pool).MetadataArchive(ctx, client, args[0], token)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}
