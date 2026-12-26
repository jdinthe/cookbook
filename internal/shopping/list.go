package shopping

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jdinthe/cookbook/internal/recipe"
)

// Recipe is what a list is built from.
type Recipe struct {
	Name        string
	Ingredients []string
}

// Item is one line of the shopping list.
type Item struct {
	Key     string   `json:"key"` // stable: check-offs are saved against it
	Name    string   `json:"name"`
	Amount  string   `json:"amount,omitempty"` // "3 tbsp + 1 tsp"; empty when no recipe says how much
	From    []string `json:"from"`             // recipe names
	Lines   []string `json:"lines"`            // as the recipes wrote them
	Checked bool     `json:"checked"`
}

// Section is a part of the store.
type Section struct {
	Name  string `json:"name"`
	Items []Item `json:"items"`
}

// Things bought in these come off a shelf, whatever is inside.
var shelved = map[string]bool{"can": true, "jar": true, "bottle": true, "box": true, "carton": true}

// Sections in walking order.
var sectionOrder = []string{"Produce", "Meat & fish", "Dairy & eggs", "Bakery", "Pantry", "Spices", "Frozen", "Other"}

// Build makes the shopping list for recipes, marking the keys in checked.
func Build(recipes []Recipe, checked map[string]bool) []Section {
	type group struct {
		item  Item
		parts []item
	}
	var order []string
	groups := map[string]*group{}
	for _, r := range recipes {
		for _, line := range r.Ingredients {
			if strings.TrimSpace(line) == "" || recipe.IsHeading(line) {
				continue
			}
			it := parse(line)
			g := groups[it.key]
			if g == nil {
				g = &group{item: Item{Key: it.key, Name: capitalize(it.name)}}
				if g.item.Name == "" {
					g.item.Name = it.raw
				}
				groups[it.key] = g
				order = append(order, it.key)
			}
			if it.name != "" && len(it.name) < len(g.item.Name) { // the plainest wording
				g.item.Name = capitalize(it.name)
			}
			g.parts = append(g.parts, it)
			g.item.Lines = append(g.item.Lines, it.raw)
			if len(g.item.From) == 0 || g.item.From[len(g.item.From)-1] != r.Name {
				g.item.From = append(g.item.From, r.Name)
			}
		}
	}
	bySection := map[string][]Item{}
	for _, k := range order {
		g := groups[k]
		g.item.Amount = total(g.parts)
		g.item.Checked = checked[k]
		sec := sectionOf(g.parts[0].words)
		if shelved[g.parts[0].unit.id] { // canned tomatoes aren't produce
			sec = "Pantry"
		}
		bySection[sec] = append(bySection[sec], g.item)
	}
	var out []Section
	for _, name := range sectionOrder {
		if items := bySection[name]; len(items) > 0 {
			// What's left to buy first; crossed-off lines sink to the bottom.
			sort.SliceStable(items, func(i, j int) bool { return !items[i].Checked && items[j].Checked })
			out = append(out, Section{Name: name, Items: items})
		}
	}
	return out
}

// total adds up the amounts of one ingredient: volumes with volumes, weights
// with weights, cans with cans of the same size.
func total(parts []item) string {
	type sum struct {
		qty    float64
		unit   unit
		size   string
		metric bool
	}
	var (
		order  []string
		sums   = map[string]*sum{}
		vague  bool // some line has no amount
		anyQty bool
	)
	for _, p := range parts {
		if !p.hasQty {
			vague = true
			continue
		}
		anyQty = true
		var k string
		switch p.unit.dim {
		case volume, weight:
			k = fmt.Sprint(p.unit.dim)
		default:
			k = p.unit.id + "|" + strings.ToLower(p.size)
		}
		s := sums[k]
		if s == nil {
			s = &sum{unit: p.unit, size: p.size, metric: true}
			sums[k] = s
			order = append(order, k)
		}
		s.qty += p.qty * p.unit.factor
		if p.unit.dim == volume || p.unit.dim == weight {
			s.metric = s.metric && p.unit.metric
		}
	}
	var out []string
	for _, k := range order {
		s := sums[k]
		switch s.unit.dim {
		case volume:
			out = append(out, formatVolume(s.qty, s.metric))
		case weight:
			out = append(out, formatWeight(s.qty, s.metric))
		default:
			a := number(s.qty)
			if s.size != "" {
				a += " (" + s.size + ")"
			}
			if s.unit.id != "" {
				if s.qty > 1 {
					a += " " + s.unit.many
				} else {
					a += " " + s.unit.one
				}
			}
			out = append(out, a)
		}
	}
	a := strings.Join(out, " + ")
	if vague && anyQty {
		a += ", plus more"
	}
	return a
}

