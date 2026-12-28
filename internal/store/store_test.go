package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jdinthe/cookbook/internal/recipe"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "cookbook.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func add(t *testing.T, s *Store, c recipe.Content, rating int) int64 {
	t.Helper()
	c.Normalize()
	id, err := s.Create(context.Background(), &recipe.Recipe{Content: c, Rating: rating})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func names(list []*recipe.Recipe) []string {
	var out []string
	for _, r := range list {
		out = append(out, r.Name)
	}
	return out
}

func TestSearch(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	shak := add(t, s, recipe.Content{
		Name: "Shakshuka With Feta", Authors: []string{"Melissa Clark"}, Source: "NYT Cooking",
		Ingredients: []string{"6 large eggs", "5 ounces feta"}, Tags: []string{"eggs", "brunch"},
	}, 5)
	add(t, s, recipe.Content{
		Name: "Chickpea Stew", Authors: []string{"Alison Roman"}, Source: "NYT Cooking",
		Ingredients: []string{"2 cans chickpeas"}, Tags: []string{"vegetarian"},
	}, 3)
	add(t, s, recipe.Content{Name: "Grandma's Pierogi", Authors: []string{"Grandma"}}, 0)

	cases := []struct {
		q    Query
		want []string
	}{
		{Query{Text: "chick"}, []string{"Chickpea Stew"}},
		{Query{Text: "feta eggs"}, []string{"Shakshuka With Feta"}},
		{Query{Text: "melissa"}, []string{"Shakshuka With Feta"}},
		{Query{Text: "crème"}, nil},
		{Query{Cook: "alison-roman"}, []string{"Chickpea Stew"}},
		{Query{Source: "nyt-cooking", Sort: "name"}, []string{"Chickpea Stew", "Shakshuka With Feta"}},
		{Query{Tag: "brunch"}, []string{"Shakshuka With Feta"}},
		{Query{MinRating: 4}, []string{"Shakshuka With Feta"}},
		{Query{Unrated: true}, []string{"Grandma's Pierogi"}},
		{Query{Sort: "rating"}, []string{"Shakshuka With Feta", "Chickpea Stew", "Grandma's Pierogi"}},
		{Query{Text: `"; DROP TABLE recipes; --`}, nil},
	}
	for _, c := range cases {
		got, total, err := s.Search(ctx, c.q)
		if err != nil {
			t.Fatalf("%+v: %v", c.q, err)
		}
		if g := names(got); len(g) != len(c.want) || total != len(c.want) || (len(g) > 0 && g[0] != c.want[0]) {
			t.Errorf("%+v: got %q (total %d), want %q", c.q, g, total, c.want)
		}
	}

	// Edits reach the index.
	r, _ := s.Get(ctx, shak)
	r.Ingredients = append(r.Ingredients, "1 teaspoon za'atar")
	if err := s.Update(ctx, shak, &r.Content, recipe.StatusSaved); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Search(ctx, Query{Text: "za'atar"}); len(got) != 1 {
		t.Errorf("edit not indexed: %q", names(got))
	}

	cooks, err := s.Cooks(ctx)
	if err != nil || len(cooks) != 3 {
		t.Fatalf("cooks %v %v", cooks, err)
	}
}

func TestTrashAndPurge(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	id := add(t, s, recipe.Content{Name: "Soup"}, 0)
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Search(ctx, Query{}); len(got) != 0 {
		t.Error("deleted recipe still listed")
	}
	if got, _, _ := s.Search(ctx, Query{Trash: true}); len(got) != 1 {
		t.Error("trash empty")
	}
	if err := s.Restore(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if gone, _ := s.Purge(ctx, time.Now().Add(-time.Hour)); len(gone) != 0 {
		t.Error("purged too early")
	}
	gone, err := s.Purge(ctx, time.Now().Add(time.Hour))
	if err != nil || len(gone) != 1 {
		t.Fatalf("purge %v %v", gone, err)
	}
	if _, err := s.Get(ctx, id); err != ErrNotFound {
		t.Errorf("get after purge: %v", err)
	}
}

func TestPhotosAndDuplicates(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	id := add(t, s, recipe.Content{Name: "Shakshuka", Authors: []string{"Melissa Clark"}}, 0)
	a, _ := s.AddPhoto(ctx, id, 100, 80)
	b, _ := s.AddPhoto(ctx, id, 200, 160)
	if err := s.OrderPhotos(ctx, id, []int64{b, a}); err != nil {
		t.Fatal(err)
	}
	r, _ := s.Get(ctx, id)
	if r.Cover() == nil || r.Cover().ID != b {
		t.Errorf("cover %+v", r.Photos)
	}
	if err := s.OrderPhotos(ctx, id, []int64{a}); err == nil {
		t.Error("partial order accepted")
	}

	dup := recipe.Content{Name: "shakshuka", Authors: []string{"melissa clark"}}
	if got, _ := s.Duplicates(ctx, 0, &dup); len(got) != 1 {
		t.Errorf("duplicates %q", names(got))
	}
	other := recipe.Content{Name: "Shakshuka", Authors: []string{"Someone Else"}}
	if got, _ := s.Duplicates(ctx, 0, &other); len(got) != 0 {
		t.Errorf("different cook counted as duplicate")
	}
}

func TestBackup(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	add(t, s, recipe.Content{Name: "Soup"}, 0)
	out := filepath.Join(t.TempDir(), "copy.db")
	if err := s.Backup(ctx, out); err != nil {
		t.Fatal(err)
	}
	c, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got, _, _ := c.Search(ctx, Query{Text: "soup"}); len(got) != 1 {
		t.Error("backup missing the recipe")
	}
}

func TestRandom(t *testing.T) {
	s, ctx := open(t), context.Background()
	if _, err := s.Random(ctx, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty store: %v", err)
	}
	add := func(name, status string) int64 {
		id, err := s.Create(ctx, &recipe.Recipe{Content: recipe.Content{Name: name}, Status: status})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	only := add("Soup", recipe.StatusSaved)
	add("Draft", recipe.StatusDraft)
	if err := s.Delete(ctx, add("Trashed", recipe.StatusSaved)); err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if r, err := s.Random(ctx, only); err != nil || r.ID != only {
			t.Fatalf("got %v, %v; want the only saved recipe", r, err)
		}
	}
}
