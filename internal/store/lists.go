package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jdinthe/cookbook/internal/recipe"
)

// List is a named set of recipes to shop for.
type List struct {
	ID        int64
	Name      string
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
	Count     int              // recipes on it
	Recipes   []*recipe.Recipe // filled in by List only
	Checked   map[string]bool  // shopping-list keys crossed off; List only
}

// MaxListName keeps names to something that fits a nav menu.
const MaxListName = 80

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", errors.New("a list needs a name")
	}
	if r := []rune(name); len(r) > MaxListName {
		name = string(r[:MaxListName])
	}
	return name, nil
}

// CreateList makes an empty list.
func (s *Store) CreateList(ctx context.Context, name, by string) (int64, error) {
	name, err := cleanName(name)
	if err != nil {
		return 0, err
	}
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO lists (name, created_by, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		name, by, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// RenameList renames a list.
func (s *Store) RenameList(ctx context.Context, id int64, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	return s.exec1(ctx, `UPDATE lists SET name = ?, updated_at = ? WHERE id = ?`, name, s.now().Unix(), id)
}

// DeleteList removes a list for good. Its recipes stay.
func (s *Store) DeleteList(ctx context.Context, id int64) error {
	return s.exec1(ctx, `DELETE FROM lists WHERE id = ?`, id)
}

// Recipes in the trash, and drafts, don't count toward a list.
const listed = `JOIN recipes r ON r.id = lr.recipe_id AND r.deleted_at IS NULL AND r.status = 'saved'`

// Lists returns every list, most recently changed first, with how many
// recipes each has.
func (s *Store) Lists(ctx context.Context) ([]List, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.id, l.name, l.created_by, l.created_at, l.updated_at,
		(SELECT COUNT(*) FROM list_recipes lr `+listed+` WHERE lr.list_id = l.id)
		FROM lists l ORDER BY l.updated_at DESC, l.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []List
	for rows.Next() {
		var l List
		var created, updated int64
		if err := rows.Scan(&l.ID, &l.Name, &l.CreatedBy, &created, &updated, &l.Count); err != nil {
			return nil, err
		}
		l.CreatedAt, l.UpdatedAt = time.Unix(created, 0), time.Unix(updated, 0)
		out = append(out, l)
	}
	return out, rows.Err()
}

// List returns one list with its recipes, in the order they were added, and
// its check-offs.
func (s *Store) List(ctx context.Context, id int64) (*List, error) {
	var l List
	var created, updated int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, created_by, created_at, updated_at FROM lists WHERE id = ?`, id).
		Scan(&l.ID, &l.Name, &l.CreatedBy, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	l.CreatedAt, l.UpdatedAt = time.Unix(created, 0), time.Unix(updated, 0)
	rows, err := s.db.QueryContext(ctx, `SELECT `+recipeCols+` FROM list_recipes lr `+listed+`
		WHERE lr.list_id = ? ORDER BY lr.added_at, lr.rowid`, id)
	if err != nil {
		return nil, err
	}
	if l.Recipes, err = collect(rows); err != nil {
		return nil, err
	}
	if err := s.loadPhotos(ctx, l.Recipes); err != nil {
		return nil, err
	}
	l.Count = len(l.Recipes)
	l.Checked = map[string]bool{}
	rows, err = s.db.QueryContext(ctx, `SELECT key FROM list_checks WHERE list_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		l.Checked[k] = true
	}
	return &l, rows.Err()
}

// SetOnList adds a recipe to a list, or takes it off.
func (s *Store) SetOnList(ctx context.Context, listID, recipeID int64, on bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	res, err := tx.ExecContext(ctx, `UPDATE lists SET updated_at = ? WHERE id = ?`, now, listID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if on {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM recipes WHERE id = ? AND deleted_at IS NULL`, recipeID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO list_recipes (list_id, recipe_id, added_at) VALUES (?, ?, ?)`,
			listID, recipeID, now)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM list_recipes WHERE list_id = ? AND recipe_id = ?`, listID, recipeID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ListsWith returns the ids of the lists a recipe is on.
func (s *Store) ListsWith(ctx context.Context, recipeID int64) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT list_id FROM list_recipes WHERE recipe_id = ?`, recipeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// SetChecked crosses a shopping-list line off, or puts it back.
func (s *Store) SetChecked(ctx context.Context, listID int64, key string, on bool) error {
	var err error
	if on {
		_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO list_checks (list_id, key) SELECT id, ? FROM lists WHERE id = ?`, key, listID)
	} else {
		_, err = s.db.ExecContext(ctx, `DELETE FROM list_checks WHERE list_id = ? AND key = ?`, listID, key)
	}
	return err
}

// ClearChecks puts every line of a list back.
func (s *Store) ClearChecks(ctx context.Context, listID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM list_checks WHERE list_id = ?`, listID)
	return err
}
