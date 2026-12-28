# cookbook

A small, self-hosted recipe catalog for a household: search, ratings, photos,
and credit for the cook who wrote each recipe. Every recipe is available as
schema.org `Recipe` JSON, so other tools can use the collection.

It deliberately leaves out meal plans and scaling. Those can be separate
tools that read the JSON API.

## Run it locally

```sh
docker compose up --build              # http://localhost:8080, sign-in off
docker compose run --rm cookbook seed  # optional: made-up demo recipes
```

Data lives in `./dev-data`. To start over, delete that folder.

To try PDF import locally, export `ANTHROPIC_API_KEY` before running
`docker compose up`. The compose file passes it through.

Imports also take the dish photo from the PDF when there is one. (NYT Cooking's
print view usually leaves it out.) This needs `poppler-utils`, which the image
includes. To do the same for recipes imported earlier that have no photo, run
`cookbook photos`, or `cookbook photos 12 34` for particular recipes.

## Settings

Settings are read from environment variables. The full list is at the top of
[`main.go`](main.go). The main ones:

| Variable | |
|---|---|
| `COOKBOOK_BASE_URL` | Public address, such as `https://cookbook.example.com` |
| `COOKBOOK_OIDC_ISSUER`, `COOKBOOK_OIDC_CLIENT_ID`, `COOKBOOK_OIDC_CLIENT_SECRET` | Sign-in through any OpenID Connect provider. The callback is `<base>/auth/callback`. |
| `COOKBOOK_OIDC_GROUP` | Optional: only members of this group may sign in |
| `COOKBOOK_API_TOKENS` | Optional, comma-separated: read-only tokens for `/api` and `/export.zip` |
| `ANTHROPIC_API_KEY` | Turns on PDF import: Claude reads each PDF into a draft for review |
| `COOKBOOK_MODEL` | Model that reads PDFs (default `claude-sonnet-5-5`) |
| `COOKBOOK_DEV_USER` | Turns sign-in **off** and acts as this name. For local development only. |

## Lists

A list is a named set of recipes, shared by everyone who can sign in. A recipe
can be on any number of lists. A list's page combines the ingredients of its
recipes into one shopping list:

- Lines for the same ingredient merge, and amounts add up when the units
  agree: tablespoons with cups, ounces with pounds, cans of the same size.
  Anything it can't read stays as written.
- Lines are grouped by store section, guessed from a word list in
  `internal/shopping/sections.go`.
- Crossed-off lines are saved, so everyone sees the same list.

Each list downloads as `/lists/{id}/list.md` (an Obsidian note with task
checkboxes and links back to the recipes), `list.txt` (only what's still left
to buy) or `list.json`. Print it, or save it as a PDF, from the browser.

## Data

Everything lives under `/data`:

- `cookbook.db`: SQLite.
- `photos/`: resized JPEGs, with EXIF and location data removed.
- `originals/`: imported PDFs.

To back up:

- Run `cookbook backup /path/copy.db`, which writes a consistent copy of the
  database even while the app is running.
- Copy `photos/` and `originals/` as they are.

`/export.zip` downloads every recipe as JSON, with its photos and PDFs.

## API

| | |
|---|---|
| `GET /api/recipes?q=&cook=&tag=&source=&min_rating=&sort=&limit=&offset=` | Search; returns summaries |
| `GET /api/recipes/{id}` | One schema.org `Recipe`. App fields such as rating and notes are under `x-cookbook`. |
| `GET /api/cooks` | Every cook, with a recipe count |
| `PUT /api/recipes/{id}/rating` | `{"rating": 1-5}`, or `null` to clear |
| `GET /export.zip` | Everything |

Requests can use a signed-in session or `Authorization: Bearer <token>`.
Tokens are read-only.
