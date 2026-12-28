# cookbook: spec (draft)

A small, self-hosted recipe catalog. Its main job is turning NYT Cooking PDFs
into searchable recipe cards that credit the cook. It is a recipe box, not a
kitchen manager: it has no scaling, no meal plans and no shopping lists.

It is meant to replace Mealie at cookbook.jld.sh.

## Goals

1. **Import a PDF and get a clean recipe.** Upload one or many NYT Cooking
   PDFs. Each one becomes a draft that she reviews, fixes and saves.
2. **Authorship is a core field.** Every recipe records who wrote it (the
   cook) and where it came from (NYT Cooking, a cookbook, Grandma). It also
   records who added it to the catalog, separately.
3. **Simple search.** One search box over titles, cooks, ingredients and
   notes, plus filters for cook, tag and source.
4. **Readable on a phone in the kitchen.**
5. **Open data.** Each recipe is stored as a schema.org `Recipe` JSON
   document. Other tools, such as a future shopping list, read that JSON, and
   exporting means copying files.

## Non-goals (v1)

- Scaling, unit conversion, or splitting an ingredient into amount, unit and
  food. Ingredients and steps are plain lines of text.
- Meal planning and shopping lists. Those can be separate tools that read the
  JSON.
- Public sharing, multiple households, and fine-grained permissions.
- Offline use or a native app.

## Data model

The source of truth is one schema.org `Recipe` JSON document per recipe. The
fields we use:

| schema.org field | Meaning in cookbook |
|---|---|
| `name` | Title |
| `author` | The cook: a `Person` with a `name`, or several. Required on save; "Unknown" is allowed. |
| `publisher` | The source: an `Organization` such as "NYT Cooking", or a book title |
| `isBasedOn` / `url` | Original URL, if known |
| `description` | Headnote or short blurb |
| `recipeYield`, `prepTime`, `cookTime`, `totalTime` | As printed; times use ISO 8601 durations |
| `recipeIngredient` | `[]string`, one line each. Group headers such as "For the sauce:" are kept as lines. |
| `recipeInstructions` | `[]HowToStep`, one step each |
| `keywords` | Tags |
| `recipeCategory`, `recipeCuisine` | Optional |
| `image` | `[]ImageObject` for local photos; the first one is the cover |
| `comment` / extension | Her own notes, which are kept apart from the printed recipe |

Recipes also carry app fields that are not schema.org. They are stored in
columns and included in the JSON under an `x-cookbook` key:
`id`, `slug`, `created_at`, `updated_at`, `added_by`, `status`
(`draft` | `saved`), `rating`, and `original` (the path to the uploaded PDF).

`rating` is the household's own rating: a whole number of stars from 1 to 5,
or `null` for not rated yet. It is not emitted as schema.org
`aggregateRating`, because that field is meant for public reviews.

### Storage

- **SQLite**, using `modernc.org/sqlite` (pure Go, with FTS5).
  - `recipes` table: `id`, `slug`, `status`, `json`, plus copies of
    `name`, `author_key`, `author_name`, `publisher`, `created_at`,
    `updated_at`, `added_by` and `rating`, kept for sorting and filtering.
  - `recipe_photos` table: `id`, `recipe_id`, `position`, `file`,
    `width`, `height`.
  - `recipe_tags` table: `recipe_id`, `tag`.
  - `recipes_fts` (FTS5) over name, author, publisher, ingredients,
    instructions, description, notes and tags.
  - `author_key` is the cook's name case-folded with spacing normalized. It
    keeps "Melissa Clark" and "melissa clark" together, and it is the
    groundwork for "more by this cook".
- **Files** under `/data`:
  - `photos/{photo_id}.jpg` and `photos/{photo_id}_thumb.jpg`
  - `originals/{id}.pdf`: the uploaded PDF, kept so a recipe can be
    re-imported or checked against the original.

## Import

### PDF (the main path)

