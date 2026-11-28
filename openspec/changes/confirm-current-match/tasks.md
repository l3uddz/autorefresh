# Tasks

## 1. Store: the confirmation table

Commit: `feat(store): keep confirmations of movie matches`

- [x] 1.1 Add migration 20 with the table `match_confirmation` of the design, and `SaveConfirmation`, `Confirmations`, and `Confirmation` with the type `store.Confirmation` (GUID and sorted path IDs).
- [x] 1.2 Add store tests: an upsert that replaces the older row, the rows of one section, a row that outlives the deletion of its item row, a row that goes with its library, and the migration on an older database.

## 2. Refresher: save and honour a confirmation

Commit: `fix(refresher): stop flagging a match that Plex confirmed`

- [x] 2.1 Add the result `WrongMatchConfirmed` and `ConfirmedMatch`. Pass the confirmation to `flagWrongMatch` from `listedRows` (loaded once for each read of a movie library) and from `checkHeld`.
- [x] 2.2 Save a confirmation in `manualMatch` when the pick is the current match (`already matched`), and through `ApplyCheck` when a check after an accepted match reads the GUID of the match and has path IDs.
- [x] 2.3 Keep every function at a cognitive complexity of 15 or less.
- [x] 2.4 Add tests:
  - Refresh now of a mismatched movie whose only reason is `mismatched`, whose search picks the current match: one confirmation, a plain refresh, and a check that moves the movie to Fixed;
  - a later read with the same GUID and path IDs adds no row;
  - a read with another GUID, or with other path IDs, flags the movie again;
  - a hand match to the current GUID, whose check saves a confirmation;
  - a movie whose decision has no pick, and whose later hand match to another GUID saves a confirmation and clears `mismatched`;
  - a decision without a pick, which saves none;
  - a check without the GUID of the match, or without files, which saves none;
  - a run match whose check saves a confirmation.

## 3. API: the confirmed live result

Commit: `feat(web): report a confirmed match in the live view`

- [x] 3.1 Read the confirmation in `liveMismatch` and give the result `confirmed`. Add tests for `confirmed`, and for a confirmation of another GUID that keeps `mismatched`.

## 4. Dashboard: show a confirmed match

Commit: `feat(web): show a match that Plex confirmed`

- [x] 4.1 Add `confirmed` to the `mismatch` result type, and in `wrongmatch.tsx` the info `Banner` "Plex confirmed this match for the IDs in its paths" with the source lines. Use Astryx components only.
- [x] 4.2 Add Vitest tests for the note and for the warning, which shows only for `mismatched`.

## 5. Documentation

Commit: `docs(readme): describe confirmed movie matches`

- [ ] 5.1 In `README.md`, replace "When the pick is the current match … you fix the ID in the path" with the confirmation, say that a hand Fix match to the current match confirms it, and add migration 20 to the upgrade and rollback section (`DROP TABLE match_confirmation;` and the version 20 record, newest first). Update the `internal/store`, `internal/refresher`, `internal/web`, and `web/` rows of `AGENTS.md`.

## 6. Checks

- [ ] 6.1 Run the CI sequence of AGENTS.md: `mise run vendor`, `mise run test`, `mise run lint`, `mise run web-install`, `mise run web-lint`, `mise run web-test`, and `mise run test-webui`. Then run `pnpm exec astryx doctor --built .` in `web/` and `openspec validate --all --strict`.
