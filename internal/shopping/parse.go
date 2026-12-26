// Package shopping turns the ingredients of several recipes into one
// shopping list: lines for the same ingredient are combined, and amounts are
// added up when their units clearly agree. Anything it can't read with
// confidence is kept as written.
package shopping

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type dimension int

const (
	none    dimension = iota // a bare count: "3 eggs"
	volume                   // in ml
	weight                   // in g
	counted                  // a unit of its own: cloves, cans, bunches
)

type unit struct {
	id     string // what it combines on
	dim    dimension
	factor float64 // to ml or g
	metric bool
	one    string // how it's written
	many   string
}

var units = map[string]unit{}

func addUnit(u unit, aliases ...string) {
	for _, a := range aliases {
		units[a] = u
	}
}

func init() {
	addUnit(unit{"tsp", volume, 4.92892, false, "tsp", "tsp"}, "teaspoon", "teaspoons", "tsp", "tsps", "t")
	addUnit(unit{"tbsp", volume, 14.7868, false, "tbsp", "tbsp"}, "tablespoon", "tablespoons", "tbsp", "tbsps", "tbs", "tbl", "T")
	addUnit(unit{"cup", volume, 236.588, false, "cup", "cups"}, "cup", "cups", "c")
	addUnit(unit{"floz", volume, 29.5735, false, "fl oz", "fl oz"}, "fluid ounce", "fluid ounces", "fl oz", "fl. oz")
	addUnit(unit{"pint", volume, 473.176, false, "pint", "pints"}, "pint", "pints", "pt")
	addUnit(unit{"quart", volume, 946.353, false, "quart", "quarts"}, "quart", "quarts", "qt")
	addUnit(unit{"gallon", volume, 3785.41, false, "gallon", "gallons"}, "gallon", "gallons", "gal")
	addUnit(unit{"ml", volume, 1, true, "ml", "ml"}, "ml", "milliliter", "milliliters", "millilitre", "millilitres")
	addUnit(unit{"l", volume, 1000, true, "l", "l"}, "l", "liter", "liters", "litre", "litres")
	addUnit(unit{"g", weight, 1, true, "g", "g"}, "g", "gram", "grams", "gr")
	addUnit(unit{"kg", weight, 1000, true, "kg", "kg"}, "kg", "kilogram", "kilograms")
	addUnit(unit{"oz", weight, 28.3495, false, "oz", "oz"}, "oz", "ounce", "ounces")
	addUnit(unit{"lb", weight, 453.592, false, "lb", "lb"}, "lb", "lbs", "pound", "pounds")
	for _, c := range [][3]string{
		{"clove", "cloves"}, {"can", "cans"}, {"bunch", "bunches"}, {"sprig", "sprigs"},
		{"slice", "slices"}, {"stalk", "stalks"}, {"head", "heads"}, {"package", "packages"},
		{"pinch", "pinches"}, {"dash", "dashes"}, {"stick", "sticks"}, {"sheet", "sheets"},
		{"jar", "jars"}, {"bottle", "bottles"}, {"bag", "bags"}, {"box", "boxes"},
		{"piece", "pieces"}, {"handful", "handfuls"}, {"ear", "ears"}, {"fillet", "fillets"},
		{"knob", "knobs"}, {"container", "containers"}, {"carton", "cartons"},
	} {
		addUnit(unit{c[0], counted, 1, false, c[0], c[1]}, c[0], c[1])
	}
	units["pkg"] = units["package"]
}

// item is one ingredient line, read.
type item struct {
	raw    string
	qty    float64
	hasQty bool
	unit   unit
	size   string // "15-ounce", from "1 (15-ounce) can"
	name   string
	key    string // what lines are combined on
	words  []string
}

var (
	fracs = strings.NewReplacer("½", " 1/2", "⅓", " 1/3", "⅔", " 2/3", "¼", " 1/4", "¾", " 3/4",
		"⅛", " 1/8", "⅜", " 3/8", "⅝", " 5/8", "⅞", " 7/8", "⅕", " 1/5", "⅙", " 1/6", "⁄", "/",
		"–", "-", "—", "-")
	numRe   = `(?:\d+/\d+|\d+(?:\.\d+)?(?:\s+\d+/\d+)?)`
	qtyRe   = regexp.MustCompile(`^(` + numRe + `)(?:\s*(?:-|to|or)\s*(` + numRe + `))?\s*`)
	sizeRe  = regexp.MustCompile(`^\(([^)]*)\)\s*`)
	parenRe = regexp.MustCompile(`\s*\([^)]*\)`)
	spaces  = regexp.MustCompile(`\s+`)
	slashRe = regexp.MustCompile(`([A-Za-z.])\s*/\s*(\d)`)
)

func parseNumber(s string) float64 {
	var total float64
	for _, f := range strings.Fields(s) {
		if a, b, ok := strings.Cut(f, "/"); ok {
			n, _ := strconv.ParseFloat(a, 64)
			d, _ := strconv.ParseFloat(b, 64)
			if d != 0 {
				total += n / d
			}
			continue
		}
		n, _ := strconv.ParseFloat(f, 64)
		total += n
	}
	return total
}

