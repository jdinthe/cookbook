package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jdinthe/cookbook/internal/recipe"
)

// AddPhoto records a new photo at the end of a recipe's photos and returns
// its id. The caller writes the files.
func (s *Store) AddPhoto(ctx context.Context, recipeID int64, width, height int) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM recipes WHERE id = ?`, recipeID).Scan(&exists); err != nil {
		return 0, err
	}
	if exists == 0 {
		return 0, ErrNotFound
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO photos (recipe_id, position, width, height, created_at)
		VALUES (?, (SELECT coalesce(max(position), -1) + 1 FROM photos WHERE recipe_id = ?), ?, ?, ?)`,
		recipeID, recipeID, width, height, s.now().Unix())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE recipes SET updated_at = ? WHERE id = ?`, s.now().Unix(), recipeID); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// PhotoRecipe returns the recipe a photo belongs to.
func (s *Store) PhotoRecipe(ctx context.Context, photoID int64) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT recipe_id FROM photos WHERE id = ?`, photoID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// DeletePhoto removes a photo's record. The caller removes the files.
func (s *Store) DeletePhoto(ctx context.Context, photoID int64) error {
	return s.exec1(ctx, `DELETE FROM photos WHERE id = ?`, photoID)
}

// OrderPhotos puts a recipe's photos in the given order. ids must be exactly
// the recipe's photos.
func (s *Store) OrderPhotos(ctx context.Context, recipeID int64, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM photos WHERE recipe_id = ?`, recipeID).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return fmt.Errorf("the recipe has %d photos, got an order for %d", n, len(ids))
	}
	for i, id := range ids {
		res, err := tx.ExecContext(ctx, `UPDATE photos SET position = ? WHERE id = ? AND recipe_id = ?`, i, id, recipeID)
		if err != nil {
			return err
		}
		if k, _ := res.RowsAffected(); k == 0 {
			return fmt.Errorf("photo %d is not one of this recipe's", id)
		}
	}
	return tx.Commit()
}

func (s *Store) loadPhotos(ctx context.Context, list []*recipe.Recipe) error {
	if len(list) == 0 {
		return nil
	}
	byID := map[int64]*recipe.Recipe{}
	marks := make([]string, len(list))
	args := make([]any, len(list))
	for i, r := range list {
		byID[r.ID] = r
		marks[i] = "?"
		args[i] = r.ID
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, recipe_id, position, width, height FROM photos
		WHERE recipe_id IN (`+strings.Join(marks, ",")+`) ORDER BY recipe_id, position, id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p recipe.Photo
		var rid int64
		if err := rows.Scan(&p.ID, &rid, &p.Position, &p.Width, &p.Height); err != nil {
			return err
		}
		if r := byID[rid]; r != nil {
			r.Photos = append(r.Photos, p)
		}
	}
	return rows.Err()
}
