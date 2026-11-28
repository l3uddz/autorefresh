# Design

## Context

The wrong movie match rule (`CompareMovieIDs`) compares the path IDs of a movie with the external IDs that Plex lists. A movie is `mismatched` when a source can be compared and no compared source agrees. It runs in three places:

- library reads (`listedRows` → `flagWrongMatch`);
- the checks after a request (`checkHeld` → `flagWrongMatch`);
- the live Plex view of the dashboard (`liveMismatch` in `internal/web`).

Refresh now of a mismatched movie runs the automatic fix match with the path IDs (`manualMatch`). When the pick is the current GUID, `matchLost` answers `already matched`, and Refresh now sends only a refresh. The pick shows that Plex resolves the path ID to the current match. The flag then comes back on every read anyway, because the rule sees only the IDs.

Live probes confirmed that this evidence holds. Plex resolves the path ID also when the search runs against an unrelated item, and returns nothing for a made-up ID. The current match therefore really is the movie that the path names.

## Goals / Non-Goals

**Goals:**

- Keep the evidence that Plex resolves the path IDs to the current match, and honour it wherever the rule runs.
- Void the evidence when the match or the path IDs change.
- Keep a fixed movie out of Attention after its row leaves the cache.

**Non-Goals:**

- No TMDB lookup in reads (see proposal).
- No match or search of a mismatched movie in runs.
- No change of the ID comparison itself.

## Decisions

### The confirmation

Migration 20 adds this table:

```sql
CREATE TABLE match_confirmation (
    server TEXT NOT NULL,
    section TEXT NOT NULL,
    rating_key TEXT NOT NULL,
    guid TEXT NOT NULL,
    path_ids TEXT NOT NULL, -- sorted "source-value" IDs, joined by "\n"
    at INTEGER NOT NULL,
    PRIMARY KEY (server, rating_key),
    FOREIGN KEY (server, section) REFERENCES library (server, section) ON DELETE CASCADE
);
CREATE INDEX match_confirmation_section ON match_confirmation (server, section);
```

The row belongs to the library and not to the item. A confirmed movie whose only reason was `mismatched` completes, and its item row is deleted. The next read must still know the confirmation, or it would flag the movie again and add a new row. The foreign key removes the rows with the library, and so with the pruning of servers and sections.

The store adds three methods:

- `SaveConfirmation(ctx, server, section, key, c Confirmation, at)` upserts the row, with the IDs sorted. A newer confirmation replaces the older one. A missing library is a no-op.
- `Confirmations(ctx, server, section)` returns a map by rating key, for a read.
- `Confirmation(ctx, server, key)` returns the row of one movie, for a check and for the live view. A movie without one gets the zero `Confirmation`.

`ApplyCheck(server, it, at, runID, obs, confirm)` also takes the confirmation of a check and saves it in its transaction after its yield and row guard. A zero `confirm` saves nothing.

`Confirmation.Equal(guid, ids)` compares a confirmation with a match and sorted path IDs. The zero `Confirmation` confirms nothing.

Alternative: a column on `item`. It would be lost with the row of a fixed movie, so a separate table is needed.

### The comparison with a confirmation

`refresher` adds the result `WrongMatchConfirmed` and one function, `ConfirmedMatch(wm WrongMatch, guid string, files []string, c store.Confirmation) WrongMatch`. It turns a `mismatched` result into `confirmed` when `c.GUID == guid` and `c.IDs` equals the sorted path IDs of `files`. The sorted path IDs are the sorted `source-value` texts of the path IDs (`idTitles`), the same set as the match state of Refresh now. Every other result stays as it is. `confirmed` sets no `mismatched` reason and no `Keep`. So a read or a check clears a stored `mismatched` value, and a new row gets none.

- **Reads.** `readLibrary` loads `Confirmations` once for each read of a movie library before `listedRows`. `listedRows` passes the confirmation of each listed movie to `flagWrongMatch`. This is one database query for each read.
- **Checks.** `checkHeld` of a movie honours the confirmation that it saves itself (see below), or else reads its stored `Confirmation` after it reads the live item. It adds one query for each such check of a movie.
- **Live view.** `liveMismatch` reads `Confirmation` from the store only for a `mismatched` result and calls `ConfirmedMatch`. The handler holds no transaction across the Plex request.
- **Match state of Refresh now.** `matchState.lost` keeps the plain comparison, because a confirmed movie no longer has the reason `mismatched` and so never reaches it.

### Saving a confirmation

- **Refresh now picks the current match.** `matchLost` returns `already matched` when the pick is `state.guid`. Then `manualMatch` saves a confirmation with `state.guid` and `state.ids` before it returns nil for the plain refresh. The check after the refresh then honours it. A movie whose only reason was `mismatched` moves to Fixed.
- **A check after an accepted match reads the GUID of the match.** This is the existing branch of `checkHeld` where `fu.guid != ""` and `live.GUID == fu.guid`. It honours a confirmation with `fu.guid` and the path IDs of `live.Files`, and passes it to `ApplyCheck`, which saves it in the transaction of the check after its guard. So a check that yields, or finds no row, saves none, like its result. It covers the match of a run, the pick that Refresh now applies, and a hand Fix match, also one to the current GUID. A check without path IDs, also one without files, saves none, because nothing can be confirmed. Only a check of a movie saves one (`checkConfirmation`).
- **A failed save.** A failed save of a confirmation is a store error (`ErrStore`), as for every other save of the follow-up. A canceled context stays the error of the context.

The decision log and the history do not change. The decision event already shows the pick and the searches that confirmed it.

### Dashboard

- `internal/web`: `mismatch.result` can be `confirmed`, with the compared sources.
- `web/src/wrongmatch.tsx`: for `confirmed`, it shows an info `Banner`, "Plex confirmed this match for the IDs in its paths", with the same source lines. It shows the warning only for `mismatched`. It uses Astryx components only.

## Load on Plex and TMDB

- No new Plex or TMDB request. Refresh now and the checks already make the reads and searches that give the evidence.
- The database gets one query for each read of a movie library, one for each check of a movie, and one for each live view. It gets one upsert for each confirmation.

## Risks / Trade-offs

- [Risk] A hand Fix match to a wrong candidate is confirmed, so the warning goes away for that wrong match. → The user chose the match. A new match or new path IDs void the confirmation. The proposal names this as a decision for the maintainer.
- [Risk] Plex's search resolves a path ID wrongly. → Autorefresh already trusts the same search to pick a match. The confirmation adds no new trust.
- [Trade-off] A confirmed movie whose only reason was `mismatched` gets a `completed` event credited to the refresh. Nothing was rematched, but the history keeps the decision that shows why.
- [Trade-off] The confirmation of an item that Plex deleted stays until its library is pruned. Each row is small, and a new item has a new rating key.
