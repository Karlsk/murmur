package store

import (
	"context"
	"database/sql/driver"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/Karlsk/murmur/internal/platform/page"
	skillsvc "github.com/Karlsk/murmur/internal/skills/service"
)

func newMockDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: mockDB}), &gorm.Config{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = mockDB.Close() })
	return db, mock
}

var (
	summaryCols = []string{"id", "name", "description", "content_hash", "version", "enabled", "created_by", "created_at", "updated_at"}
	detailCols  = []string{"id", "name", "description", "body", "content_hash", "version", "enabled", "created_by", "created_at", "updated_at"}
)

func summaryVals(id uint64, name, desc, hash string, ver int, enabled bool, createdBy string, now time.Time) []driver.Value {
	return []driver.Value{id, name, desc, hash, ver, enabled, createdBy, now, now}
}

func detailVals(id uint64, name, desc, body, hash string, ver int, enabled bool, createdBy string, now time.Time) []driver.Value {
	return []driver.Value{id, name, desc, body, hash, ver, enabled, createdBy, now, now}
}

func TestCreate(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now().UTC()

	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "skills".*enabled`).
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at", "updated_at"}).AddRow(uint64(1), now, now))
	mock.ExpectCommit()

	row := &skillsvc.Skill{
		Name:        "bgp-peer-diagnosis",
		Description: "BGP SOP",
		Body:        "# BGP",
		ContentHash: "hash1",
		Version:     1,
		Enabled:     false,
		CreatedBy:   "admin",
	}
	err := s.Create(context.Background(), row)
	require.NoError(t, err)
	assert.Equal(t, uint64(1), row.ID)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetByID(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now().UTC()

	const wantSQL = `SELECT id, name, description, body, content_hash, version, enabled, created_by, created_at, updated_at FROM "skills" WHERE "skills"."id" = $1 ORDER BY "skills"."id" LIMIT $2`
	mock.ExpectQuery(regexp.QuoteMeta(wantSQL)).
		WithArgs(uint64(5), 1).
		WillReturnRows(sqlmock.NewRows(detailCols).AddRow(detailVals(5, "bgp-sop", "desc", "# body", "h", 2, true, "ops", now)...))

	got, err := s.GetByID(context.Background(), 5)
	require.NoError(t, err)
	assert.Equal(t, uint64(5), got.ID)
	assert.Equal(t, "# body", got.Body)
	assert.Equal(t, 2, got.Version)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestGetByID_NotFound(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)

	mock.ExpectQuery(`SELECT id, name, description, body, content_hash`).
		WillReturnRows(sqlmock.NewRows(detailCols))

	_, err := s.GetByID(context.Background(), 99)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestList_OmitsBody(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now().UTC()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT count(*) FROM "skills"`)).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(1)))

	// 列表查询显式列清单不得包含 body
	const wantPageSQL = `SELECT id, name, description, content_hash, version, enabled, created_by, created_at, updated_at FROM "skills" ORDER BY id LIMIT $1`
	mock.ExpectQuery(regexp.QuoteMeta(wantPageSQL)).
		WithArgs(20).
		WillReturnRows(sqlmock.NewRows(summaryCols).AddRow(summaryVals(1, "bgp-sop", "desc", "h", 1, true, "ops", now)...))

	res, err := s.List(context.Background(), page.NewOffset(1, 20))
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.Total)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "bgp-sop", res.Items[0].Name)
	assert.Empty(t, res.Items[0].Body)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestListByIDs(t *testing.T) {
	t.Run("empty ids short-circuits with zero sql", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		got, err := s.ListByIDs(context.Background(), nil)
		require.NoError(t, err)
		assert.Empty(t, got)
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("batch IN query ordered by id", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		now := time.Now().UTC()

		const wantSQL = `SELECT id, name, description, body, content_hash, version, enabled, created_by, created_at, updated_at FROM "skills" WHERE id IN ($1,$2) ORDER BY id`
		mock.ExpectQuery(regexp.QuoteMeta(wantSQL)).
			WithArgs(uint64(2), uint64(5)).
			WillReturnRows(sqlmock.NewRows(detailCols).
				AddRow(detailVals(2, "a", "da", "ba", "ha", 1, true, "u", now)...).
				AddRow(detailVals(5, "b", "db", "bb", "hb", 1, false, "u", now)...))

		got, err := s.ListByIDs(context.Background(), []uint64{2, 5})
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, "ba", got[0].Body)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestUpdate(t *testing.T) {
	db, mock := newMockDB(t)
	s := New(db)
	now := time.Now().UTC()

	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "skills" SET`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	row := &skillsvc.Skill{Name: "bgp-sop", Body: "# v2", Version: 2, Enabled: true}
	row.ID = 3
	row.CreatedAt = now
	require.NoError(t, s.Update(context.Background(), row))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestDelete(t *testing.T) {
	t.Run("deleted", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "skills" WHERE "skills"."id" = $1`)).
			WithArgs(uint64(3)).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		require.NoError(t, s.Delete(context.Background(), 3))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("not found when 0 rows affected", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)

		mock.ExpectBegin()
		mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM "skills" WHERE "skills"."id" = $1`)).
			WithArgs(uint64(99)).
			WillReturnResult(sqlmock.NewResult(0, 0))
		mock.ExpectCommit()

		err := s.Delete(context.Background(), 99)
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	})

	t.Run("db error propagated raw", func(t *testing.T) {
		db, mock := newMockDB(t)
		s := New(db)
		boom := errors.New("fk restrict")

		mock.ExpectBegin()
		mock.ExpectExec(`DELETE FROM "skills"`).WillReturnError(boom)
		mock.ExpectRollback()

		err := s.Delete(context.Background(), 3)
		require.ErrorIs(t, err, boom)
	})
}
