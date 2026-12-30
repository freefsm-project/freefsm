// Compiled inside each pinned historical module by runHistoricalDriver.
package main

import (
	"context"
	"log"
	"os"

	"github.com/freefsm-project/freefsm/internal/database"
)

func main() {
	ctx := context.Background()
	db, err := database.Connect(ctx, os.Getenv("FREEFSM_FIXTURE_DSN"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, database.MigrationFS()); err != nil {
		log.Fatal(err)
	}
}
