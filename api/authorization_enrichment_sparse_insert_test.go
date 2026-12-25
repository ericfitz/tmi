package api

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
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

// #718, #720: when a concurrent request creates the same pending user first,
// the duplicate-key error on idx_users_sparse_email is not a failure.
func TestCreatePendingUser_DuplicateKeyIsNotAnError(t *testing.T) {
	gdb, mock := newMockGormDB(t)
	mock.ExpectQuery(`INSERT INTO "users"`).
		WillReturnError(&pgconn.PgError{Code: "23505", ConstraintName: "idx_users_sparse_email", Message: "duplicate key value violates unique constraint \"idx_users_sparse_email\""})

	require.NoError(t, createPendingUser(context.Background(), gdb, "google", "carol@example.com"))
	require.NoError(t, mock.ExpectationsWereMet())
}
