package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Column represents metadata for a table column.
type Column struct {
	Name            string
	DataType        string
	UDTName         string // User-Defined Type name (useful for enums)
	IsNullable      bool
	DefaultValue    string
	IsIdentity      bool
	IsAutoIncrement bool
	IsPrimaryKey    bool
	IsUnique        bool
}

// ForeignKey represents a constraint mapping a local column to a target table and column.
type ForeignKey struct {
	FromTable  string
	FromColumn string
	ToTable    string
	ToColumn   string
}

// Table represents metadata for a database table.
type Table struct {
	Name        string
	Columns     []Column
	ForeignKeys []ForeignKey
}

// SchemaInfo holds all inspected metadata for a PostgreSQL schema.
type SchemaInfo struct {
	Tables map[string]*Table
	Enums  map[string][]string // enum name -> possible values
}

// Inspect queries information_schema to extract schema metadata.
func Inspect(ctx context.Context, pool *pgxpool.Pool) (*SchemaInfo, error) {
	schemaInfo := &SchemaInfo{
		Tables: make(map[string]*Table),
		Enums:  make(map[string][]string),
	}

	// 1. Fetch all user tables in public schema
	tableRows, err := pool.Query(ctx, `
		SELECT table_name 
		FROM information_schema.tables 
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch tables: %w", err)
	}
	defer tableRows.Close()

	for tableRows.Next() {
		var tableName string
		if err := tableRows.Scan(&tableName); err != nil {
			return nil, fmt.Errorf("failed to scan table name: %w", err)
		}
		schemaInfo.Tables[tableName] = &Table{
			Name:        tableName,
			Columns:     []Column{},
			ForeignKeys: []ForeignKey{},
		}
	}
	if err := tableRows.Err(); err != nil {
		return nil, fmt.Errorf("error reading tables: %w", err)
	}

	// 2. Fetch columns metadata
	columnRows, err := pool.Query(ctx, `
		SELECT 
			table_name, 
			column_name, 
			data_type, 
			is_nullable, 
			COALESCE(column_default, '') as column_default, 
			udt_name,
			is_identity
		FROM information_schema.columns 
		WHERE table_schema = 'public'
		ORDER BY table_name, ordinal_position
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch columns: %w", err)
	}
	defer columnRows.Close()

	for columnRows.Next() {
		var tableName, columnName, dataType, isNullable, columnDefault, udtName, isIdentity string
		err := columnRows.Scan(&tableName, &columnName, &dataType, &isNullable, &columnDefault, &udtName, &isIdentity)
		if err != nil {
			return nil, fmt.Errorf("failed to scan column data: %w", err)
		}

		table, exists := schemaInfo.Tables[tableName]
		if !exists {
			continue // skip tables that are not in the main table list (if any)
		}

		isAuto := false
		if isIdentity == "YES" || strings.HasPrefix(strings.ToLower(columnDefault), "nextval(") {
			isAuto = true
		}

		table.Columns = append(table.Columns, Column{
			Name:            columnName,
			DataType:        dataType,
			UDTName:         udtName,
			IsNullable:      isNullable == "YES",
			DefaultValue:    columnDefault,
			IsIdentity:      isIdentity == "YES",
			IsAutoIncrement: isAuto,
		})
	}
	if err := columnRows.Err(); err != nil {
		return nil, fmt.Errorf("error reading columns: %w", err)
	}

	// 3. Mark Primary Keys
	pkRows, err := pool.Query(ctx, `
		SELECT 
			kcu.table_name,
			kcu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu 
			ON tc.constraint_name = kcu.constraint_name
			AND tc.table_schema = kcu.table_schema
		WHERE tc.constraint_type = 'PRIMARY KEY' AND tc.table_schema = 'public'
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch primary keys: %w", err)
	}
	defer pkRows.Close()

	for pkRows.Next() {
		var tableName, columnName string
		if err := pkRows.Scan(&tableName, &columnName); err != nil {
			return nil, fmt.Errorf("failed to scan pk: %w", err)
		}
		if table, exists := schemaInfo.Tables[tableName]; exists {
			for i := range table.Columns {
				if table.Columns[i].Name == columnName {
					table.Columns[i].IsPrimaryKey = true
				}
			}
		}
	}

	// 4. Mark Unique constraints
	uniqueRows, err := pool.Query(ctx, `
		SELECT 
			kcu.table_name,
			kcu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu 
			ON tc.constraint_name = kcu.constraint_name
			AND tc.table_schema = kcu.table_schema
		WHERE tc.constraint_type = 'UNIQUE' AND tc.table_schema = 'public'
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch unique constraints: %w", err)
	}
	defer uniqueRows.Close()

	for uniqueRows.Next() {
		var tableName, columnName string
		if err := uniqueRows.Scan(&tableName, &columnName); err != nil {
			return nil, fmt.Errorf("failed to scan unique constraint: %w", err)
		}
		if table, exists := schemaInfo.Tables[tableName]; exists {
			for i := range table.Columns {
				if table.Columns[i].Name == columnName {
					table.Columns[i].IsUnique = true
				}
			}
		}
	}

	// 5. Fetch all Custom Enums
	enumRows, err := pool.Query(ctx, `
		SELECT 
			t.typname AS enum_name,  
			e.enumlabel AS enum_value
		FROM pg_type t 
		JOIN pg_enum e ON t.oid = e.enumtypid  
		JOIN pg_catalog.pg_namespace n ON n.oid = t.typnamespace  
		WHERE n.nspname = 'public'
		ORDER BY enum_name, e.enumsortorder
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch custom enums: %w", err)
	}
	defer enumRows.Close()

	for enumRows.Next() {
		var enumName, enumValue string
		if err := enumRows.Scan(&enumName, &enumValue); err != nil {
			return nil, fmt.Errorf("failed to scan enum values: %w", err)
		}
		schemaInfo.Enums[enumName] = append(schemaInfo.Enums[enumName], enumValue)
	}

	// 6. Fetch Foreign Key relationships (handling composite FK structures or mapping positions correctly)
	fkRows, err := pool.Query(ctx, `
		SELECT
			kcu.table_name AS from_table,
			kcu.column_name AS from_column,
			rel_kcu.table_name AS to_table,
			rel_kcu.column_name AS to_column
		FROM information_schema.table_constraints tco
		JOIN information_schema.referential_constraints rco 
			ON tco.constraint_name = rco.constraint_name
			AND tco.table_schema = rco.constraint_schema
		JOIN information_schema.key_column_usage kcu 
			ON tco.constraint_name = kcu.constraint_name
			AND tco.table_schema = kcu.table_schema
		JOIN information_schema.key_column_usage rel_kcu 
			ON rco.unique_constraint_name = rel_kcu.constraint_name
			AND rco.unique_constraint_schema = rel_kcu.table_schema
			AND kcu.position_in_unique_constraint = rel_kcu.ordinal_position
		WHERE tco.constraint_type = 'FOREIGN KEY' AND tco.table_schema = 'public'
	`)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch foreign keys: %w", err)
	}
	defer fkRows.Close()

	for fkRows.Next() {
		var fk ForeignKey
		err := fkRows.Scan(&fk.FromTable, &fk.FromColumn, &fk.ToTable, &fk.ToColumn)
		if err != nil {
			return nil, fmt.Errorf("failed to scan foreign key: %w", err)
		}

		if table, exists := schemaInfo.Tables[fk.FromTable]; exists {
			table.ForeignKeys = append(table.ForeignKeys, fk)
		}
	}

	return schemaInfo, nil
}
