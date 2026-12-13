Low-risk rules from this week's promotion. They are accepted already: the cairn bot merges this PR once validate passes and tags a release. Retire one later with `/retire <RULE-ID> reason: <text>` on the expert PR.

- `proposals/stream-rows.md`: new GO5, recommended in `teams/backend/go.md`. Stream rows; never load a whole file. Supported by project:api.
- `proposals/error-codes.md`: new API1, reference in `projects/api/errors.md`. Errors carry a stable code. Supported by project:api.
- `proposals/buffer-4-kb.md`: new APB1, recommended in `projects/api/conventions.md`. Keep the default writer buffer at 4 KB; larger ones hurt small writes. Supported by project:api.
