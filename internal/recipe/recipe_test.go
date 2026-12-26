package recipe

import (
	"reflect"
	"testing"
)

func TestSplitAuthors(t *testing.T) {
	cases := map[string][]string{
		"By Melissa Clark":                      {"Melissa Clark"},
		"Recipe by Yewande Komolafe":            {"Yewande Komolafe"},
		"By Melissa Clark and Yewande Komolafe": {"Melissa Clark", "Yewande Komolafe"},
		"Ali Slagle, Eric Kim & Genevieve Ko":   {"Ali Slagle", "Eric Kim", "Genevieve Ko"},
		"  Grandma  ":                           {"Grandma"},
		"Sandy Andersen":                        {"Sandy Andersen"}, // "and" inside a word stays
	}
	for in, want := range cases {
		if got := SplitAuthors(in); !reflect.DeepEqual(got, want) {
			t.Errorf("SplitAuthors(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKey(t *testing.T) {
	cases := map[string]string{
		"Melissa  Clark":    "melissa-clark",
		"melissa clark":     "melissa-clark",
		"Crème Brûlée!":     "creme-brulee",
		"  NYT Cooking ":    "nyt-cooking",
		"Shakshuka w/ Feta": "shakshuka-w-feta",
	}
	for in, want := range cases {
		if got := Key(in); got != want {
			t.Errorf("Key(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalize(t *testing.T) {
	c := Content{
		Name:        "  Shakshuka   with Feta ",
		Authors:     []string{"By Melissa Clark", "melissa clark"},
		Ingredients: []string{"3 tablespoons olive oil\n\n 1 large onion ", ""},
		Tags:        []string{"Eggs, Brunch", "eggs"},
	}
	c.Normalize()
	if c.Name != "Shakshuka with Feta" {
		t.Errorf("name %q", c.Name)
	}
	if !reflect.DeepEqual(c.Authors, []string{"Melissa Clark"}) {
		t.Errorf("authors %q", c.Authors)
	}
	if !reflect.DeepEqual(c.Ingredients, []string{"3 tablespoons olive oil", "1 large onion"}) {
		t.Errorf("ingredients %q", c.Ingredients)
	}
	if !reflect.DeepEqual(c.Tags, []string{"eggs", "brunch"}) {
		t.Errorf("tags %q", c.Tags)
	}
}

func TestISODuration(t *testing.T) {
	cases := map[string]string{
		"45 minutes":             "PT45M",
		"1 hour 15 minutes":      "PT1H15M",
		"1½ hours":               "PT1H30M",
		"1 hour, 10 minutes":     "PT1H10M",
		"About 1 hour":           "PT1H",
		"2 days":                 "PT48H",
		"Overnight":              "",
		"1 hour, plus overnight": "",
		"":                       "",
	}
	for in, want := range cases {
		if got := ISODuration(in); got != want {
			t.Errorf("ISODuration(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlug(t *testing.T) {
	if got := Slug("!!!"); got != "recipe" {
		t.Errorf("empty slug = %q", got)
	}
	long := Slug("Slow-Roasted Salmon With Fennel, Citrus and Chiles and Also a Very Long Title Indeed")
	if len(long) > 60 {
		t.Errorf("slug too long: %q", long)
	}
}