1. She uploads one or more PDFs, in bulk or from a phone.
2. For each PDF, the server stores the original and creates a **draft**. It
   then calls Claude in the background.
3. The Claude call:
   - Model: `claude-opus-5-5` by default, configurable with
     `COOKBOOK_MODEL`.
   - Input: the PDF sent as a native document block. This handles scanned
     PDFs without separate text extraction.
   - Output: structured JSON matching our Recipe schema. Output must be
     **verbatim**: no rewriting, no invented fields, `null` when a field is
     missing. The cook comes from the byline ("By Melissa Clark"), and the
     source from page furniture or the URL footer, which NYT PDFs usually
     print.
   - Handle a `refusal` stop reason and keep server-side fallbacks on.
   - A failed import leaves the draft marked as failed, with the error and a
     Retry button.
   - Rough cost: one request per recipe of 1–4 pages, a few cents each on
     Opus 5.5. A cheaper model can be set with `COOKBOOK_MODEL`.
   - Imports run one at a time in the background. A batch of tens of PDFs
     takes a few minutes, and each draft shows its own status (queued,
     reading, ready to review, failed) in Needs review. No separate progress
     view is needed.
4. The draft shows up under **Needs review**, with the form already filled in
   and the PDF beside it, or below it on a phone. She fixes anything wrong
   and saves.
5. **Duplicate check:** if the title and cook match an existing recipe, the
   review screen warns her and links to the existing one.

### Photos

- A recipe can have any number of photos. Upload them from the editor or the
  recipe page, including straight from a phone camera. They can be put in
  order and deleted, and the first one is the cover.
- On upload the server:
  - decodes JPEG, PNG or WebP;
  - turns the image upright according to its EXIF orientation;
  - shrinks it to fit 2000px on the long side and saves it as JPEG;
  - removes EXIF data, including GPS location;
  - makes a thumbnail about 600px wide for cards.
- iPhones usually convert HEIC photos to JPEG when uploading through a
  browser. If one still arrives as HEIC, the upload is rejected with a clear
  message; v1 does not convert HEIC.
- Imported drafts have no photo. Pulling the photo out of the PDF is listed
  under Future.

### URL (secondary)

The server fetches the page and reads its `application/ld+json` Recipe, which
needs no AI call. If the page has none, it falls back to Claude on the page
text. NYT Cooking itself is paywalled, so this path is for other sites.

### Manual

A blank form.

## Browsing and search

- **Home:** a search box, a random recipe for ideas, the five newest recipes,
  and every tag.
- **Recipes** (`/recipes`): a search box, filter chips (Cook, Tag, Source) and
  a grid of cards. Each card shows the photo or a placeholder, the title and the cook.
  - Each card also shows its star rating.
  - Sort by recently added (the default), A–Z, cook, or rating.
  - A filter for minimum rating (for example 4★ and up), and one for
    "not rated yet".
- **Search:** FTS5 with prefix matching ("chick" finds "chickpea"), combined
  with the filters using AND. Matches in the title and the cook's name rank
  first.
- **Cook page:** `/cooks/{author_key}` lists every recipe by that cook. This
  is the start of "more by this cook".
- **Tags:** free-form, with suggestions from existing tags as she types.
- **Needs review:** drafts and failed imports, with a count in the header.

## Recipe page

- The title and **"By {cook} · {source}"** at the top, and the cook's name
  links to the cook page.
- The cover photo, and a gallery when there is more than one.
- The star rating, which can be set with one tap without opening the editor.
- Yield and times, ingredients, numbered steps, and then her notes in a
  separate box **below** the recipe.
- Links to the original PDF and the original URL.
- **Keep screen on** toggle, using the Screen Wake Lock API.
- A print stylesheet.
- Edit and Delete. A deleted recipe can be undone for 30 days.

## Editing

One form for review and editing, with these fields:

- title, cook(s), source, URL, description, yield and times
- ingredients and steps, each as a textarea with one line per item
- tags, notes, rating and photos

