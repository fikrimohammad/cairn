## Proposals

Decide each one: edit its `status`, or comment `/accept <slug>`, `/reject <slug> reason: …` or `/defer <slug> until: YYYY-MM-DD`.

- `proposals/refund-before-notify.md`: new GO6, recommended in `teams/backend/go.md`. Build the notification before moving money. Supported by project:api. High risk: topic is money.
- `proposals/indent-with-tabs.md`: new ST1, recommended in `teams/backend/style.md`. Indent with tabs. Supported by project:api. High risk: type is open_contradiction.
- `proposals/indent-with-tabs-2.md`: new ST2, recommended in `teams/backend/style.md`. Indent with four spaces. Supported by project:web. High risk: type is open_contradiction.
- `proposals/wrap-errors-once.md`: change GO1, recommended in `teams/backend/go.md`. Wrap an error once, where it is first returned. Supported by project:api. High risk: kind is change.
- `proposals/company-rule-one.md`: new KP3, mandatory in `company/knowledge-precedence.md`. Company rule one. Supported by project:api. High risk: tier is mandatory; target is under company/.

## Waiting for next week

Over this PR's cap of 5; proposed again next week.

- `proposals/company-rule-two.md`: new KP4, mandatory in `company/knowledge-precedence.md`. Company rule two. Supported by project:api.
- `proposals/company-rule-three.md`: new KP5, mandatory in `company/knowledge-precedence.md`. Company rule three. Supported by project:api.

## Auto-accepted this week

Merged by the bot in the auto PR. Retire one with `/retire <RULE-ID> reason: <text>` here.

- `proposals/stream-rows.md`: new GO5, recommended in `teams/backend/go.md`. Stream rows; never load a whole file. Supported by project:api.
- `proposals/error-codes.md`: new API1, reference in `projects/api/errors.md`. Errors carry a stable code. Supported by project:api.
- `proposals/buffer-4-kb.md`: new APB1, recommended in `projects/api/conventions.md`. Keep the default writer buffer at 4 KB; larger ones hurt small writes. Supported by project:api.

## Due for review

Mandatory rules past `review_by`: re-confirm by bumping `review_by`, or change or retire the rule, by editing it in this PR.

- `company/knowledge-precedence.md`: review_by 2027-06-04 (KP1, KP2)

## Not proposed

Every other digest item, with the summarizer's reason.

- Retire a ghost (new_rule): retire of "ZZ9", which is no rule; Obsolete.
- Nowhere (new_rule): no valid target ("docs/notes.md"); Stated as binding.
- Unknown project (new_rule): no such team or project ("projects/web/build.md"); Stated as binding.
- Specific wins (already_covered): KP1 says it. Covered by company/knowledge-precedence.md KP1.
- Run the tests (habit): The agent's own practice.
