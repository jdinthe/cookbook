package shopping

import "strings"

// Rules are checked in order and the first match wins, so the specific ones
// ("peanut butter", "black pepper") come before the general ones ("butter",
// "pepper"). Words are singular, as keys are.
var rules = []struct {
	section string
	phrases []string
}{
	{"Pantry", []string{"peanut butter", "almond butter", "coconut milk", "coconut cream", "almond milk", "oat milk",
		"cream of tartar", "tomato paste", "tomato sauce", "canned tomato", "crushed tomato", "tomato puree",
		"breadcrumb", "bread crumb", "panko", "sun dried tomato", "dried fruit", "dried apricot", "chicken stock",
		"chicken broth", "beef stock", "beef broth", "vegetable stock", "vegetable broth", "fish sauce", "anchovy",
		"tuna", "black bean", "pinto bean", "kidney bean", "white bean", "cannellini bean", "chickpea", "lentil"}},
	{"Spices", []string{"salt", "black pepper", "white pepper", "pepper flake", "red pepper flake", "peppercorn",
		"cumin", "paprika", "turmeric", "cinnamon", "nutmeg", "cardamom", "chili powder", "chile powder", "cayenne",
		"garam masala", "curry powder", "allspice", "za'atar", "zaatar", "sumac", "bay leaf", "ground clove",
		"ground ginger", "ground coriander", "coriander seed", "fennel seed", "mustard seed", "cumin seed",
		"dried oregano", "dried thyme", "dried basil", "dried rosemary", "oregano", "vanilla", "saffron",
		"smoked paprika", "five spice", "star anise", "aleppo", "urfa", "gochugaru", "ground pepper", "spice", "seasoning"}},
	{"Meat & fish", []string{"chicken", "beef", "pork", "lamb", "turkey", "duck", "sausage", "bacon", "pancetta",
		"prosciutto", "ham", "chorizo", "guanciale", "steak", "brisket", "short rib", "veal", "shrimp", "prawn",
		"salmon", "cod", "halibut", "fish", "scallop", "mussel", "clam", "squid", "crab", "lobster", "tofu", "tempeh"}},
	{"Dairy & eggs", []string{"milk", "butter", "cream", "cheese", "parmesan", "parmigiano", "pecorino", "feta",
		"mozzarella", "ricotta", "burrata", "cheddar", "gruyère", "gruyere", "goat cheese", "halloumi", "mascarpone",
		"yogurt", "yoghurt", "egg", "buttermilk", "crème fraîche", "creme fraiche", "sour cream", "ghee", "labneh"}},
	{"Produce", []string{"onion", "red onion", "shallot", "garlic", "ginger", "scallion", "green onion", "leek",
		"tomato", "potato", "sweet potato", "carrot", "celery", "bell pepper", "jalapeño", "jalapeno",
		"serrano", "chile", "chili", "poblano", "lemon", "lime", "orange", "apple", "banana", "berry", "strawberry",
		"blueberry", "raspberry", "avocado", "cucumber", "zucchini", "squash", "pumpkin", "eggplant", "mushroom",
		"spinach", "kale", "lettuce", "cabbage", "broccoli", "broccolini", "cauliflower", "parsley", "cilantro",
		"basil", "mint", "dill", "thyme", "rosemary", "sage", "chive", "tarragon", "corn", "pea", "green bean",
		"asparagus", "beet", "radish", "fennel", "arugula", "chard", "bok choy", "pear", "peach", "plum", "mango",
		"grape", "pomegranate", "cherry", "fig", "melon", "watermelon", "lemongrass", "herb", "sprout",
		"zest", "juice"}},
	{"Bakery", []string{"bread", "baguette", "tortilla", "pita", "bun", "naan", "sourdough", "brioche", "ciabatta",
		"focaccia", "bagel", "flatbread", "croissant"}},
	{"Frozen", []string{"frozen", "ice cream"}},
	{"Pantry", []string{"flour", "sugar", "oil", "vinegar", "rice", "pasta", "spaghetti", "noodle", "bean",
		"stock", "broth", "sauce", "honey", "syrup", "molasses", "mustard", "mayonnaise", "mayo", "ketchup", "tahini",
		"miso", "nut", "almond", "walnut", "pecan", "peanut", "cashew", "pistachio", "hazelnut", "sesame", "seed",
		"oat", "cornstarch", "cornmeal", "polenta", "baking powder", "baking soda", "yeast", "chocolate", "cocoa",
		"raisin", "date", "wine", "water", "caper", "olive", "pickle", "harissa", "sriracha", "gochujang", "jam",
		"couscous", "quinoa", "farro", "barley", "bulgur", "orzo", "gelatin", "cracker", "chip", "coconut"}},
}

func sectionOf(words []string) string {
	key := " " + strings.Join(words, " ") + " "
	for _, r := range rules {
		for _, p := range r.phrases {
			if strings.Contains(key, " "+p+" ") {
				return r.section
			}
		}
	}
	return "Other"
}
