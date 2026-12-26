package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"

	"github.com/jdinthe/cookbook/internal/recipe"
	"github.com/jdinthe/cookbook/internal/store"
	"github.com/jdinthe/cookbook/internal/web"
)

// Made-up recipes and cooks for local previews. The photos are drawn here:
// a plate on a table, nothing more.
var demo = []struct {
	c      recipe.Content
	rating int
	photos int
}{
	{recipe.Content{
		Name: "Weeknight Shakshuka", Authors: []string{"Ruth Alder"}, Source: "Demo Kitchen",
		Description: "Eggs poached in a peppery tomato sauce. Make the sauce ahead and this is a fifteen-minute dinner.",
		Yield:       "4 servings", TotalTime: "35 minutes",
		Ingredients: []string{"3 tablespoons olive oil", "1 large onion, sliced", "2 red bell peppers, sliced", "3 garlic cloves, sliced", "1 teaspoon ground cumin", "1 teaspoon sweet paprika", "1 (28-ounce) can whole tomatoes", "6 large eggs", "Crumbled feta and cilantro, for serving"},
		Steps:       []string{"Heat the oil in a large skillet over medium-low. Add the onion and peppers and cook until very soft, about 20 minutes.", "Add the garlic, cumin and paprika and cook 1 minute. Add the tomatoes, crushing them with your hands, and simmer until thickened, about 10 minutes. Season with salt.", "Make six wells in the sauce and crack an egg into each. Cover and cook until the whites are just set, 5 to 8 minutes.", "Top with feta and cilantro and serve with bread."},
		Tags:        []string{"eggs", "vegetarian", "weeknight"}, Category: "Dinner", Cuisine: "North African",
		Notes: "Doubled the cumin. Great with the sourdough from the corner bakery.",
	}, 5, 2},
	{recipe.Content{
		Name: "Brown Butter Chocolate Chip Cookies", Authors: []string{"Hannah Okafor"}, Source: "Demo Kitchen",
		Yield: "24 cookies", PrepTime: "20 minutes", TotalTime: "1 hour, plus chilling",
		Ingredients: []string{"1 cup unsalted butter", "1 cup dark brown sugar", "½ cup granulated sugar", "2 large eggs", "2 teaspoons vanilla extract", "2¼ cups all-purpose flour", "1 teaspoon baking soda", "1 teaspoon kosher salt", "8 ounces bittersweet chocolate, chopped", "Flaky salt"},
		Steps:       []string{"Brown the butter in a saucepan until it smells nutty; cool 15 minutes.", "Whisk in both sugars, then the eggs and vanilla.", "Stir in the flour, baking soda and salt, then the chocolate. Chill the dough at least 1 hour.", "Bake 2-tablespoon scoops at 350°F until golden at the edges, 10 to 12 minutes. Sprinkle with flaky salt."},
		Tags:        []string{"dessert", "baking"}, Category: "Dessert",
	}, 4, 1},
	{recipe.Content{
		Name: "Grandma Jo's Pierogi", Authors: []string{"Grandma Jo"}, Source: "Family recipe",
		Description: "The Christmas Eve pierogi. Make a double batch and freeze half.",
		Yield:       "About 48",
		Ingredients: []string{"For the dough:", "4 cups flour", "1 cup sour cream", "2 eggs", "½ cup warm water", "For the filling:", "2 pounds russet potatoes", "8 ounces farmer's cheese", "1 onion, finely chopped and fried in butter"},
		Steps:       []string{"Mix the dough until smooth, wrap and rest 30 minutes.", "Boil and mash the potatoes; mix with the cheese and onion. Season well.", "Roll the dough thin, cut 3-inch rounds, fill and pinch closed.", "Boil in batches until they float, then fry in butter."},
		Tags:        []string{"holiday", "family"}, Cuisine: "Polish",
		Notes: "Grandma used a juice glass to cut the rounds.",
	}, 5, 0},
	{recipe.Content{
		Name: "Charred Broccoli With Lemon and Chile", Authors: []string{"Tomás Reyes"}, Source: "Demo Kitchen",
		Yield: "4 servings", TotalTime: "25 minutes",
		Ingredients: []string{"2 heads broccoli, cut into long florets", "3 tablespoons olive oil", "1 lemon", "½ teaspoon red-pepper flakes", "¼ cup toasted almonds"},
		Steps:       []string{"Heat the oven to 450°F.", "Toss the broccoli with oil and salt and roast until charred in spots, 18 to 20 minutes.", "Toss with lemon zest and juice, pepper flakes and almonds."},
		Tags:        []string{"vegetarian", "side", "weeknight"}, Category: "Side",
	}, 0, 1},
	{recipe.Content{
		Name: "Coconut Red Lentil Dal", Authors: []string{"Priya Natarajan"}, Source: "The Weeknight Book (demo)",
		Yield: "6 servings", TotalTime: "40 minutes",
		Ingredients: []string{"1½ cups red lentils, rinsed", "1 (13-ounce) can coconut milk", "1 tablespoon grated ginger", "3 garlic cloves, grated", "1 teaspoon ground turmeric", "2 tablespoons ghee", "1 teaspoon cumin seeds", "10 curry leaves"},
		Steps:       []string{"Simmer the lentils with 4 cups water, the coconut milk, ginger, garlic and turmeric until creamy, about 25 minutes.", "Heat the ghee, add the cumin seeds and curry leaves, and pour the sizzling oil over the dal."},
		Tags:        []string{"vegetarian", "weeknight", "freezer"}, Cuisine: "Indian",
	}, 4, 1},
	{recipe.Content{
		Name: "Slow-Roasted Salmon With Herbs", Authors: []string{"Ruth Alder"}, Source: "Demo Kitchen",
		Yield: "4 servings", TotalTime: "30 minutes",
		Ingredients: []string{"1½ pounds salmon fillet", "2 tablespoons olive oil", "1 cup mixed soft herbs", "1 lemon"},
		Steps:       []string{"Heat the oven to 275°F.", "Rub the salmon with oil and salt and roast until it just flakes, 20 to 25 minutes.", "Scatter with herbs and lemon."},
		Tags:        []string{"fish", "weeknight"}, Category: "Dinner",
	}, 3, 1},
	{recipe.Content{
		Name: "Olive Oil Cake", Authors: []string{"Hannah Okafor", "Ruth Alder"}, Source: "Demo Kitchen",
		Yield: "One 9-inch cake", TotalTime: "1 hour 15 minutes",
		Ingredients: []string{"1¾ cups flour", "1 cup sugar", "1 teaspoon baking powder", "3 eggs", "1 cup olive oil", "1 cup whole milk", "Zest of 2 oranges"},
		Steps:       []string{"Heat the oven to 350°F and oil a 9-inch pan.", "Whisk the dry ingredients; whisk in the eggs, oil, milk and zest.", "Bake until a tester comes out clean, about 45 minutes."},
		Tags:        []string{"dessert", "baking"}, Category: "Dessert",
	}, 0, 0},
}

