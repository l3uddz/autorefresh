# Proposal

## Why

Many movies keep the reason `mismatched` after Refresh now, although their match is right. Their file paths name an IMDb ID that differs from the IMDb ID that Plex lists. The two IDs are aliases of one film. For example, a path names `{imdb-tt13444014}` and Plex lists `imdb://tt2183014`. Plex's own search for the path ID finds the current match. So Refresh now keeps the match and sends only a refresh. Its check, and every later read, then compare the IDs again and flag the movie again. The movie stays in Attention as "Needs a manual fix". A hand Fix match to the same candidate does not help either. Issue #169 describes this.

Live probes on the user's server showed the following:

- 11 of 16 recent Refresh now actions show this pattern.
- Plex resolves the path ID even when the search runs against an unrelated item, and finds nothing for a made-up ID. So the search result is real evidence, not a fallback to the title of the item.
- TMDB has no entry for 6 of 7 such path IMDb IDs. A comparison through TMDB alone would not clear them.

## What Changes

- **Confirmation.** A confirmation of a match is the Plex GUID of the match and the sorted path IDs of the movie. Autorefresh saves one per movie in two cases:
  - The automatic fix match of Refresh now picks the current match of a mismatched movie. The fix match searches the path IDs, with its TMDB fallback when Plex finds nothing for an IMDb or TVDB ID.
  - A check after an accepted match reads the GUID of that match. This covers the match of a run, the pick that Refresh now applies, and a hand Fix match, also one to the current match.
- **Its effect.** A matched movie whose GUID and path IDs equal its confirmation is not `mismatched`, even when no compared source agrees. Library reads, the checks, and the live Plex view of the dashboard follow this rule. A change of the match or of the path IDs voids the confirmation. A confirmed movie whose only reason was `mismatched` moves to Fixed at the next check or read.
- **API.** The live wrong match result of the API can be `confirmed`.
- **Dashboard.** The item detail shows "Plex confirmed this match for the IDs in its paths" in place of the wrong match warning.
- **Unchanged cases.** A movie whose path ID neither Plex nor TMDB knows keeps `mismatched` after Refresh now, because the fix match finds no pick. A hand Fix match confirms it.

## Non-goals

- No TMDB request during library reads. A comparison of the path IMDb ID through TMDB would cost a request for each mismatched movie on each read, and would clear only one of the seven alias IDs that the probes found. The TMDB fallback of the fix match already runs when Plex finds nothing for a path ID, and its pick counts as a confirmation.
- No automatic match of a mismatched movie in a run. Runs still never search or match a movie because of `mismatched`.
- No rewrite of the path IDs, and no change to how the IDs are compared.
- No new configuration key and no new route.

## Hand Fix matches

A hand Fix match confirms the match that the user applies. The maintainer chose this. A movie whose path ID neither Plex nor TMDB knows keeps `mismatched` after Refresh now, until the user applies a match in the Fix match dialog. The user can also clear a false flag by applying the current match there.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `library-scan`: the wrong movie match rule honours a confirmation.
- `manual-actions`: Refresh now and the checks after a match save a confirmation, and a check honours it.
- `dashboard-api`: the live wrong match result can be `confirmed`.
- `dashboard-ui`: the item detail shows a confirmed match.

## Impact

- Configuration keys: none.
- API routes: none added or removed. The `mismatch` result of `GET /api/item/live` can be `confirmed`.
- Dashboard pages: none added. The item detail shows the confirmation.
- Database: migration 20 adds the table `match_confirmation`. Its rows belong to a library and survive the removal of the item row, so a read does not flag a fixed movie again.
- Code: `internal/store` (the table), `internal/refresher` (saving and honouring a confirmation), `internal/web` (the live result), `web/src` (the text), `README.md`, and `AGENTS.md`.
- Plex and TMDB: no new request.
- GitHub issue: #169.
