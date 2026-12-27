package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// newMockGormDB wires a sqlmock *sql.DB behind a Postgres GORM dialector, for
// unit tests that need to control exactly what error a query returns without
// a real database connection.
func newMockGormDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()

	sqlDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	gdb, err := gorm.Open(postgres.New(postgres.Config{
		Conn:                 sqlDB,
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		SkipDefaultTransaction: true,
	})
	require.NoError(t, err)

	return gdb, mock
}

// A successful insert returns the created row directly without re-querying
// the table (#1379).
func TestCreatePendingUser_SuccessReturnsUserWithoutRequery(t *testing.T) {
	gdb, mock := newMockGormDB(t)
	mock.ExpectQuery(`INSERT INTO "users"`).
		WillReturnRows(sqlmock.NewRows([]string{"email_verified"}).AddRow(false))

	user, err := createPendingUser(context.Background(), gdb, "google", "carol@example.com")
	require.NoError(t, err)
	require.NotNil(t, user)
	assert.NotEmpty(t, user.InternalUUID)
	assert.Equal(t, "google", string(user.Provider))
	assert.Equal(t, "carol@example.com", string(user.Email))
	assert.Equal(t, "carol@example.com", string(user.Name))
	require.NoError(t, mock.ExpectationsWereMet())
}

// #718, #720: when a concurrent request creates the same pending user first,
// the duplicate-key error on idx_users_sparse_email is recovered by reading
// the competing row back.
func TestCreatePendingUser_DuplicateKeyReadsExistingRow(t *testing.T) {
	gdb, mock := newMockGormDB(t)
	mock.ExpectQuery(`INSERT INTO "users"`).
		WillReturnError(&pgconn.PgError{Code: "23505", ConstraintName: "idx_users_sparse_email", Message: "duplicate key value violates unique constraint \"idx_users_sparse_email\""})
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WillReturnRows(sqlmock.NewRows([]string{"internal_uuid", "provider", "email", "name"}).
			AddRow("existing-uuid-123", "google", "carol@example.com", "carol@example.com"))

	user, err := createPendingUser(context.Background(), gdb, "google", "carol@example.com")
	require.NoError(t, err)
	require.NotNil(t, user)
	assert.Equal(t, "existing-uuid-123", string(user.InternalUUID))
	assert.Equal(t, "carol@example.com", string(user.Email))
	require.NoError(t, mock.ExpectationsWereMet())
}

// If a duplicate-key error cannot be resolved by reading the pending user back,
// surface the original conflict as 409 rather than a 500 (#1379).
func TestCreatePendingUser_DuplicateKeyMissingRowReturnsConflict(t *testing.T) {
	gdb, mock := newMockGormDB(t)
	mock.ExpectQuery(`INSERT INTO "users"`).
		WillReturnError(&pgconn.PgError{Code: "23505", ConstraintName: "users_pkey", Message: "duplicate key value violates unique constraint \"users_pkey\""})
	mock.ExpectQuery(`SELECT \* FROM "users"`).
		WillReturnRows(sqlmock.NewRows([]string{"internal_uuid", "provider", "email", "name"}))

	user, err := createPendingUser(context.Background(), gdb, "google", "carol@example.com")
	assert.Nil(t, user)
	var reqErr *RequestError
	require.True(t, errors.As(err, &reqErr), "got %v", err)
	assert.Equal(t, http.StatusConflict, reqErr.Status)
	require.NoError(t, mock.ExpectationsWereMet())
}