func seed(ctx context.Context, st *store.Store, srv *web.Server) error {
	rng := rand.New(rand.NewPCG(7, 11))
	for i, d := range demo {
		c := d.c
		c.Normalize()
		id, err := st.Create(ctx, &recipe.Recipe{Content: c, Rating: d.rating, AddedBy: "Demo"})
		if err != nil {
			return err
		}
		for p := 0; p < d.photos; p++ {
			if err := srv.AddPhoto(ctx, id, platePhoto(rng, i+p)); err != nil {
				return err
			}
		}
		fmt.Printf("added %d: %s\n", id, c.Name)
	}
	return nil
}

// platePhoto draws a plate of something on a wooden table.
func platePhoto(rng *rand.Rand, n int) []byte {
	const w, h = 1600, 1200
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	foods := [][3]float64{{196, 72, 48}, {214, 160, 72}, {96, 140, 70}, {170, 110, 60}, {222, 190, 120}}
	food := foods[n%len(foods)]
	table := [3]float64{120 + rng.Float64()*30, 86 + rng.Float64()*20, 60}
	type blob struct{ x, y, r float64 }
	var blobs []blob
	for i := 0; i < 14; i++ {
		a, d := rng.Float64()*2*math.Pi, rng.Float64()*260
		blobs = append(blobs, blob{w/2 + math.Cos(a)*d, h/2 + math.Sin(a)*d*0.8, 40 + rng.Float64()*70})
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x), float64(y)
			grain := 0.88 + 0.12*math.Sin(fy/9+math.Sin(fx/140)*3)
			c := [3]float64{table[0] * grain, table[1] * grain, table[2] * grain}
			dx, dy := (fx-w/2)/430, (fy-h/2)/380
			if r := math.Hypot(dx, dy); r < 1 {
				shade := 1 - 0.1*r
				c = [3]float64{240 * shade, 236 * shade, 226 * shade}
				if r > 0.92 {
					c = [3]float64{222, 216, 204}
				}
				for _, b := range blobs {
					if d := math.Hypot(fx-b.x, fy-b.y); d < b.r {
						k := 0.75 + 0.25*(1-d/b.r)
						c = [3]float64{food[0] * k, food[1] * k, food[2] * k}
					}
				}
			}
			v := 1 - 0.35*math.Pow(math.Hypot(fx/w-0.5, fy/h-0.5)*1.4, 2) // vignette
			img.Set(x, y, color.RGBA{clamp(c[0] * v), clamp(c[1] * v), clamp(c[2] * v), 255})
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: 88})
	return b.Bytes()
}

func clamp(v float64) uint8 {
	return uint8(math.Max(0, math.Min(255, v)))
}
