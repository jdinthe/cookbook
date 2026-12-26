# cookbook

A small, self-hosted recipe catalog for a household: search, ratings, photos,
and credit for the cook who wrote each recipe. Every recipe is available as
schema.org `Recipe` JSON, so other tools can use the collection.

It deliberately leaves out meal plans, shopping lists and scaling. Those can
be separate tools that read the JSON API.

## Run it locally

```sh
docker compose up --build              # http://localhost:8080, sign-in off
docker compose run --rm cookbook seed  # optional: made-up demo recipes
```

Data lives in `./dev-data`. To start over, delete that folder.

To try PDF import locally, export `ANTHROPIC_API_KEY` before running
`docker compose up`. The compose file passes it through.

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
