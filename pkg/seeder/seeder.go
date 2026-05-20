package seeder

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"db-seed/pkg/db"
	"db-seed/pkg/generator"
	"db-seed/pkg/graph"
)

// Seeder manages schema analysis, ordering, and transactional copy operations.
type Seeder struct {
	pool        *pgxpool.Pool
	schema      *db.SchemaInfo
	recordCount int
	batchSize   int
	clean       bool
}

// NewSeeder instantiates a new Seeder.
func NewSeeder(pool *pgxpool.Pool, schema *db.SchemaInfo, recordCount, batchSize int, clean bool) *Seeder {
	return &Seeder{
		pool:        pool,
		schema:      schema,
		recordCount: recordCount,
		batchSize:   batchSize,
		clean:       clean,
	}
}

// Seed executes the mock data seeding process in a single rollback-safe transaction.
func (s *Seeder) Seed(ctx context.Context) error {
	// 1. Sort tables topologically
	g := graph.NewGraph(s.schema.Tables)
	order, err := g.Sort()
	if err != nil {
		return fmt.Errorf("failed to sort tables: %w", err)
	}

	fmt.Printf("[INFO] Seeding order: %s\n", strings.Join(order, " -> "))

	// 2. Start transaction
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// 3. Truncate tables if --clean is requested (in reverse topological order)
	if s.clean {
		fmt.Println("[INFO] Cleaning tables in reverse topological order...")
		for i := len(order) - 1; i >= 0; i-- {
			tableName := order[i]
			fmt.Printf("[INFO] Truncating table %s...\n", tableName)
			_, err := tx.Exec(ctx, fmt.Sprintf("TRUNCATE TABLE %s CASCADE", tableName))
			if err != nil {
				return fmt.Errorf("failed to truncate table %s: %w", tableName, err)
			}
		}
	}

	// 4. Initialize generation engine
	engine := generator.NewEngine(s.schema)

	// 5. Populate tables in topological order
	for _, tableName := range order {
		table := s.schema.Tables[tableName]
		fmt.Printf("[INFO] Seeding table %s (%d records)...\n", tableName, s.recordCount)
		
		// Reset any unique FK state mappings for this table
		engine.ResetUniqueFKStates()

		// Prepare columns list
		var colNames []string
		for _, col := range table.Columns {
			colNames = append(colNames, col.Name)
		}

		// Keep track of primary key column and generated PK values
		var pkCol *db.Column
		for i := range table.Columns {
			if table.Columns[i].IsPrimaryKey {
				pkCol = &table.Columns[i]
				break
			}
		}
		var generatedPKs []any

		// Generate rows
		rows := make([][]any, s.recordCount)
		for r := 0; r < s.recordCount; r++ {
			rowValues := make([]any, len(table.Columns))
			var pkVal any
			for c, col := range table.Columns {
				val, err := engine.GenerateValue(tableName, col, r+1)
				if err != nil {
					return fmt.Errorf("failed to generate value for %s.%s at row %d: %w", tableName, col.Name, r+1, err)
				}
				rowValues[c] = val
				if pkCol != nil && col.Name == pkCol.Name {
					pkVal = val
				}
			}
			rows[r] = rowValues
			if pkCol != nil {
				generatedPKs = append(generatedPKs, pkVal)
			}
		}

		// Insert in batches using COPY
		for i := 0; i < len(rows); i += s.batchSize {
			end := i + s.batchSize
			if end > len(rows) {
				end = len(rows)
			}
			batch := rows[i:end]

			_, err = tx.CopyFrom(
				ctx,
				pgx.Identifier{tableName},
				colNames,
				pgx.CopyFromRows(batch),
			)
			if err != nil {
				return fmt.Errorf("failed to bulk copy into %s (batch index %d): %w", tableName, i, err)
			}
		}

		// Register the generated PKs in the engine so dependent tables can reference them
		if pkCol != nil {
			engine.RegisterPKs(tableName, pkCol.Name, generatedPKs)
			
			// 6. Reset postgres sequence if table has auto-increment columns
			if pkCol.IsAutoIncrement {
				// Query pg_get_serial_sequence to get the underlying sequence name
				var seqName string
				err := tx.QueryRow(ctx, "SELECT COALESCE(pg_get_serial_sequence($1, $2), '')", tableName, pkCol.Name).Scan(&seqName)
				if err == nil && seqName != "" {
					// Find the max ID inserted to update the sequence properly
					var maxPK int64 = 0
					for _, pk := range generatedPKs {
						if intVal, ok := pk.(int64); ok && intVal > maxPK {
							maxPK = intVal
						} else if floatVal, ok := pk.(float64); ok && int64(floatVal) > maxPK {
							maxPK = int64(floatVal)
						} else if intValRaw, ok := pk.(int); ok && int64(intValRaw) > maxPK {
							maxPK = int64(intValRaw)
						}
					}
					if maxPK > 0 {
						// Reset sequence using setval
						_, err := tx.Exec(ctx, fmt.Sprintf("SELECT setval('%s', $1, true)", seqName), maxPK)
						if err != nil {
							fmt.Printf("[WARN] Failed to reset sequence %s to %d: %v\n", seqName, maxPK, err)
						} else {
							fmt.Printf("[INFO] Reset sequence %s to %d\n", seqName, maxPK)
						}
					}
				}
			}
		}
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	fmt.Println("[SUCCESS] Database seeded successfully!")
	return nil
}
