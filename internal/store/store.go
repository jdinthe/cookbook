// Package store keeps recipes in SQLite, with full-text search.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite"

	"github.com/jdinthe/cookbook/internal/recipe"
)

// ErrNotFound is returned when a recipe or photo doesn't exist.
var ErrNotFound = errors.New("not found")

// Store is the recipe database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

var migrations = []string{
	`CREATE TABLE recipes (
		id         INTEGER PRIMARY KEY AUTOINCREMENT, -- ids are never reused: links and photo caches stay right
		slug       TEXT NOT NULL,
		status     TEXT NOT NULL,
		rating     INTEGER NOT NULL DEFAULT 0,
		name       TEXT NOT NULL,
		name_key   TEXT NOT NULL,
		byline     TEXT NOT NULL DEFAULT '',
		source     TEXT NOT NULL DEFAULT '',
		source_key TEXT NOT NULL DEFAULT '',
		doc        TEXT NOT NULL,
		added_by   TEXT NOT NULL DEFAULT '',
		original   TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		deleted_at INTEGER
	);
	CREATE INDEX recipes_listing ON recipes (deleted_at, status, created_at);
	CREATE TABLE recipe_authors (
		recipe_id INTEGER NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
		position  INTEGER NOT NULL,
		key       TEXT NOT NULL,
		name      TEXT NOT NULL,
		PRIMARY KEY (recipe_id, position)
	);
	CREATE INDEX recipe_authors_key ON recipe_authors (key);
	CREATE TABLE recipe_tags (
		recipe_id INTEGER NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
		key       TEXT NOT NULL,
		tag       TEXT NOT NULL,
		PRIMARY KEY (recipe_id, key)
	);
	CREATE INDEX recipe_tags_key ON recipe_tags (key);
	CREATE TABLE photos (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		recipe_id  INTEGER NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
		position   INTEGER NOT NULL,
		width      INTEGER NOT NULL,
		height     INTEGER NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX photos_recipe ON photos (recipe_id, position);
	CREATE VIRTUAL TABLE recipes_fts USING fts5 (
		name, authors, source, ingredients, steps, description, notes, tags,
		tokenize = 'unicode61 remove_diacritics 2'
	);
	CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,

	`ALTER TABLE recipes ADD COLUMN import_state TEXT NOT NULL DEFAULT '';
	ALTER TABLE recipes ADD COLUMN import_error TEXT NOT NULL DEFAULT '';`,

	`ALTER TABLE recipes ADD COLUMN auto_save INTEGER NOT NULL DEFAULT 0;`,

	`CREATE TABLE lists (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL,
		created_by TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE list_recipes (
		list_id   INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
		recipe_id INTEGER NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
		added_at  INTEGER NOT NULL,
		PRIMARY KEY (list_id, recipe_id)
	);
	CREATE INDEX list_recipes_recipe ON list_recipes (recipe_id);
	CREATE TABLE list_checks (
		list_id INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
		key     TEXT NOT NULL,
		PRIMARY KEY (list_id, key)
	);`,
}

// Open opens (creating if needed) the database at path and brings its schema
// up to date.
func Open(path string) (*Store, error) {
	q := url.Values{}
	for _, p := range []string{"journal_mode(WAL)", "foreign_keys(1)", "busy_timeout(10000)", "synchronous(NORMAL)"} {
		q.Add("_pragma", p)
	}
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db, now: time.Now}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("database %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("schema version %d is newer than this cookbook (%d): upgrade cookbook", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Create stores a new recipe and returns its id. Content should already be
// normalized.
func (s *Store) Create(ctx context.Context, r *recipe.Recipe) (int64, error) {
	if r.Status == "" {
		r.Status = recipe.StatusSaved
	}
	now := s.now()
	doc, err := json.Marshal(r.Content)
	if err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO recipes
		(slug, status, rating, name, name_key, byline, source, source_key, doc, added_by, original, import_state, auto_save, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		recipe.Slug(r.Name), r.Status, r.Rating, r.Name, recipe.Key(r.Name), r.Byline(), r.Source,
		recipe.Key(r.Source), string(doc), r.AddedBy, r.Original, r.ImportState, r.AutoSave, now.Unix(), now.Unix())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := writeIndex(ctx, tx, id, &r.Content); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Update replaces a recipe's content and sets its status.
func (s *Store) Update(ctx context.Context, id int64, c *recipe.Content, status string) error {
	doc, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE recipes SET slug = ?, status = ?, name = ?, name_key = ?,
		byline = ?, source = ?, source_key = ?, doc = ?, updated_at = ? WHERE id = ?`,
		recipe.Slug(c.Name), status, c.Name, recipe.Key(c.Name), c.Byline(), c.Source,
		recipe.Key(c.Source), string(doc), s.now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := writeIndex(ctx, tx, id, c); err != nil {
		return err
	}
	return tx.Commit()
}

// writeIndex refreshes a recipe's authors, tags and search entry.
func writeIndex(ctx context.Context, tx *sql.Tx, id int64, c *recipe.Content) error {
	for _, q := range []string{
		`DELETE FROM recipe_authors WHERE recipe_id = ?`,
		`DELETE FROM recipe_tags WHERE recipe_id = ?`,
		`DELETE FROM recipes_fts WHERE rowid = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	for i, a := range c.Authors {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recipe_authors (recipe_id, position, key, name) VALUES (?, ?, ?, ?)`,
			id, i, recipe.Key(a), a); err != nil {
			return err
		}
	}
	for _, t := range c.Tags {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO recipe_tags (recipe_id, key, tag) VALUES (?, ?, ?)`,
			id, recipe.Key(t), t); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO recipes_fts
		(rowid, name, authors, source, ingredients, steps, description, notes, tags)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, c.Name, strings.Join(c.Authors, "\n"), c.Source, strings.Join(c.Ingredients, "\n"),
		strings.Join(c.Steps, "\n"), c.Description, c.Notes, strings.Join(c.Tags, "\n"))
	return err
}

const recipeCols = `r.id, r.slug, r.status, r.rating, r.doc, r.added_by, r.original, r.created_at, r.updated_at, r.deleted_at, r.import_state, r.import_error, r.auto_save`

type scanner interface{ Scan(...any) error }

func scanRecipe(sc scanner) (*recipe.Recipe, error) {
	var (
		r                recipe.Recipe
		doc              string
		created, updated int64
		deleted          sql.NullInt64
	)
	if err := sc.Scan(&r.ID, &r.Slug, &r.Status, &r.Rating, &doc, &r.AddedBy, &r.Original, &created, &updated, &deleted, &r.ImportState, &r.ImportError, &r.AutoSave); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(doc), &r.Content); err != nil {
		return nil, fmt.Errorf("recipe %d: %w", r.ID, err)
	}
	r.CreatedAt = time.Unix(created, 0)
	r.UpdatedAt = time.Unix(updated, 0)
	if deleted.Valid {
		t := time.Unix(deleted.Int64, 0)
		r.DeletedAt = &t
	}
	return &r, nil
}

// Get returns a recipe with its photos, including one in the trash.
func (s *Store) Get(ctx context.Context, id int64) (*recipe.Recipe, error) {
	r, err := scanRecipe(s.db.QueryRowContext(ctx, `SELECT `+recipeCols+` FROM recipes r WHERE r.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.loadPhotos(ctx, []*recipe.Recipe{r}); err != nil {
		return nil, err
	}
	return r, nil
}

// Random picks a saved recipe. It avoids the one with id not, unless that's
// the only one, so asking again always turns up something new.
func (s *Store) Random(ctx context.Context, not int64) (*recipe.Recipe, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM recipes WHERE deleted_at IS NULL AND status = ?
		ORDER BY id = ?, random() LIMIT 1`, recipe.StatusSaved, not).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// SetRating sets a recipe's rating: 1-5, or 0 to clear it.
func (s *Store) SetRating(ctx context.Context, id int64, rating int) error {
	if rating < 0 || rating > 5 {
		return fmt.Errorf("rating must be 0-5")
	}
	return s.exec1(ctx, `UPDATE recipes SET rating = ?, updated_at = ? WHERE id = ?`, rating, s.now().Unix(), id)
}

// SetStatus moves a recipe between draft and saved.
func (s *Store) SetStatus(ctx context.Context, id int64, status string) error {
	return s.exec1(ctx, `UPDATE recipes SET status = ?, updated_at = ? WHERE id = ?`, status, s.now().Unix(), id)
}

// SetImport records a draft's import progress.
func (s *Store) SetImport(ctx context.Context, id int64, state, msg string) error {
	return s.exec1(ctx, `UPDATE recipes SET import_state = ?, import_error = ? WHERE id = ?`, state, msg, id)
}

// PendingImports lists drafts waiting to be read, oldest first, including
// any that were being read when the app last stopped.
func (s *Store) PendingImports(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM recipes WHERE deleted_at IS NULL AND status = 'draft'
		AND import_state IN ('queued', 'reading') ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SetOriginal records the file name of a recipe's imported PDF.
func (s *Store) SetOriginal(ctx context.Context, id int64, name string) error {
	return s.exec1(ctx, `UPDATE recipes SET original = ? WHERE id = ?`, name, id)
}

// Delete moves a recipe to the trash.
func (s *Store) Delete(ctx context.Context, id int64) error {
	return s.exec1(ctx, `UPDATE recipes SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`, s.now().Unix(), id)
}

// Restore takes a recipe out of the trash.
func (s *Store) Restore(ctx context.Context, id int64) error {
	return s.exec1(ctx, `UPDATE recipes SET deleted_at = NULL WHERE id = ? AND deleted_at IS NOT NULL`, id)
}

// Purge removes for good the recipes that have been in the trash since
// before cutoff, and returns them so their files can be removed too.
func (s *Store) Purge(ctx context.Context, cutoff time.Time) ([]*recipe.Recipe, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recipeCols+` FROM recipes r WHERE r.deleted_at < ?`, cutoff.Unix())
	if err != nil {
		return nil, err
	}
	list, err := collect(rows)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	if err := s.loadPhotos(ctx, list); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, r := range list {
		if _, err := tx.ExecContext(ctx, `DELETE FROM recipes_fts WHERE rowid = ?`, r.ID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM recipes WHERE id = ?`, r.ID); err != nil {
			return nil, err
		}
	}
	return list, tx.Commit()
}

