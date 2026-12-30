package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gaborage/go-bricks-demo-project/internal/modules/alerts/domain"
	"github.com/gaborage/go-bricks/database"
	dbtest "github.com/gaborage/go-bricks/database/testing"
	dbtypes "github.com/gaborage/go-bricks/database/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testDevice    = "phone-1"
	pendingSQL    = "FROM device_alert WHERE (device_id = $1 AND acknowledged_at IS NULL) ORDER BY id LIMIT 50"
	acknowledgeOK = "UPDATE device_alert SET acknowledged_at = $1 WHERE (id = $2 AND device_id = $3 AND acknowledged_at IS NULL)"
)

func over(db database.Interface) *Repository {
	return New(func(context.Context) (database.Interface, error) { return db, nil })
}

func TestDeviceExists(t *testing.T) {
	db := dbtest.NewTestDB(dbtypes.PostgreSQL)
	db.ExpectQuery("FROM device WHERE id = $1").WillReturnRows(dbtest.NewRowSet("id").AddRow(testDevice))
	known, err := over(db).DeviceExists(t.Context(), testDevice)
	require.NoError(t, err)
	assert.True(t, known)

	db = dbtest.NewTestDB(dbtypes.PostgreSQL)
	db.ExpectQuery("FROM device WHERE id = $1").WillReturnRows(dbtest.NewRowSet("id"))
	known, err = over(db).DeviceExists(t.Context(), "stranger")
	require.NoError(t, err)
	assert.False(t, known)
}

func TestCreateReadsBackTheGeneratedID(t *testing.T) {
	db := dbtest.NewTestDB(dbtypes.PostgreSQL)
	db.ExpectQuery("INSERT INTO device_alert").WillReturnRows(dbtest.NewRowSet("id").AddRow(int64(42)))
	alert := domain.Alert{DeviceID: testDevice, Title: "t", Body: "b", CreatedAt: time.Now()}
	require.NoError(t, over(db).Create(t.Context(), &alert))
	assert.Equal(t, int64(42), alert.ID)
}

func TestPendingReadsTheOldestUnacknowledged(t *testing.T) {
	now := time.Now().UTC()
	db := dbtest.NewTestDB(dbtypes.PostgreSQL)
	db.ExpectQuery(pendingSQL).WillReturnRows(
		dbtest.NewRowSet("id", "device_id", "title", "body", "created_at").AddRow(int64(1), testDevice, "t", "b", now))
	alerts, err := over(db).Pending(t.Context(), testDevice, 50)
	require.NoError(t, err)
	assert.Equal(t, []domain.Alert{{ID: 1, DeviceID: testDevice, Title: "t", Body: "b", CreatedAt: now}}, alerts)
}

func TestAcknowledgeIsScopedToTheDevice(t *testing.T) {
	db := dbtest.NewTestDB(dbtypes.PostgreSQL)
	db.ExpectExec(acknowledgeOK).WillReturnRowsAffected(0)
	require.NoError(t, over(db).Acknowledge(t.Context(), testDevice, 7), "repeating an acknowledgement is not an error")
	dbtest.AssertExecExecuted(t, db, acknowledgeOK)
	execs := db.ExecLog()
	require.Len(t, execs, 1)
	require.Len(t, execs[0].Args, 3)
	assert.Equal(t, []any{int64(7), testDevice}, execs[0].Args[1:], "$2 is the alert, $3 the device")
}

func TestErrorsReachTheCaller(t *testing.T) {
	failing := dbtest.NewTestDB(dbtypes.PostgreSQL)
	down := errors.New("down")
	failing.ExpectQuery("FROM device WHERE").WillReturnError(down)
	failing.ExpectQuery("INSERT INTO device_alert").WillReturnError(down)
	failing.ExpectQuery("FROM device_alert").WillReturnError(down)
	failing.ExpectExec("UPDATE device_alert").WillReturnError(down)
	unavailable := New(func(context.Context) (database.Interface, error) { return nil, down })

	for name, repo := range map[string]*Repository{"query_fails": over(failing), "no_connection": unavailable} {
		t.Run(name, func(t *testing.T) {
			_, err := repo.DeviceExists(t.Context(), testDevice)
			require.ErrorIs(t, err, down)
			require.ErrorIs(t, repo.Create(t.Context(), &domain.Alert{}), down)
			_, err = repo.Pending(t.Context(), testDevice, 1)
			require.ErrorIs(t, err, down)
			require.ErrorIs(t, repo.Acknowledge(t.Context(), testDevice, 1), down)
		})
	}
}
