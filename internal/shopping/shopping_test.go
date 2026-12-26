package shopping

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		line, key, unit, size string
		qty                   float64
	}{
		{"2 tablespoons extra-virgin olive oil", "olive oil", "tbsp", "", 2},
		{"1 1/2 cups/360 milliliters whole milk", "milk", "cup", "", 1.5},
		{"1 cup/200 grams granulated sugar", "granulated sugar", "cup", "", 1},
		{"½ teaspoon kosher salt", "salt", "tsp", "", 0.5},
		{"1½ pounds boneless chicken thighs", "boneless chicken thigh", "lb", "", 1.5},
		{"4 garlic cloves, minced", "garlic", "clove", "", 4},
		{"3 cloves garlic, thinly sliced", "garlic", "clove", "", 3},
		{"1 (15-ounce) can chickpeas, drained and rinsed", "chickpea", "can", "15-ounce", 1},
		{"2 large eggs", "egg", "", "", 2},
		{"3 to 4 cups chicken stock", "chicken stock", "cup", "", 4},
		{"1 tablespoon plus 1 teaspoon ground cumin", "ground cumin", "tbsp", "", 1 + 1./3},
		{"Kosher salt and black pepper", "salt and black pepper", "", "", 0},
		{"2 cups all-purpose flour", "flour", "cup", "", 2},
		{"½ teaspoon red-pepper flakes", "red pepper flake", "tsp", "", 0.5},
		{"1 medium yellow onion, finely chopped (about 1 cup)", "yellow onion", "", "", 1},
		{"8 ounces feta, crumbled (about 2 cups)", "feta", "oz", "", 8},
		{"2 T butter", "butter", "tbsp", "", 2},
		{"1 bunch cilantro", "cilantro", "bunch", "", 1},
		{"Flaky salt, for serving", "flaky salt", "", "", 0},
		{"2 tomatoes", "tomato", "", "", 2},
		{"1 cup", "cup", "", "", 1}, // no ingredient after it: not a unit
	} {
		it := parse(c.line)
		if it.key != c.key || it.unit.id != c.unit || it.size != c.size || abs(it.qty-c.qty) > 1e-6 {
			t.Errorf("parse(%q) = key %q unit %q size %q qty %v; want %q %q %q %v",
				c.line, it.key, it.unit.id, it.size, it.qty, c.key, c.unit, c.size, c.qty)
		}
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func TestBuild(t *testing.T) {
	list := Build([]Recipe{
		{Name: "Shakshuka", Ingredients: []string{
			"3 tablespoons extra-virgin olive oil",
			"1 large onion, halved and thinly sliced",
			"4 garlic cloves, thinly sliced",
			"1 (28-ounce) can whole plum tomatoes",
			"8 ounces feta, crumbled",
			"6 large eggs",
			"Kosher salt",
		}},
		{Name: "Lentil Soup", Ingredients: []string{
			"For the soup:",
			"1 teaspoon olive oil",
			"1 onion, chopped",
			"2 cloves garlic",
			"1 (28-ounce) can whole plum tomatoes",
			"1 (15-ounce) can whole plum tomatoes",
			"1 cup/200 grams red lentils",
			"1 teaspoon kosher salt",
			"½ cup chopped parsley",
			"2 tablespoons parsley",
		}},
	}, map[string]bool{"garlic": true})

	got := map[string]Item{}
	var sections []string
	for _, s := range list {
		sections = append(sections, s.Name)
		for _, it := range s.Items {
			got[it.Name] = it
		}
	}
	if strings.Join(sections, ",") != "Produce,Dairy & eggs,Pantry,Spices" {
		t.Errorf("sections = %v", sections)
	}
	for name, amount := range map[string]string{
		"Olive oil":           "3 tbsp + 1 tsp",
		"Onion":               "2",
		"Garlic":              "6 cloves",
		"Whole plum tomatoes": "2 (28-ounce) cans + 1 (15-ounce) can",
		"Feta":                "8 oz",
		"Large eggs":          "6",
		"Kosher salt":         "1 tsp, plus more",
		"Red lentils":         "1 cup",
		"Parsley":             "10 tbsp",
	} {
		it, ok := got[name]
		if !ok {
			t.Errorf("no %q on the list: %v", name, keys(got))
			continue
		}
		if it.Amount != amount {
			t.Errorf("%s = %q, want %q (from %q)", name, it.Amount, amount, it.Lines)
		}
	}
	if g := got["Garlic"]; !g.Checked || strings.Join(g.From, ",") != "Shakshuka,Lentil Soup" {
		t.Errorf("garlic = %+v", g)
	}
	for _, s := range list {
		if s.Name == "Produce" && s.Items[len(s.Items)-1].Name != "Garlic" {
			t.Errorf("crossed-off garlic should be last in Produce: %+v", s.Items)
		}
	}
	if _, ok := got["For the soup:"]; ok {
		t.Error("headings belong on the recipe, not the list")
	}
}

func keys(m map[string]Item) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestAmounts(t *testing.T) {
	tsp := 4.92892
	for _, c := range []struct {
		got, want string
	}{
		{formatVolume(1.5*tsp, false), "1 ½ tsp"},
		{formatVolume(6*tsp, false), "2 tbsp"},
		{formatVolume(48*tsp, false), "1 cup"},
		{formatVolume(64*tsp, false), "1 ⅓ cups"},
		{formatVolume(51*tsp, false), "1 cup + 1 tbsp"},
		{formatVolume(750, true), "750 ml"},
		{formatVolume(1500, true), "1 ½ l"},
		{formatWeight(28.3495*24, false), "1 ½ lb"},
		{formatWeight(28.3495*21, false), "1 lb 5 oz"},
		{formatWeight(1200, true), "1 ¼ kg"},
		{number(2.0 / 3), "⅔"},
		{number(24), "24"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