func formatVolume(ml float64, metric bool) string {
	if metric {
		if ml >= 1000 {
			return number(ml/1000) + " l"
		}
		return fmt.Sprintf("%.0f ml", ml)
	}
	tsp := ml / 4.92892
	switch {
	case tsp < 2.9:
		return number(tsp) + " tsp"
	case tsp < 11.9: // under a quarter cup: tablespoons
		tb := math.Floor(tsp/3 + 0.02)
		rest := tsp - tb*3
		a := number(tb) + " tbsp"
		if rest > 0.1 {
			a += " + " + number(rest) + " tsp"
		}
		return a
	}
	cups := tsp / 48
	if near := roundFrac(cups); math.Abs(near-cups)*48 < 0.6 {
		if eighths := near * 8; near < 1 && math.Abs(eighths-math.Round(eighths)) < 1e-9 && int(math.Round(eighths))%2 == 1 {
			return number(near*16) + " tbsp" // ⅜ cup reads better as 6 tbsp
		}
		return plural(number(near), near, "cup", "cups")
	}
	whole := math.Floor(cups*4) / 4 // quarter cups, then tablespoons
	if t := math.Floor(cups*3) / 3; t > whole {
		whole = t
	}
	if whole == 0 {
		return number(cups*16) + " tbsp"
	}
	rest := (cups - whole) * 16
	return plural(number(whole), whole, "cup", "cups") + " + " + number(rest) + " tbsp"
}

func formatWeight(g float64, metric bool) string {
	if metric {
		if g >= 1000 {
			return number(g/1000) + " kg"
		}
		return fmt.Sprintf("%.0f g", g)
	}
	oz := g / 28.3495
	if oz < 16 {
		return number(oz) + " oz"
	}
	lb := oz / 16
	if near := math.Round(lb*4) / 4; math.Abs(near-lb)*16 < 0.5 {
		return number(near) + " lb"
	}
	whole := math.Floor(lb)
	return fmt.Sprintf("%s lb %s oz", number(whole), number(oz-whole*16))
}

func plural(n string, q float64, one, many string) string {
	if q > 1 {
		return n + " " + many
	}
	return n + " " + one
}

var fractions = []struct {
	v float64
	s string
}{{0, ""}, {1. / 8, "⅛"}, {1. / 4, "¼"}, {1. / 3, "⅓"}, {3. / 8, "⅜"}, {1. / 2, "½"}, {5. / 8, "⅝"}, {2. / 3, "⅔"}, {3. / 4, "¾"}, {7. / 8, "⅞"}, {1, ""}}

// roundFrac rounds to the nearest kitchen fraction.
func roundFrac(x float64) float64 {
	whole := math.Floor(x)
	best := 0.0
	for _, f := range fractions {
		if math.Abs(x-whole-f.v) < math.Abs(x-whole-best) {
			best = f.v
		}
	}
	return whole + best
}

// number writes a quantity the way a recipe would: 1 ½, ⅔, 12.
func number(x float64) string {
	if x >= 20 {
		return fmt.Sprintf("%.0f", x)
	}
	if x > 0 && x < 1./8 {
		return "⅛"
	}
	x = roundFrac(x)
	whole := math.Floor(x)
	frac := ""
	for _, f := range fractions {
		if math.Abs(x-whole-f.v) < 1e-9 {
			frac = f.s
			if f.v == 1 {
				whole++
			}
		}
	}
	switch {
	case whole == 0 && frac == "":
		return "0"
	case whole == 0:
		return frac
	case frac == "":
		return fmt.Sprintf("%.0f", whole)
	}
	return fmt.Sprintf("%.0f %s", whole, frac)
}

func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}
