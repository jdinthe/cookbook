// Package importer turns recipe PDFs into draft recipes: it stores the PDF,
// asks Claude to read it, and fills in the draft for someone to review.
package importer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/jdinthe/cookbook/internal/recipe"
)

// Extractor reads a recipe out of a PDF.
type Extractor interface {
	Extract(ctx context.Context, pdf []byte) (recipe.Content, error)
}

// DefaultModel reads PDFs unless COOKBOOK_MODEL says otherwise.
const DefaultModel = "claude-sonnet-5-5"

// Claude extracts recipes with the Claude API.
type Claude struct {
	client anthropic.Client
	model  string
}

// NewClaude makes an Extractor. apiKey may be empty to use the SDK's usual
// credential lookup (ANTHROPIC_API_KEY).
func NewClaude(apiKey, model string, opts ...option.RequestOption) *Claude {
	if model == "" {
		model = DefaultModel
	}
	if apiKey != "" {
		opts = append(opts, option.WithAPIKey(apiKey))
	}
	return &Claude{client: anthropic.NewClient(opts...), model: model}
}

const instructions = `You transcribe recipes from PDFs (usually printouts of NYT Cooking recipe pages) into a household recipe catalog.

Copy the recipe exactly as printed. Do not rewrite, summarize, correct, convert units or invent anything. If a field isn't in the PDF, use null (or an empty list).

- name: the recipe title.
- authors: the cook(s) credited in the byline, without "By" (e.g. "By Melissa Clark and Yewande Komolafe" gives two names). Include "Adapted from" credits only if there is no other byline.
- source: the publication, e.g. "NYT Cooking" for cooking.nytimes.com, or a book title. null if unknown.
- url: the recipe's own web address if printed (NYT PDFs often print it in the header or footer), as a full https URL. null if absent.
- description: the headnote paragraph(s) above the ingredients, verbatim.
- yield, prep_time, cook_time, total_time: as printed ("4 servings", "1 hour 15 minutes").
- ingredients: one entry per ingredient line, verbatim. If ingredients are grouped ("For the sauce"), put the group name as its own entry ending with a colon, before its ingredients.
- steps: one entry per numbered step, verbatim, without the "Step 1" label.
- tips: any "Tip" or note paragraphs after the steps, verbatim. Leave out ratings, comment counts, nutrition panels, ads, and "Private notes".
- tags: up to 4 short lowercase tags that are plainly true from the recipe (e.g. "vegetarian", "dessert", "weeknight", "chicken"). Fewer is fine.
- category and cuisine: only if the PDF states them, else null.`

func nullable(t string) map[string]any { return map[string]any{"type": []string{t, "null"}} }

var strList = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}

// schema is the structured output Claude fills in.
var schema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"name":        map[string]any{"type": "string"},
		"authors":     strList,
		"source":      nullable("string"),
		"url":         nullable("string"),
		"description": nullable("string"),
		"yield":       nullable("string"),
		"prep_time":   nullable("string"),
		"cook_time":   nullable("string"),
		"total_time":  nullable("string"),
		"ingredients": strList,
		"steps":       strList,
		"tips":        strList,
		"tags":        strList,
		"category":    nullable("string"),
		"cuisine":     nullable("string"),
	},
	"required": []string{"name", "authors", "source", "url", "description", "yield", "prep_time", "cook_time",
		"total_time", "ingredients", "steps", "tips", "tags", "category", "cuisine"},
	"additionalProperties": false,
}

type extracted struct {
	Name        string   `json:"name"`
	Authors     []string `json:"authors"`
	Source      *string  `json:"source"`
	URL         *string  `json:"url"`
	Description *string  `json:"description"`
	Yield       *string  `json:"yield"`
	PrepTime    *string  `json:"prep_time"`
	CookTime    *string  `json:"cook_time"`
	TotalTime   *string  `json:"total_time"`
	Ingredients []string `json:"ingredients"`
	Steps       []string `json:"steps"`
	Tips        []string `json:"tips"`
	Tags        []string `json:"tags"`
	Category    *string  `json:"category"`
	Cuisine     *string  `json:"cuisine"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// Content turns Claude's answer into recipe content. Tips go after the
// headnote, since the household's notes field is theirs.
func (e extracted) Content() recipe.Content {
	desc := str(e.Description)
	for _, t := range e.Tips {
		if t = strings.TrimSpace(t); t != "" {
			if !strings.HasPrefix(strings.ToLower(t), "tip") {
				t = "Tip: " + t
			}
			desc = strings.TrimSpace(desc + "\n\n" + t)
		}
	}
	c := recipe.Content{
		Name: e.Name, Authors: e.Authors, Source: str(e.Source), URL: str(e.URL), Description: desc,
		Yield: str(e.Yield), PrepTime: str(e.PrepTime), CookTime: str(e.CookTime), TotalTime: str(e.TotalTime),
		Ingredients: e.Ingredients, Steps: e.Steps, Tags: e.Tags, Category: str(e.Category), Cuisine: str(e.Cuisine),
	}
	c.Normalize()
	if c.URL != "" && !strings.HasPrefix(c.URL, "http") {
		c.URL = "https://" + c.URL
	}
	return c
}

// ErrDeclined is returned when Claude declines to read a PDF.
var ErrDeclined = errors.New("Claude declined to read this PDF")

// Extract sends the PDF to Claude and returns the recipe in it.
func (c *Claude) Extract(ctx context.Context, pdf []byte) (recipe.Content, error) {
	resp, err := c.client.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: instructions}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(
				anthropic.NewBetaDocumentBlock(anthropic.BetaBase64PDFSourceParam{Data: base64.StdEncoding.EncodeToString(pdf)}),
				anthropic.NewBetaTextBlock("Transcribe the recipe in this PDF."),
			),
		},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortMedium,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
		// If a safety check declines the request, let the API retry it on a
		// suitable model instead of failing the import.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return recipe.Content{}, fmt.Errorf("the Claude API said %d: %s", apiErr.StatusCode, shortAPIError(apiErr))
		}
		return recipe.Content{}, fmt.Errorf("reaching the Claude API: %w", err)
	}
	switch resp.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return recipe.Content{}, ErrDeclined
	case anthropic.BetaStopReasonMaxTokens:
		return recipe.Content{}, errors.New("the recipe was too long to read in one go")
	}
	var text strings.Builder
	for _, b := range resp.Content {
		if t, ok := b.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	return parse(text.String())
}

func parse(text string) (recipe.Content, error) {
	var e extracted
	if err := json.Unmarshal([]byte(text), &e); err != nil {
		return recipe.Content{}, fmt.Errorf("Claude's answer wasn't valid JSON: %w", err)
	}
	if strings.TrimSpace(e.Name) == "" {
		return recipe.Content{}, errors.New("no recipe found in this PDF")
	}
	return e.Content(), nil
}

func shortAPIError(e *anthropic.Error) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(e.RawJSON()), &body) == nil && body.Error.Message != "" {
		return body.Error.Message
	}
	return e.Error()
}
