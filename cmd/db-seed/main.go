package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"db-seed/pkg/db"
	"db-seed/pkg/seeder"
)

func main() {
	// 1. Define command line flags
	dbURLFlag := flag.String("db-url", "", "PostgreSQL connection string (defaults to DATABASE_URL env var)")
	countFlag := flag.Int("count", 1000, "Number of mock records to generate per table")
	batchSizeFlag := flag.Int("batch-size", 1000, "Batch size for bulk COPY statements")
	cleanFlag := flag.Bool("clean", false, "Truncate target tables in reverse topological order before seeding")
	flag.Parse()

	// 2. Resolve database connection string
	connStr := *dbURLFlag
	if connStr == "" {
		connStr = os.Getenv("DATABASE_URL")
	}
	if connStr == "" {
		fmt.Fprintln(os.Stderr, "[ERROR] Database connection string must be provided via --db-url flag or DATABASE_URL env var.")
		flag.Usage()
		os.Exit(1)
	}

	// 3. Set up signal handling and context
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Println("[INFO] Connecting to database...")
	pool, err := db.Connect(ctx, connStr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] Connection failed: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()
	fmt.Println("[INFO] Connected successfully!")

	// 4. Run database inspector to extract schema metadata
	fmt.Println("[INFO] Scanning database schema...")
	schemaInfo, err := db.Inspect(ctx, pool)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] Schema scan failed: %v\n", err)
		os.Exit(1)
	}

	// Validate that tables were actually found
	if len(schemaInfo.Tables) == 0 {
		fmt.Println("[WARN] No tables found in public schema. Database seeding complete (nothing to seed).")
		return
	}

	fmt.Printf("[INFO] Discovered %d tables and %d custom enum types.\n", len(schemaInfo.Tables), len(schemaInfo.Enums))

	// 5. Initialize and run seeder
	orchestrator := seeder.NewSeeder(pool, schemaInfo, *countFlag, *batchSizeFlag, *cleanFlag)
	if err := orchestrator.Seed(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] Seeding failed: %v\n", err)
		os.Exit(1)
	}
}