func (s *Store) exec1(ctx context.Context, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func collect(rows *sql.Rows) ([]*recipe.Recipe, error) {
	defer rows.Close()
	var out []*recipe.Recipe
	for rows.Next() {
		r, err := scanRecipe(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Query selects recipes for a listing.
type Query struct {
	Text      string
	Cook      string // author key
	Tag       string // tag key
	Source    string // source key
	MinRating int
	Unrated   bool
	Status    string // "" means saved
	Trash     bool   // list the trash instead
	Sort      string // recent (default), name, cook, rating; with Text, relevance first
	Limit     int
	Offset    int
}

// Search lists recipes matching q, with their photos, and the total count.
func (s *Store) Search(ctx context.Context, q Query) ([]*recipe.Recipe, int, error) {
	var (
		where []string
		args  []any
		from  = `recipes r`
	)
	if q.Trash {
		where = append(where, `r.deleted_at IS NOT NULL`)
	} else {
		where = append(where, `r.deleted_at IS NULL`)
		status := q.Status
		if status == "" {
			status = recipe.StatusSaved
		}
		where = append(where, `r.status = ?`)
		args = append(args, status)
	}
	match := FTSQuery(q.Text)
	if match != "" {
		from = `recipes r JOIN recipes_fts f ON f.rowid = r.id`
		where = append(where, `recipes_fts MATCH ?`)
		args = append(args, match)
	}
	if q.Cook != "" {
		where = append(where, `EXISTS (SELECT 1 FROM recipe_authors a WHERE a.recipe_id = r.id AND a.key = ?)`)
		args = append(args, q.Cook)
	}
	if q.Tag != "" {
		where = append(where, `EXISTS (SELECT 1 FROM recipe_tags t WHERE t.recipe_id = r.id AND t.key = ?)`)
		args = append(args, q.Tag)
	}
	if q.Source != "" {
		where = append(where, `r.source_key = ?`)
		args = append(args, q.Source)
	}
	if q.Unrated {
		where = append(where, `r.rating = 0`)
	} else if q.MinRating > 0 {
		where = append(where, `r.rating >= ?`)
		args = append(args, q.MinRating)
	}
	cond := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM `+from+` WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	var order []string
	if match != "" {
		// Hits in the title and the cook's name count most.
		order = append(order, `bm25(recipes_fts, 10.0, 8.0, 3.0, 2.0, 1.0, 1.5, 1.5, 3.0)`)
	}
	switch q.Sort {
	case "name":
		order = append(order, `r.name_key`)
	case "cook":
		order = append(order, `r.byline = ''`, `lower(r.byline)`, `r.name_key`)
	case "rating":
		order = append(order, `r.rating DESC`, `r.name_key`)
	case "deleted":
		order = append(order, `r.deleted_at DESC`)
	default:
		order = append(order, `r.created_at DESC`, `r.id DESC`)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+recipeCols+` FROM `+from+` WHERE `+cond+
		` ORDER BY `+strings.Join(order, ", ")+` LIMIT ? OFFSET ?`, append(args, limit, q.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := collect(rows)
	if err != nil {
		return nil, 0, err
	}
	return list, total, s.loadPhotos(ctx, list)
}

// FTSQuery turns what someone typed into an FTS5 query: every word must
// match, as a prefix ("chick" finds "chickpeas").
func FTSQuery(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var parts []string
	for _, w := range words {
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " ")
}

// Count is how many saved (not deleted) recipes have a status.
func (s *Store) Count(ctx context.Context, status string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM recipes WHERE deleted_at IS NULL AND status = ?`, status).Scan(&n)
	return n, err
}

// Facet is one value to filter by, with how many saved recipes have it.
type Facet struct {
	Key   string
	Name  string
	Count int
}

// Cooks lists the cooks of saved recipes, most recipes first.
func (s *Store) Cooks(ctx context.Context) ([]Facet, error) {
	return s.facets(ctx, `SELECT a.key, max(a.name), count(DISTINCT a.recipe_id) FROM recipe_authors a
		JOIN recipes r ON r.id = a.recipe_id WHERE r.deleted_at IS NULL AND r.status = 'saved'
		GROUP BY a.key ORDER BY count(DISTINCT a.recipe_id) DESC, a.key`)
}

// Tags lists the tags of saved recipes, most used first.
func (s *Store) Tags(ctx context.Context) ([]Facet, error) {
	return s.facets(ctx, `SELECT t.key, max(t.tag), count(*) FROM recipe_tags t
		JOIN recipes r ON r.id = t.recipe_id WHERE r.deleted_at IS NULL AND r.status = 'saved'
		GROUP BY t.key ORDER BY count(*) DESC, t.key`)
}

// Sources lists the sources of saved recipes, most used first.
func (s *Store) Sources(ctx context.Context) ([]Facet, error) {
	return s.facets(ctx, `SELECT source_key, max(source), count(*) FROM recipes
		WHERE deleted_at IS NULL AND status = 'saved' AND source_key != ''
		GROUP BY source_key ORDER BY count(*) DESC, source_key`)
}

func (s *Store) facets(ctx context.Context, q string) ([]Facet, error) {
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Facet
	for rows.Next() {
		var f Facet
		if err := rows.Scan(&f.Key, &f.Name, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Duplicates finds other live recipes with the same title and a cook in
// common (or the same title, when either has no cook).
func (s *Store) Duplicates(ctx context.Context, id int64, c *recipe.Content) ([]*recipe.Recipe, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+recipeCols+` FROM recipes r
		WHERE r.name_key = ? AND r.id != ? AND r.deleted_at IS NULL ORDER BY r.created_at`, recipe.Key(c.Name), id)
	if err != nil {
		return nil, err
	}
	list, err := collect(rows)
	if err != nil {
		return nil, err
	}
	mine := map[string]bool{}
	for _, a := range c.Authors {
		mine[recipe.Key(a)] = true
	}
	var out []*recipe.Recipe
	for _, r := range list {
		match := len(mine) == 0 || len(r.Authors) == 0
		for _, a := range r.Authors {
			match = match || mine[recipe.Key(a)]
		}
		if match {
			out = append(out, r)
		}
	}
	return out, nil
}

// Setting reads a stored setting; ok is false if it isn't set.
func (s *Store) Setting(ctx context.Context, key string) (value string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SetSetting stores a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Backup writes a consistent copy of the database to path, which must not
// exist yet.
func (s *Store) Backup(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}
