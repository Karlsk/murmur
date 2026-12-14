package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Karlsk/murmur/internal/platform/authctx"
	"github.com/Karlsk/murmur/internal/platform/errs"
	"github.com/Karlsk/murmur/internal/platform/page"
	skillsapi "github.com/Karlsk/murmur/internal/skills/api"
)

type stubStore struct {
	createFn    func(ctx context.Context, s *Skill) error
	getByIDFn   func(ctx context.Context, id uint64) (*Skill, error)
	listFn      func(ctx context.Context, p page.OffsetParams) (page.OffsetResult[Skill], error)
	listByIDsFn func(ctx context.Context, ids []uint64) ([]Skill, error)
	updateFn    func(ctx context.Context, s *Skill) error
	deleteFn    func(ctx context.Context, id uint64) error
}

func (s *stubStore) Create(ctx context.Context, row *Skill) error {
	if s.createFn != nil {
		return s.createFn(ctx, row)
	}
	row.ID = 1
	row.CreatedAt = time.Now().UTC()
	row.UpdatedAt = row.CreatedAt
	return nil
}

func (s *stubStore) GetByID(ctx context.Context, id uint64) (*Skill, error) {
	if s.getByIDFn != nil {
		return s.getByIDFn(ctx, id)
	}
	return nil, gorm.ErrRecordNotFound
}

func (s *stubStore) List(ctx context.Context, p page.OffsetParams) (page.OffsetResult[Skill], error) {
	if s.listFn != nil {
		return s.listFn(ctx, p)
	}
	return page.NewOffsetResult([]Skill{}, p, 0), nil
}

func (s *stubStore) ListByIDs(ctx context.Context, ids []uint64) ([]Skill, error) {
	if s.listByIDsFn != nil {
		return s.listByIDsFn(ctx, ids)
	}
	return []Skill{}, nil
}

func (s *stubStore) Update(ctx context.Context, row *Skill) error {
	if s.updateFn != nil {
		return s.updateFn(ctx, row)
	}
	return nil
}

func (s *stubStore) Delete(ctx context.Context, id uint64) error {
	if s.deleteFn != nil {
		return s.deleteFn(ctx, id)
	}
	return nil
}

func expectedHash(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func TestService_Create(t *testing.T) {
	t.Run("success with authctx user, default enabled, sha256 and version=1", func(t *testing.T) {
		var saved *Skill
		st := &stubStore{createFn: func(_ context.Context, row *Skill) error {
			saved = row
			row.ID = 11
			return nil
		}}
		svc := New(st)
		ctx := authctx.WithUser(context.Background(), &authctx.User{ID: 1, Username: "alice"})

		got, err := svc.Create(ctx, skillsapi.CreateSkillReq{
			Name:        "bgp-peer-diagnosis",
			Description: "BGP 排错 SOP",
			Body:        "# Step 1\ndisplay bgp peer",
		})
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "11", got.ID)
		assert.Equal(t, "bgp-peer-diagnosis", got.Name)
		assert.Equal(t, expectedHash("# Step 1\ndisplay bgp peer"), got.ContentHash)
		assert.Equal(t, 1, got.Version)
		assert.True(t, got.Enabled)
		assert.Equal(t, "alice", got.CreatedBy)
		assert.Equal(t, "# Step 1\ndisplay bgp peer", got.Body)
	})

	t.Run("explicit enabled=false preserved", func(t *testing.T) {
		disabled := false
		svc := New(&stubStore{})
		got, err := svc.Create(context.Background(), skillsapi.CreateSkillReq{
			Name:    "disabled-skill",
			Body:    "body",
			Enabled: &disabled,
		})
		require.NoError(t, err)
		assert.False(t, got.Enabled)
	})

	t.Run("invalid name returns validation error", func(t *testing.T) {
		svc := New(&stubStore{})
		_, err := svc.Create(context.Background(), skillsapi.CreateSkillReq{
			Name: "Invalid Name",
			Body: "body",
		})
		require.ErrorIs(t, err, errs.ErrValidationFailed)
	})

	t.Run("PG 23505 translates to ErrSkillNameConflict", func(t *testing.T) {
		st := &stubStore{createFn: func(_ context.Context, _ *Skill) error {
			return &pgconn.PgError{Code: "23505", ConstraintName: "uq_skills_name"}
		}}
		svc := New(st)
		_, err := svc.Create(context.Background(), skillsapi.CreateSkillReq{Name: "dup", Body: "b"})
		require.ErrorIs(t, err, skillsapi.ErrSkillNameConflict)
	})
}

