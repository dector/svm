package server

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"svm/pkg/execution"
)

const workerDatabasePath = "/var/lib/svm/worker.db"

// openWorkerDatabase is called only for operations that need persistent state.
// A single connection keeps the connection-local busy timeout effective for all
// queries. Each operation closes its database before returning.
func openWorkerDatabase(ctx context.Context) (*sql.DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := filepath.Dir(workerDatabasePath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create worker database directory: %w", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, fmt.Errorf("secure worker database directory: %w", err)
	}
	file, err := os.OpenFile(workerDatabasePath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("create worker database: %w", err)
	}
	chmodErr := file.Chmod(0600)
	closeErr := file.Close()
	if chmodErr != nil {
		return nil, fmt.Errorf("secure worker database: %w", chmodErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close worker database file: %w", closeErr)
	}

	db, err := sql.Open("sqlite", workerDatabasePath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open worker database: %w", err)
	}
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS kvs (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS features (name TEXT PRIMARY KEY, version INTEGER NOT NULL, enabled_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("initialize worker database: %w", err)
		}
	}
	return db, nil
}

func executeFeatures(ctx context.Context, request execution.FeaturesRequest) (result execution.Result, err error) {
	db, err := openWorkerDatabase(ctx)
	if err != nil {
		return execution.Result{}, err
	}
	defer func() {
		if closeErr := db.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close worker database: %w", closeErr)
		}
	}()

	switch request.Action {
	case "list":
		rows, err := db.QueryContext(ctx, `SELECT name, version, enabled_at FROM features ORDER BY name`)
		if err != nil {
			return execution.Result{}, fmt.Errorf("list features: %w", err)
		}
		defer rows.Close()
		result.Features = make([]execution.Feature, 0)
		for rows.Next() {
			var feature execution.Feature
			if err := rows.Scan(&feature.Name, &feature.Version, &feature.EnabledAt); err != nil {
				return execution.Result{}, fmt.Errorf("read feature: %w", err)
			}
			result.Features = append(result.Features, feature)
		}
		if err := rows.Err(); err != nil {
			return execution.Result{}, fmt.Errorf("list features: %w", err)
		}
	case "enable":
		_, err = db.ExecContext(ctx, `INSERT INTO features (name, version) VALUES (?, ?)
			ON CONFLICT(name) DO UPDATE SET version = excluded.version, enabled_at = CURRENT_TIMESTAMP`, request.Name, request.Version)
	case "disable":
		_, err = db.ExecContext(ctx, `DELETE FROM features WHERE name = ?`, request.Name)
	default:
		return execution.Result{}, fmt.Errorf("unsupported features action %q", request.Action)
	}
	if err != nil {
		return execution.Result{}, fmt.Errorf("%s feature: %w", request.Action, err)
	}
	return result, nil
}
