package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/jdinthe/cookbook/internal/recipe"
)

var funcs = template.FuncMap{
	"seq": func(from, to int) []int {
		var out []int
		for i := from; i <= to; i++ {
			out = append(out, i)
		}
		return out
	},
	"lines": func(l []string) string { return strings.Join(l, "\n") },
	"add":   func(a, b int) int { return a + b },
	"join":  strings.Join,
	"date":  func(t time.Time) string { return t.Format("Jan 2, 2006") },
	"thumb": func(p *recipe.Photo) string { return fmt.Sprintf("/photos/%d_thumb.jpg", p.ID) },
	"full":  func(p recipe.Photo) string { return fmt.Sprintf("/photos/%d.jpg", p.ID) },
	"small": func(p recipe.Photo) string { return fmt.Sprintf("/photos/%d_thumb.jpg", p.ID) },
	"key":   recipe.Key,
	"initials": func(name string) string {
		var out []rune
		for _, w := range strings.Fields(name) {
			r := []rune(w)[0]
			if unicode.IsLetter(r) && !isSmallWord(w) {
				out = append(out, unicode.ToUpper(r))
			}
			if len(out) == 2 {
				break
			}
		}
		return string(out)
	},
	"tone":     func(id int64) int { return int(id % 4) },
	"sections": sections,
	"steps":    steps,
	"jsonld": func(v any) template.JS {
		b, _ := json.Marshal(v)
		// Keep "</script>" in a recipe from ending the script element.
		return template.JS(strings.ReplaceAll(string(b), "</", `<\/`))
	},
	"without": func(q url.Values, keys ...string) string {
		c := url.Values{}
		for k, v := range q {
			c[k] = v
		}
		for _, k := range keys {
			c.Del(k)
		}
		if len(c) == 0 {
			return "?"
		}
		return "?" + c.Encode()
	},
	"plural": func(n int, one, many string) string {
		if n == 1 {
			return fmt.Sprintf("%d %s", n, one)
		}
		return fmt.Sprintf("%d %s", n, many)
	},
	"daysLeft": func(t *time.Time) int {
		if t == nil {
			return TrashDays
		}
		left := TrashDays - int(time.Since(*t).Hours()/24)
		if left < 0 {
			return 0
		}
		return left
	},
	"hostOf": func(s string) string {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return s
		}
		return strings.TrimPrefix(u.Host, "www.")
	},
}

func isSmallWord(w string) bool {
	switch strings.ToLower(w) {
	case "a", "an", "the", "and", "with", "of", "in", "on", "for", "&":
		return true
	}
	return false
}

// Section is a run of ingredients under an optional heading ("For the sauce").
type Section struct {
	Heading string
	Items   []string
}

// sections groups ingredient lines under the headings among them: short
// lines ending in ":" or starting with "For the".
func sections(lines []string) []Section {
	var out []Section
	cur := Section{}
	for _, l := range lines {
		if isHeading(l) {
			if cur.Heading != "" || len(cur.Items) > 0 {
				out = append(out, cur)
			}
			cur = Section{Heading: strings.TrimSuffix(l, ":")}
			continue
		}
		cur.Items = append(cur.Items, l)
	}
	if cur.Heading != "" || len(cur.Items) > 0 {
		out = append(out, cur)
	}
	return out
}

func isHeading(l string) bool {
	if len(l) > 60 {
		return false
	}
	if strings.HasSuffix(l, ":") {
		return true
	}
	lower := strings.ToLower(l)
	return strings.HasPrefix(lower, "for the ") && !strings.ContainsAny(l, "0123456789")
}

// steps drops a leading "Step 3" or "3." from each step, since the list
// numbers them.
func steps(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		t := strings.TrimSpace(l)
		lower := strings.ToLower(t)
		if strings.HasPrefix(lower, "step ") {
			rest := strings.TrimLeft(t[5:], "0123456789")
			if len(rest) < len(t)-5 {
				t = strings.TrimLeft(rest, " .:)-–")
			}
		} else if i := strings.IndexAny(t, ".)"); i > 0 && i <= 2 && strings.Trim(t[:i], "0123456789") == "" {
			t = strings.TrimSpace(t[i+1:])
		}
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