// parse reads one ingredient line.
func parse(line string) item {
	it := item{raw: strings.TrimSpace(line), unit: unit{factor: 1}}
	s := slashRe.ReplaceAllString(fracs.Replace(it.raw), "$1 /$2")
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	if m := qtyRe.FindStringSubmatch(s); m != nil {
		it.qty, it.hasQty = parseNumber(m[1]), true
		if m[2] != "" { // a range: buy for the top of it
			it.qty = parseNumber(m[2])
		}
		s = s[len(m[0]):]
		if m := sizeRe.FindStringSubmatch(s); m != nil {
			it.size = strings.TrimSpace(m[1])
			s = s[len(m[0]):]
		}
		s = it.takeUnit(s)
		// NYT writes both systems: "1 cup/200 grams sugar". Keep the first.
		if rest, ok := strings.CutPrefix(s, "/"); ok {
			if m := qtyRe.FindStringSubmatch(strings.TrimSpace(rest)); m != nil {
				var alt item
				if after := alt.takeUnit(strings.TrimSpace(rest)[len(m[0]):]); alt.unit.id != "" {
					s = after
				}
			}
		}
		// "1 tablespoon plus 1 teaspoon oil"
		if rest, ok := strings.CutPrefix(s, "plus "); ok && it.unit.id != "" {
			if m := qtyRe.FindStringSubmatch(rest); m != nil {
				var more item
				after := more.takeUnit(rest[len(m[0]):])
				if more.unit.dim == it.unit.dim && more.unit.dim != none && (more.unit.dim != counted || more.unit.id == it.unit.id) {
					it.qty += parseNumber(m[1]) * more.unit.factor / it.unit.factor
					s = after
				}
			}
		}
	}
	s = strings.TrimPrefix(s, "of ")
	// What follows the first comma is preparation: "onion, chopped".
	name, _, _ := strings.Cut(s, ",")
	name = strings.TrimSpace(parenRe.ReplaceAllString(name, ""))
	name = strings.TrimSuffix(name, ".")
	// "4 garlic cloves" reads like "4 cloves garlic".
	if it.hasQty && it.unit.id == "" {
		if f := strings.Fields(name); len(f) > 1 {
			if u, ok := units[strings.ToLower(f[len(f)-1])]; ok && u.dim == counted && u.id != "can" {
				it.unit = u
				name = strings.Join(f[:len(f)-1], " ")
			}
		}
	}
	it.name = name
	it.words = keyWords(name)
	it.key = strings.Join(it.words, " ")
	if it.key == "" {
		it.key = strings.ToLower(it.raw)
	}
	return it
}

// takeUnit reads a unit at the start of s, if there is one.
func (it *item) takeUnit(s string) string {
	f := strings.Fields(s)
	for n := 2; n >= 1; n-- {
		if len(f) < n {
			continue
		}
		cand := strings.TrimSuffix(strings.Join(f[:n], " "), ".")
		u, ok := units[cand] // exact first: "T" is a tablespoon, "t" a teaspoon
		if !ok && len(cand) > 1 {
			u, ok = units[strings.ToLower(cand)]
		}
		if ok && len(f) > n { // a unit with nothing after it is probably the ingredient
			it.unit = u
			return strings.Join(f[n:], " ")
		}
	}
	return s
}

// Words that don't change what you buy.
var ignored = map[string]bool{
	"fresh": true, "freshly": true, "large": true, "medium": true, "small": true,
	"chopped": true, "minced": true, "diced": true, "sliced": true, "grated": true, "shredded": true,
	"finely": true, "coarsely": true, "roughly": true, "thinly": true, "peeled": true, "crushed": true,
	"extra": true, "virgin": true, "kosher": true, "packed": true, "lightly": true,
	"about": true, "plus": true, "more": true, "for": true, "serving": true, "to": true, "taste": true,
	"optional": true, "trimmed": true, "halved": true, "quartered": true, "softened": true, "melted": true,
	"room": true, "temperature": true, "cold": true, "warm": true, "divided": true, "whole": true,
}

func keyWords(name string) []string {
	var out []string
	name = strings.NewReplacer("all-purpose", "", "all purpose", "").Replace(strings.ToLower(name))
	for _, w := range strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && r != '\''
	}) {
		w = strings.Trim(w, "'")
		if w == "" || ignored[w] || w == "a" || w == "an" || w == "the" {
			continue
		}
		out = append(out, singular(w))
	}
	return out
}

var irregular = map[string]string{"leaves": "leaf", "molasses": "molasses", "chilies": "chili",
	"chiles": "chile", "cookies": "cookie", "brownies": "brownie", "anchovies": "anchovy"}

func singular(w string) string {
	if s, ok := irregular[w]; ok {
		return s
	}
	switch {
	case len(w) < 4 || strings.HasSuffix(w, "ss") || strings.HasSuffix(w, "us") || strings.HasSuffix(w, "is"):
		return w
	case strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "oes"), strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "shes"),
		strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "xes"):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "s"):
		return w[:len(w)-1]
	}
	return w
}
