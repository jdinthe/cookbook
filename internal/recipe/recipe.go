// Package recipe holds the recipe model, its normalization rules, and its
// schema.org Recipe form.
package recipe

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Status of a recipe. Drafts come from imports and wait for review.
const (
	StatusDraft = "draft"
	StatusSaved = "saved"
)

// Import states of a draft.
const (
	ImportQueued  = "queued"
	ImportReading = "reading"
	ImportReady   = "ready"
	ImportFailed  = "failed"
)

// Content is the part of a recipe that a person edits. It is what the
// editor form shows and what is stored as the recipe's document.
type Content struct {
	Name        string   `json:"name"`
	Authors     []string `json:"authors,omitempty"` // the cook(s)
	Source      string   `json:"source,omitempty"`  // NYT Cooking, a book title, Grandma
	URL         string   `json:"url,omitempty"`
	Description string   `json:"description,omitempty"`
	Yield       string   `json:"yield,omitempty"`
	PrepTime    string   `json:"prep_time,omitempty"` // as printed: "20 minutes"
	CookTime    string   `json:"cook_time,omitempty"`
	TotalTime   string   `json:"total_time,omitempty"`
	Ingredients []string `json:"ingredients,omitempty"` // one line each; group headers are lines too
	Steps       []string `json:"steps,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Category    string   `json:"category,omitempty"`
	Cuisine     string   `json:"cuisine,omitempty"`
	Notes       string   `json:"notes,omitempty"` // the household's own notes
}

// Photo is one stored photo of a recipe.
type Photo struct {
	ID       int64
	Position int
	Width    int
	Height   int
}

// Recipe is a stored recipe: the content plus what the app keeps about it.
type Recipe struct {
	ID        int64
	Slug      string
	Status    string
	Rating    int // 0 = not rated, else 1-5
	AddedBy   string
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt *time.Time
	Original  string // file name of the imported PDF under originals/, if any
	// Import progress of a draft: queued, reading, ready or failed ("" for
	// recipes not imported).
	ImportState string
	ImportError string
	// AutoSave: once read, the import goes straight into the cookbook
	// (unless it looks like a duplicate) instead of waiting for review.
	AutoSave bool
	Photos   []Photo
	Content
}

// Cover is the first photo, if any.
func (r *Recipe) Cover() *Photo {
	if len(r.Photos) == 0 {
		return nil
	}
	return &r.Photos[0]
}

// Byline is "Melissa Clark and Yewande Komolafe".
func (c *Content) Byline() string { return JoinNames(c.Authors) }

// JoinNames joins names as "A", "A and B" or "A, B and C".
func JoinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
}

// Normalize tidies content in place: it trims every field, drops empty lines
// and duplicate tags, and splits one-line multi-author bylines.
func (c *Content) Normalize() {
	c.Name = clean(c.Name)
	c.Source = clean(c.Source)
	c.URL = strings.TrimSpace(c.URL)
	c.Description = strings.TrimSpace(c.Description)
	c.Yield = clean(c.Yield)
	c.PrepTime = clean(c.PrepTime)
	c.CookTime = clean(c.CookTime)
	c.TotalTime = clean(c.TotalTime)
	c.Category = clean(c.Category)
	c.Cuisine = clean(c.Cuisine)
	c.Notes = strings.TrimSpace(c.Notes)

	var authors []string
	for _, a := range c.Authors {
		authors = append(authors, SplitAuthors(a)...)
	}
	c.Authors = dedupe(authors)
	c.Ingredients = lines(c.Ingredients)
	c.Steps = lines(c.Steps)
	var tags []string
	for _, t := range c.Tags {
		for _, p := range strings.Split(t, ",") {
			if p = clean(p); p != "" {
				tags = append(tags, strings.ToLower(p))
			}
		}
	}
	c.Tags = dedupe(tags)
}

// Validate reports what must be fixed before the recipe can be saved.
func (c *Content) Validate() error {
	if c.Name == "" {
		return fmt.Errorf("a recipe needs a title")
	}
	if c.URL != "" && !strings.HasPrefix(c.URL, "http://") && !strings.HasPrefix(c.URL, "https://") {
		return fmt.Errorf("the original URL should start with http:// or https://")
	}
	return nil
}

var byPrefix = regexp.MustCompile(`(?i)^\s*(recipe\s+)?by\s+`)
var authorSep = regexp.MustCompile(`(?i)\s*(?:,|\band\b|&)\s*`)

// SplitAuthors turns a byline such as "By Melissa Clark and Yewande Komolafe"
// into names.
func SplitAuthors(s string) []string {
	s = byPrefix.ReplaceAllString(clean(s), "")
	var out []string
	for _, p := range authorSep.Split(s, -1) {
		if p = clean(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Key folds a name or tag for matching: lowercase, accents removed, and only
// letters and digits separated by single dashes. "Melissa  Clark" and
// "melissa clark" share the key "melissa-clark". It doubles as the URL slug.
func Key(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFKD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(unicode.ToLower(r))
		default:
			dash = true
		}
	}
	return b.String()
}

// Slug is the URL slug for a title, limited in length.
func Slug(name string) string {
	s := Key(name)
	if len(s) > 60 {
		s = s[:60]
		if i := strings.LastIndexByte(s, '-'); i > 20 {
			s = s[:i]
		}
	}
	if s == "" {
		s = "recipe"
	}
	return s
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func lines(in []string) []string {
	var out []string
	for _, l := range in {
		for _, p := range strings.Split(l, "\n") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		k := Key(s)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, s)
	}
	return out
}

var durPart = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?|½|¼|¾)\s*(days?|d|hours?|hrs?|h|minutes?|mins?|m)\b`)

// ISODuration converts "1 hour 15 minutes" or "1½ hours" to "PT1H15M". It
// returns "" when the text isn't a plain duration ("overnight", "about an hour").
func ISODuration(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), "1½", "1.5")
	s = strings.ReplaceAll(s, "½", ".5")
	matches := durPart.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return ""
	}
	// Everything but the matched parts must be filler, or the text says more
	// than a duration ("plus overnight chilling").
	rest := strings.ToLower(durPart.ReplaceAllString(s, ""))
	rest = strings.NewReplacer("and", "", ",", "", "about", "", "+", "").Replace(rest)
	if strings.TrimSpace(rest) != "" {
		return ""
	}
	var mins float64
	for _, m := range matches {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return ""
		}
		switch u := strings.ToLower(m[2]); {
		case strings.HasPrefix(u, "d"):
			mins += n * 24 * 60
		case strings.HasPrefix(u, "h"):
			mins += n * 60
		default:
			mins += n
		}
	}
	total := int(mins + 0.5)
	if total <= 0 {
		return ""
	}
	out := "PT"
	if h := total / 60; h > 0 {
		out += strconv.Itoa(h) + "H"
	}
	if m := total % 60; m > 0 {
		out += strconv.Itoa(m) + "M"
	}
	return out
}

// IsHeading says whether an ingredient line is a group heading, like
// "For the dressing:" or "Topping:".
func IsHeading(l string) bool {
	if len(l) > 60 {
		return false
	}
	if strings.HasSuffix(l, ":") {
		return true
	}
	lower := strings.ToLower(l)
	return strings.HasPrefix(lower, "for the ") && !strings.ContainsAny(l, "0123456789")
}
