## MODIFIED Requirements

### Requirement: Refresh now runs the automatic fix match for a mismatched movie

When refreshing a cached movie with the reason `mismatched` and `mismatched` not ignored, autorefresh SHALL read the movie from Plex first. If Plex shows it without a GUID or no longer mismatched, it SHALL send a plain refresh without a search. Otherwise it SHALL run automatic fix match with those paths, record the decision, and apply and follow up a pick whose GUID differs from the current match. A decision without such a pick SHALL give a plain refresh.

#### Scenario: Mismatched movie with a pick

- **GIVEN** a cached movie with the reason `mismatched`, matched to `plex://movie/200`, whose path names `{tmdb-100}`
- **AND** the search of `tmdb-100` finds one candidate, `plex://movie/100`
- **WHEN** the user refreshes it
- **THEN** Plex gets the match request to `plex://movie/100` and then a refresh request
- **AND** the history has an automatic decision that belongs to no run and an accepted manual match request
- **AND** the action reports the applied match

#### Scenario: Pick is the current match

- **GIVEN** a cached movie with the reason `mismatched`, matched to `plex://movie/100`
- **WHEN** the user refreshes it and the decision picks `plex://movie/100`
- **THEN** autorefresh records the decision, saves a confirmation of `plex://movie/100` with the searched path IDs, logs `Skipped fix match` with the reason `already matched`, and sends only the plain refresh
- **AND** when `mismatched` was its only reason, the check after the refresh removes the row and records a completed event

#### Scenario: No pick

- **GIVEN** a cached movie with the reason `mismatched` whose folder ID searches find two different candidates
- **WHEN** the user refreshes it
- **THEN** autorefresh records the decision with its conflict, saves no confirmation, and sends only the plain refresh

#### Scenario: Movie no longer mismatched in Plex

- **GIVEN** a cached movie with the stored reason `mismatched`, but Plex now lists an external ID that agrees with its path
- **WHEN** the user refreshes it
- **THEN** autorefresh runs no match search, records no match decision, and sends only the plain refresh

#### Scenario: Mismatched is ignored

- **GIVEN** `mismatched` is in `ignore-reasons`
- **WHEN** the user refreshes a movie with the reason `mismatched`
- **THEN** autorefresh runs no match search, records no decision, and sends only the refresh

#### Scenario: A check confirms the fix

- **GIVEN** Plex accepted the match of a mismatched movie whose only reason is `mismatched`
- **WHEN** a check shows the GUID of the pick and an external ID that agrees with the path
- **THEN** autorefresh removes the row and records a completed event

### Requirement: A check saves a wrong match

Each metadata read of a check of a movie SHALL ask for its external IDs with `includeGuids=1`. The check SHALL save `mismatched` by the rules of a library read: it sets or clears the reason when a source can be compared, clears it for a confirmed match, and keeps the earlier value when the paths name IDs that no source can compare. The check SHALL send no extra request for this.

#### Scenario: A manual match corrects a wrong match

- **GIVEN** a cached movie whose only reason is `mismatched`, with a path that names `{tmdb-100}`
- **WHEN** the user applies a candidate and the first check reads `tmdb://100` among the external IDs
- **THEN** autorefresh removes the row, records a completed event, and makes no second check

#### Scenario: A refresh keeps a wrong match

- **GIVEN** a cached movie with the reasons `mismatched` and `no-summary`
- **WHEN** the fix match search of a manual refresh finds no candidate, and the plain refresh and its checks find a summary but Plex still lists `tmdb://200` for a path that names `{tmdb-100}`
- **THEN** the row keeps only `mismatched`

#### Scenario: A check cannot compare

- **GIVEN** a cached movie with the reason `mismatched`
- **WHEN** a check reads the movie without an external ID of any path source
- **THEN** the row keeps `mismatched`

#### Scenario: A check honours a confirmation

- **GIVEN** a cached movie whose only reason is `mismatched`, matched to `plex://movie/50f4`, and a confirmation of `plex://movie/50f4` with its path IDs
- **WHEN** a check reads the movie with that GUID, the same path IDs, and an IMDb ID that differs from the path
- **THEN** autorefresh removes the row and records a completed event

## ADDED Requirements

### Requirement: Confirmation of a match

Autorefresh SHALL save a confirmation of a movie, the GUID of its match and its sorted path IDs, when Refresh now picks the current match of a mismatched movie, or when a check after an accepted match reads the GUID of that match. A movie keeps one confirmation, which a newer one replaces. It SHALL outlive the cache row of the movie, go with its library, and send no Plex or TMDB request.

#### Scenario: Refresh now confirms the current match

- **GIVEN** a mismatched movie matched to `plex://movie/50f4` whose path names `{imdb-tt13444014}`
- **WHEN** the search of `imdb-tt13444014` in Refresh now finds `plex://movie/50f4`
- **THEN** autorefresh saves a confirmation of `plex://movie/50f4` with `imdb-tt13444014`

#### Scenario: A hand match to the current match

- **GIVEN** a mismatched movie matched to `plex://movie/50f4`
- **WHEN** the user applies the candidate `plex://movie/50f4` in Fix match, and a check reads that GUID
- **THEN** autorefresh saves a confirmation of `plex://movie/50f4` with the path IDs that the check read

#### Scenario: Path ID unknown to Plex and TMDB

- **GIVEN** a mismatched movie whose path names `{imdb-tt2326834}`, which neither Plex nor TMDB knows
- **WHEN** the user refreshes it, and the decision has no pick
- **THEN** autorefresh saves no confirmation, and the movie keeps `mismatched`
- **WHEN** the user then applies a candidate in the Fix match dialog, and a check reads its GUID
- **THEN** autorefresh saves a confirmation, and the movie no longer has `mismatched`

#### Scenario: Fixed movie stays fixed

- **GIVEN** a confirmed movie that a check moved to Fixed
- **WHEN** a later read lists it with the same GUID and path IDs
- **THEN** the read adds no row for it

#### Scenario: Check without the GUID of the match

- **WHEN** a check after an accepted match reads another GUID
- **THEN** autorefresh saves no confirmation
