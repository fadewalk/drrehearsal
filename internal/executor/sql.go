package executor

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql" // mysql driver
	_ "github.com/jackc/pgx/v5/stdlib" // postgres driver, registered as "pgx"

	"github.com/fadewalk/drrehearsal/internal/spec"
)

// SQL runs a single statement and renders the result set as tab separated
// text, which is what the assertion layer matches against.
//
// SQL is used for data level proof: is the new primary writable, did the
// replica catch up, do the row counts agree on both sides.
type SQL struct{}

// Name implements Executor.
func (SQL) Name() string { return "sql" }

// Execute implements Executor.
func (SQL) Execute(ctx context.Context, target spec.Target, step spec.Step) (Result, error) {
	start := time.Now()

	driver := target.Driver
	if driver == "" {
		driver = "mysql"
	}

	db, err := sql.Open(driver, target.DSN)
	if err != nil {
		return Result{Duration: time.Since(start)}, fmt.Errorf("open %s: %w", driver, err)
	}
	defer db.Close()

	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(time.Minute)

	rows, err := db.QueryContext(ctx, step.Run)
	if err != nil {
		return Result{
			Stderr:   err.Error(),
			ExitCode: 1,
			Duration: time.Since(start),
		}, nil
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return Result{Duration: time.Since(start)}, err
	}

	var b strings.Builder
	b.WriteString(strings.Join(cols, "\t"))
	b.WriteByte('\n')

	values := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}

	rowCount := 0
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return Result{Duration: time.Since(start)}, err
		}
		cells := make([]string, len(cols))
		for i, v := range values {
			switch raw := v.(type) {
			case nil:
				cells[i] = "NULL"
			case []byte:
				cells[i] = string(raw)
			default:
				cells[i] = fmt.Sprint(raw)
			}
		}
		b.WriteString(strings.Join(cells, "\t"))
		b.WriteByte('\n')
		rowCount++
	}
	if err := rows.Err(); err != nil {
		return Result{
			Stderr:   err.Error(),
			ExitCode: 1,
			Duration: time.Since(start),
		}, nil
	}

	return Result{
		Stdout:   b.String(),
		Duration: time.Since(start),
		Meta:     map[string]string{"rows": fmt.Sprint(rowCount)},
	}, nil
}

func init() { Register(SQL{}) }