func TestService_GetAndList(t *testing.T) {
	t.Run("Get not found translates to ErrSkillNotFound", func(t *testing.T) {
		svc := New(&stubStore{})
		_, err := svc.Get(context.Background(), 404)
		require.ErrorIs(t, err, skillsapi.ErrSkillNotFound)
	})

	t.Run("List returns non-nil empty slice and paginated summaries", func(t *testing.T) {
		svc := New(&stubStore{})
		emptyRes, err := svc.List(context.Background(), skillsapi.ListSkillsReq{})
		require.NoError(t, err)
		require.NotNil(t, emptyRes.Items)
		assert.Empty(t, emptyRes.Items)

		row := Skill{Name: "s1", Description: "d1", ContentHash: "h1", Version: 3, Enabled: true, CreatedBy: "bob"}
		row.ID = 7
		st := &stubStore{listFn: func(_ context.Context, p page.OffsetParams) (page.OffsetResult[Skill], error) {
			return page.NewOffsetResult([]Skill{row}, p, 1), nil
		}}
		res, err := New(st).List(context.Background(), skillsapi.ListSkillsReq{Page: 1, PageSize: 10})
		require.NoError(t, err)
		require.Len(t, res.Items, 1)
		assert.Equal(t, "7", res.Items[0].ID)
		assert.Equal(t, 3, res.Items[0].Version)
	})
}

func TestService_UpdateVersionRules(t *testing.T) {
	baseRow := func() *Skill {
		r := &Skill{
			Name:        "bgp-sop",
			Description: "desc v1",
			Body:        "body v1",
			ContentHash: expectedHash("body v1"),
			Version:     1,
			Enabled:     true,
			CreatedBy:   "alice",
		}
		r.ID = 10
		return r
	}

	t.Run("changing only enabled or name does NOT bump version", func(t *testing.T) {
		cur := baseRow()
		st := &stubStore{getByIDFn: func(_ context.Context, _ uint64) (*Skill, error) { return cur, nil }}
		disabled := false
		got, err := New(st).Update(context.Background(), skillsapi.UpdateSkillReq{
			ID:          10,
			Name:        "bgp-sop-renamed",
			Description: "desc v1",
			Body:        "body v1",
			Enabled:     &disabled,
		})
		require.NoError(t, err)
		assert.Equal(t, 1, got.Version, "仅改 name/enabled 不递增版本")
		assert.Equal(t, expectedHash("body v1"), got.ContentHash)
		assert.False(t, got.Enabled)
		assert.Equal(t, "alice", got.CreatedBy)
	})

	t.Run("changing body bumps version and recomputes content_hash", func(t *testing.T) {
		cur := baseRow()
		st := &stubStore{getByIDFn: func(_ context.Context, _ uint64) (*Skill, error) { return cur, nil }}
		got, err := New(st).Update(context.Background(), skillsapi.UpdateSkillReq{
			ID:          10,
			Name:        "bgp-sop",
			Description: "desc v1",
			Body:        "body v2",
		})
		require.NoError(t, err)
		assert.Equal(t, 2, got.Version)
		assert.Equal(t, expectedHash("body v2"), got.ContentHash)
	})

	t.Run("changing description bumps version", func(t *testing.T) {
		cur := baseRow()
		st := &stubStore{getByIDFn: func(_ context.Context, _ uint64) (*Skill, error) { return cur, nil }}
		got, err := New(st).Update(context.Background(), skillsapi.UpdateSkillReq{
			ID:          10,
			Name:        "bgp-sop",
			Description: "desc v2",
			Body:        "body v1",
		})
		require.NoError(t, err)
		assert.Equal(t, 2, got.Version)
		assert.Equal(t, expectedHash("body v1"), got.ContentHash)
	})

	t.Run("update name collision translates 23505 to ErrSkillNameConflict", func(t *testing.T) {
		cur := baseRow()
		st := &stubStore{
			getByIDFn: func(_ context.Context, _ uint64) (*Skill, error) { return cur, nil },
			updateFn: func(_ context.Context, _ *Skill) error {
				return &pgconn.PgError{Code: "23505", ConstraintName: "uq_skills_name"}
			},
		}
		_, err := New(st).Update(context.Background(), skillsapi.UpdateSkillReq{ID: 10, Name: "taken", Body: "b"})
		require.ErrorIs(t, err, skillsapi.ErrSkillNameConflict)
	})

	t.Run("update missing id returns ErrSkillNotFound", func(t *testing.T) {
		_, err := New(&stubStore{}).Update(context.Background(), skillsapi.UpdateSkillReq{ID: 99, Name: "x", Body: "b"})
		require.ErrorIs(t, err, skillsapi.ErrSkillNotFound)
	})
}

func TestService_Delete(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		require.NoError(t, New(&stubStore{}).Delete(context.Background(), 1))
	})

	t.Run("not found", func(t *testing.T) {
		st := &stubStore{deleteFn: func(_ context.Context, _ uint64) error { return gorm.ErrRecordNotFound }}
		require.ErrorIs(t, New(st).Delete(context.Background(), 99), skillsapi.ErrSkillNotFound)
	})

	t.Run("PG 23503 translates to ErrSkillInUse", func(t *testing.T) {
		st := &stubStore{deleteFn: func(_ context.Context, _ uint64) error {
			return &pgconn.PgError{Code: "23503", ConstraintName: "agent_skills_skill_id_fkey"}
		}}
		require.ErrorIs(t, New(st).Delete(context.Background(), 1), skillsapi.ErrSkillInUse)
	})
}
