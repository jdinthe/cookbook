package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jdinthe/cookbook/internal/recipe"
)

func TestLists(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	a := add(t, s, recipe.Content{Name: "Shakshuka"}, 0)
	b := add(t, s, recipe.Content{Name: "Lentil Soup"}, 0)

	id, err := s.CreateList(ctx, "  Week of   the 28th ", "Jake")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateList(ctx, "   ", "Jake"); err == nil {
		t.Error("a list with no name was made")
	}
	for _, r := range []int64{b, a, a} {
		if err := s.SetOnList(ctx, id, r, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetOnList(ctx, id, 999, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("adding a missing recipe: %v", err)
	}
	if err := s.SetOnList(ctx, 999, a, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("adding to a missing list: %v", err)
	}
	if err := s.SetChecked(ctx, id, "garlic", true); err != nil {
		t.Fatal(err)
	}

	l, err := s.List(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != "Week of the 28th" || strings.Join(names(l.Recipes), ",") != "Lentil Soup,Shakshuka" || !l.Checked["garlic"] {
		t.Errorf("list = %q %v %v", l.Name, names(l.Recipes), l.Checked)
	}
	on, _ := s.ListsWith(ctx, a)
	if !on[id] {
		t.Error("ListsWith misses the list")
	}

	// A deleted recipe drops off the list, and comes back with it.
	if err := s.Delete(ctx, a); err != nil {
		t.Fatal(err)
	}
	lists, _ := s.Lists(ctx)
	if len(lists) != 1 || lists[0].Count != 1 {
		t.Errorf("lists = %+v", lists)
	}
	s.Restore(ctx, a)

	if err := s.SetOnList(ctx, id, b, false); err != nil {
		t.Fatal(err)
	}
	s.ClearChecks(ctx, id)
	l, _ = s.List(ctx, id)
	if strings.Join(names(l.Recipes), ",") != "Shakshuka" || len(l.Checked) != 0 {
		t.Errorf("after removing: %v %v", names(l.Recipes), l.Checked)
	}

	if err := s.DeleteList(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, a); err != nil {
		t.Error("deleting a list deleted its recipe")
	}
	if _, err := s.List(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted list: %v", err)
	}
}
