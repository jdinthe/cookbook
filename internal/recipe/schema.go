package recipe

import (
	"fmt"
	"strings"
	"time"
)

// SchemaOrg is the recipe as a schema.org Recipe document. baseURL is the
// site's public address, used for the recipe and photo URLs.
func (r *Recipe) SchemaOrg(baseURL string) map[string]any {
	baseURL = strings.TrimRight(baseURL, "/")
	doc := map[string]any{
		"@context": "https://schema.org",
		"@type":    "Recipe",
		"@id":      fmt.Sprintf("%s/recipes/%d", baseURL, r.ID),
		"name":     r.Name,
	}
	if len(r.Authors) > 0 {
		var people []map[string]any
		for _, a := range r.Authors {
			people = append(people, map[string]any{"@type": "Person", "name": a})
		}
		doc["author"] = people
	}
	if r.Source != "" {
		doc["publisher"] = map[string]any{"@type": "Organization", "name": r.Source}
	}
	if r.URL != "" {
		doc["isBasedOn"] = r.URL
	}
	set := func(k, v string) {
		if v != "" {
			doc[k] = v
		}
	}
	set("description", r.Description)
	set("recipeYield", r.Yield)
	set("prepTime", ISODuration(r.PrepTime))
	set("cookTime", ISODuration(r.CookTime))
	set("totalTime", ISODuration(r.TotalTime))
	set("recipeCategory", r.Category)
	set("recipeCuisine", r.Cuisine)
	if len(r.Ingredients) > 0 {
		doc["recipeIngredient"] = r.Ingredients
	}
	if len(r.Steps) > 0 {
		var steps []map[string]any
		for _, s := range r.Steps {
			steps = append(steps, map[string]any{"@type": "HowToStep", "text": s})
		}
		doc["recipeInstructions"] = steps
	}
	if len(r.Tags) > 0 {
		doc["keywords"] = strings.Join(r.Tags, ", ")
	}
	if len(r.Photos) > 0 {
		var imgs []map[string]any
		for _, p := range r.Photos {
			imgs = append(imgs, map[string]any{
				"@type":  "ImageObject",
				"url":    fmt.Sprintf("%s/photos/%d.jpg", baseURL, p.ID),
				"width":  p.Width,
				"height": p.Height,
			})
		}
		doc["image"] = imgs
	}
	if !r.CreatedAt.IsZero() {
		doc["dateCreated"] = r.CreatedAt.UTC().Format(time.RFC3339)
		doc["dateModified"] = r.UpdatedAt.UTC().Format(time.RFC3339)
	}

	// What schema.org has no field for. Times are also kept as printed,
	// since "overnight" has no ISO form.
	x := map[string]any{"id": r.ID, "status": r.Status}
	if r.Rating > 0 {
		x["rating"] = r.Rating
	} else {
		x["rating"] = nil
	}
	if r.Notes != "" {
		x["notes"] = r.Notes
	}
	if r.AddedBy != "" {
		x["added_by"] = r.AddedBy
	}
	if r.Original != "" {
		x["original"] = fmt.Sprintf("%s/recipes/%d/original.pdf", baseURL, r.ID)
	}
	times := map[string]string{}
	for k, v := range map[string]string{"prep": r.PrepTime, "cook": r.CookTime, "total": r.TotalTime} {
		if v != "" {
			times[k] = v
		}
	}
	if len(times) > 0 {
		x["times"] = times
	}
	doc["x-cookbook"] = x
	return doc
}
