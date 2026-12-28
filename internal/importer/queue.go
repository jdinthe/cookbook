package importer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/jdinthe/cookbook/internal/pdfimage"
	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/store"
)

// MaxPDF is the largest PDF accepted.
const MaxPDF = 32 << 20

// ErrNotPDF is returned for uploads that aren't PDFs.
var ErrNotPDF = errors.New("this isn't a PDF")

// Queue imports PDFs one at a time in the background.
type Queue struct {
	store   *store.Store
	dir     string // originals folder
	extract Extractor
	wake    chan struct{}

	// SavePhoto adds an image to a recipe. Set it before Run; while it's nil,
	// photos in PDFs are ignored.
	SavePhoto func(ctx context.Context, recipeID int64, data []byte) error
	// findPhoto returns the dish photo in a PDF, or nil if there isn't one.
	findPhoto func(ctx context.Context, path string) ([]byte, error)
}

// NewQueue makes a queue. extract may be nil, in which case imports are
// refused (no API key configured).
func NewQueue(st *store.Store, dataDir string, extract Extractor) *Queue {
	return &Queue{store: st, dir: filepath.Join(dataDir, "originals"), extract: extract, wake: make(chan struct{}, 1), findPhoto: pdfimage.Cover}
}

// Enabled reports whether PDFs can be imported.
func (q *Queue) Enabled() bool { return q.extract != nil }

// Add stores a PDF as a new draft and queues it. filename is only used to
// name the draft until it's read. With autoSave, the recipe goes straight
// into the cookbook once read, unless it looks like a duplicate.
func (q *Queue) Add(ctx context.Context, filename string, data []byte, addedBy string, autoSave bool) (int64, error) {
	if !q.Enabled() {
		return 0, errors.New("PDF import is off: set ANTHROPIC_API_KEY")
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return 0, ErrNotPDF
	}
	if len(data) > MaxPDF {
		return 0, fmt.Errorf("this PDF is larger than %d MB", MaxPDF>>20)
	}
	b := make([]byte, 12)
	rand.Read(b)
	name := hex.EncodeToString(b) + ".pdf"
	if err := os.MkdirAll(q.dir, 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(q.dir, name), data, 0o644); err != nil {
		return 0, err
	}
	id, err := q.store.Create(ctx, &recipe.Recipe{
		Status:      recipe.StatusDraft,
		ImportState: recipe.ImportQueued,
		AutoSave:    autoSave,
		Original:    name,
		AddedBy:     addedBy,
		Content:     recipe.Content{Name: TitleFromFilename(filename)},
	})
	if err != nil {
		os.Remove(filepath.Join(q.dir, name))
		return 0, err
	}
	q.poke()
	return id, nil
}

// Retry queues a failed import again.
func (q *Queue) Retry(ctx context.Context, id int64) error {
	if err := q.store.SetImport(ctx, id, recipe.ImportQueued, ""); err != nil {
		return err
	}
	q.poke()
	return nil
}

func (q *Queue) poke() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Run works through the queue until ctx ends. Drafts left half-read by a
// restart are picked up again.
func (q *Queue) Run(ctx context.Context) {
	if !q.Enabled() {
		return
	}
	for {
		ids, err := q.store.PendingImports(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("import queue", "err", err)
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			q.process(ctx, id)
		}
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		case <-time.After(time.Minute):
		}
	}
}

func (q *Queue) process(ctx context.Context, id int64) {
	r, err := q.store.Get(ctx, id)
	if err != nil || r.DeletedAt != nil || r.Status != recipe.StatusDraft {
		return
	}
	log := slog.With("recipe", id, "file", r.Original)
	fail := func(err error) {
		log.Warn("import failed", "err", err)
		q.store.SetImport(context.WithoutCancel(ctx), id, recipe.ImportFailed, err.Error())
	}
	if err := q.store.SetImport(ctx, id, recipe.ImportReading, ""); err != nil {
		log.Error("import", "err", err)
		return
	}
	data, err := os.ReadFile(filepath.Join(q.dir, filepath.Base(r.Original)))
	if err != nil {
		fail(fmt.Errorf("the PDF is missing: %w", err))
		return
	}
	start := time.Now()
	ectx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	c, err := q.extract.Extract(ectx, data)
	cancel()
	if err != nil {
		if ctx.Err() != nil { // shutting down: leave it queued for next time
			q.store.SetImport(context.WithoutCancel(ctx), id, recipe.ImportQueued, "")
			return
		}
		fail(err)
		return
	}
	if err := q.store.Update(ctx, id, &c, recipe.StatusDraft); err != nil {
		fail(err)
		return
	}
	// A recipe is still worth having without its photo.
	if _, err := q.PhotoFromPDF(ctx, id); err != nil {
		log.Warn("no photo taken from the PDF", "err", err)
	}
	q.store.SetImport(ctx, id, recipe.ImportReady, "")
	log.Info("imported", "name", c.Name, "cook", c.Byline(), "seconds", int(time.Since(start).Seconds()))
	if r.AutoSave {
		if _, err := q.SaveIfUnique(ctx, id); err != nil {
			log.Error("saving without review", "err", err)
		}
	}
}

// PhotoFromPDF adds the dish photo in a recipe's PDF to the recipe, unless it
// already has photos. It reports whether it added one.
func (q *Queue) PhotoFromPDF(ctx context.Context, id int64) (bool, error) {
	if q.SavePhoto == nil {
		return false, nil
	}
	r, err := q.store.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if r.Original == "" || len(r.Photos) > 0 || r.DeletedAt != nil {
		return false, nil
	}
	data, err := q.findPhoto(ctx, filepath.Join(q.dir, filepath.Base(r.Original)))
	if err != nil || data == nil {
		return false, err
	}
	if err := q.SavePhoto(ctx, id, data); err != nil {
		return false, err
	}
	return true, nil
}

// SaveIfUnique saves a read draft into the cookbook without review, unless
// it looks like a recipe that's already there; then it stays in Needs review
// with a note saying which one. It reports whether it saved.
func (q *Queue) SaveIfUnique(ctx context.Context, id int64) (bool, error) {
	r, err := q.store.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if r.Status != recipe.StatusDraft || r.ImportState != recipe.ImportReady || r.DeletedAt != nil {
		return false, nil
	}
	dups, err := q.store.Duplicates(ctx, id, &r.Content)
	if err != nil {
		return false, err
	}
	if len(dups) > 0 {
		msg := "Looks like a duplicate of “" + dups[0].Name + "”, so it's waiting for a look."
		return false, q.store.SetImport(ctx, id, recipe.ImportReady, msg)
	}
	return true, q.store.SetStatus(ctx, id, recipe.StatusSaved)
}

// TitleFromFilename guesses a readable name from an upload's file name:
// "1014721-shakshuka-with-feta.pdf" becomes "Shakshuka With Feta".
func TitleFromFilename(name string) string {
	name = strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || unicode.IsSpace(r) })
	var out []string
	for _, w := range words {
		if strings.Trim(w, "0123456789") == "" {
			continue
		}
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		out = append(out, string(r))
	}
	if len(out) == 0 {
		return "Imported recipe"
	}
	return strings.Join(out, " ")
}