It saves the whole document and updates `updated_at`. There is no version
history in v1, but the original PDF stays as the reference.

## Auth

- OIDC login against Pocket ID, using `coreos/go-oidc`. Who can log in is
  decided by the `household` group on the Pocket ID client, as it is for
  Mealie today.
- Everyone who logs in can do everything. `added_by` is recorded, but it is
  never shown in place of the cook.
- Session: a signed, HttpOnly cookie.
- **API tokens** for other tools: `COOKBOOK_API_TOKENS` holds read-only
  bearer tokens.

## HTTP API

The routes are for logged-in users unless a token is noted.

| Method & path | Purpose |
|---|---|
| `GET /api/recipes?q=&cook=&tag=&source=&min_rating=` | Search; returns summaries |
| `GET /api/recipes/{id}` | A full schema.org Recipe JSON (read tokens accepted) |
| `GET /api/cooks` | Cooks with recipe counts |
| `POST /api/import` (multipart PDFs, or `url=`) | Creates drafts; returns their ids |
| `PUT /api/recipes/{id}` | Save |
| `PUT /api/recipes/{id}/rating` | Set or clear the rating |
| `POST /api/recipes/{id}/photos` (multipart) | Add photos |
| `PUT /api/recipes/{id}/photos` | Reorder photos (a list of ids) |
| `DELETE /api/photos/{id}` | Remove a photo |
| `DELETE /api/recipes/{id}` | Delete |
| `GET /export.zip` | Every recipe as JSON, plus photos and originals (read tokens accepted) |
| `GET /healthz` | Health check |

## Operations

- A single Go binary and a container image built by GitHub Actions and
  pushed to GHCR, set up the way zimsync is. The repo is `jdinthe/cookbook`.
- Config, all through environment variables:
  - `COOKBOOK_DATA=/data`
  - `COOKBOOK_BASE_URL`
  - `COOKBOOK_OIDC_ISSUER`, `COOKBOOK_OIDC_CLIENT_ID` and
    `COOKBOOK_OIDC_CLIENT_SECRET`
  - `ANTHROPIC_API_KEY`
  - `COOKBOOK_MODEL`
  - `COOKBOOK_API_TOKENS`
  - `COOKBOOK_LISTEN=:8080`
- `cookbook backup <path>` writes a consistent copy of the database with
  `VACUUM INTO`. `backup.sh` calls it in place of the Mealie Python
  one-liner, and `/data/photos` and `/data/originals` are backed up as plain
  files.
- Runs on crystarium on the `proxy` network, and Caddy's `@cookbook` rule
  points to it. Secrets go in `/etc/cookbook/.env`.
- **Moving off Mealie:** a one-time `cookbook import-mealie` reads any
  recipes already in Mealie through its API. It is only needed if she has
  added recipes there by then.

## Milestones

1. **Core:** the store, schema, FTS, the recipe page, the edit form, manual
   entry, rating, photos, and auth.
2. **PDF import:** upload, drafts, the Claude extraction, Needs review, and
   the duplicate warning.
3. **Polish:** filters, cook pages, tags, the phone layout, wake lock and
   print.
4. **Ops:** backup, export, API tokens, URL import, and deployment in place
   of Mealie.

## Decided

- Rating: 1–5 stars, set by anyone in the household.
- Photos: yes, several per recipe. She doesn't mind either way, but they
  stay in.
- Notes go below the recipe.
- The backlog is tens of PDFs, so a simple queue is enough.

## Future

- Pull the photo out of the PDF automatically when there is one, using
  `pdfimages` from poppler-utils in the image, and offer it as the cover.

- **More by this cook,** with more depth: a cook profile with a photo and a
  link to their NYT page, and suggestions on the recipe page.
- A shopping-list tool that reads the `/api` JSON.
- Optional ingredient parsing, which would make scaling possible later.
- Collections ("Thanksgiving") and a log of when she made a recipe.
