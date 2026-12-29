// Package repository provides data access for the alerts module.
package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/domain"
	"github.com/gaborage/go-bricks/database"
)

const (
	deviceTable = "device"
	alertTable  = "device_alert"

	colID             = "id"
	colDeviceID       = "device_id"
	colTitle          = "title"
	colBody           = "body"
	colCreatedAt      = "created_at"
	colAcknowledgedAt = "acknowledged_at"
)

// Repository reads and writes devices and their alerts. It keeps the deps.DB accessor,
// never a connection: each WebSocket call borrows its own handle through its own ctx.
type Repository struct {
	getDB func(context.Context) (database.Interface, error)
}

// New returns a Repository over getDB, normally deps.DB.
func New(getDB func(context.Context) (database.Interface, error)) *Repository {
	return &Repository{getDB: getDB}
}

// DeviceExists reports whether the device is registered.
func (r *Repository) DeviceExists(ctx context.Context, deviceID string) (bool, error) {
	db, err := r.getDB(ctx)
	if err != nil {
		return false, fmt.Errorf("get database: %w", err)
	}
	qb := database.NewQueryBuilder(database.PostgreSQL)
	query, args, err := qb.Select(colID).From(deviceTable).Where(qb.Filter().Eq(colID, deviceID)).ToSQL()
	if err != nil {
		return false, fmt.Errorf("build device query: %w", err)
	}
	var id string
	if err := db.QueryRow(ctx, query, args...).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("read device: %w", err)
	}
	return true, nil
}

// Create stores the alert and sets its generated ID.
func (r *Repository) Create(ctx context.Context, alert *domain.Alert) error {
	db, err := r.getDB(ctx)
	if err != nil {
		return fmt.Errorf("get database: %w", err)
	}
	query, args, err := database.NewQueryBuilder(database.PostgreSQL).
		Insert(alertTable).
		Columns(colDeviceID, colTitle, colBody, colCreatedAt).
		Values(alert.DeviceID, alert.Title, alert.Body, alert.CreatedAt).
		// SECURITY: Manual SQL review completed - constant RETURNING clause, no caller input
		Suffix("RETURNING id").
		ToSQL()
	if err != nil {
		return fmt.Errorf("build alert insert: %w", err)
	}
	if err := db.QueryRow(ctx, query, args...).Scan(&alert.ID); err != nil {
		return fmt.Errorf("insert alert: %w", err)
	}
	return nil
}

// Pending returns the device's oldest unacknowledged alerts, at most limit.
func (r *Repository) Pending(ctx context.Context, deviceID string, limit uint64) ([]domain.Alert, error) {
	db, err := r.getDB(ctx)
	if err != nil {
		return nil, fmt.Errorf("get database: %w", err)
	}
	qb := database.NewQueryBuilder(database.PostgreSQL)
	f := qb.Filter()
	query, args, err := qb.Select(colID, colDeviceID, colTitle, colBody, colCreatedAt).
		From(alertTable).
		Where(f.And(f.Eq(colDeviceID, deviceID), f.Null(colAcknowledgedAt))).
		OrderBy(colID).
		Limit(limit).
		ToSQL()
	if err != nil {
		return nil, fmt.Errorf("build pending query: %w", err)
	}
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query pending alerts: %w", err)
	}
	defer rows.Close()

	var alerts []domain.Alert
	for rows.Next() {
		var a domain.Alert
		if err := rows.Scan(&a.ID, &a.DeviceID, &a.Title, &a.Body, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan alert: %w", err)
		}
		alerts = append(alerts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read pending alerts: %w", err)
	}
	return alerts, nil
}

// Acknowledge marks the device's alert as delivered. It is safe to repeat, and an ID
// that is unknown or belongs to another device changes nothing.
func (r *Repository) Acknowledge(ctx context.Context, deviceID string, alertID int64) error {
	db, err := r.getDB(ctx)
	if err != nil {
		return fmt.Errorf("get database: %w", err)
	}
	qb := database.NewQueryBuilder(database.PostgreSQL)
	f := qb.Filter()
	query, args, err := qb.Update(alertTable).
		Set(colAcknowledgedAt, time.Now().UTC()).
		Where(f.And(f.Eq(colID, alertID), f.Eq(colDeviceID, deviceID), f.Null(colAcknowledgedAt))).
		ToSQL()
	if err != nil {
		return fmt.Errorf("build acknowledge: %w", err)
	}
	if _, err := db.Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("acknowledge alert: %w", err)
	}
	return nil
}
