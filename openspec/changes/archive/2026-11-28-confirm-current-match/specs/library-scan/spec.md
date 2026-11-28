## MODIFIED Requirements

### Requirement: Wrong movie match

A matched movie SHALL be `mismatched` when a source can be compared, no compared source agrees, and its match is not confirmed. Path IDs SHALL come from the file paths of the movie by the rules of fix match path IDs. Plex IDs SHALL be the `imdb://`, `tmdb://`, and `tvdb://` external IDs of the listing. A source SHALL be compared when the paths name one ID of it and Plex lists at least one ID of it. A compared source SHALL agree when Plex lists the path ID.

#### Scenario: TMDB ID differs

- **WHEN** the file path of a matched movie names `{tmdb-100}` and Plex lists `tmdb://200` and `imdb://tt1`
- **THEN** the movie is `mismatched`

#### Scenario: One source agrees

- **WHEN** the file path names `{tmdb-100}` and `{imdb-tt5}`, and Plex lists `tmdb://100` and `imdb://tt6`
- **THEN** the movie is not `mismatched`

#### Scenario: IDs are written differently

- **WHEN** the file path names `{tmdb-0100}` or `[IMDB-TT0115097]`, and Plex lists `tmdb://100` or `imdb://tt0115097`
- **THEN** the IDs agree, because both sides are read by the same ID rules

#### Scenario: Other Plex IDs

- **WHEN** Plex lists `plex://movie/5d77`, `imdbid://tt9`, or `tt9` without a scheme beside `tmdb://200`, and the path names `{imdb-tt1}` and `{tmdb-100}`
- **THEN** only `tmdb` is compared, because a Plex ID counts only with the scheme `imdb://`, `tmdb://`, or `tvdb://`, and the movie is `mismatched`

#### Scenario: Malformed Plex ID

- **WHEN** Plex lists `tmdb://-100` or `tmdb:///100`, and the path names `{tmdb-100}`
- **THEN** that Plex ID counts as no `tmdb` ID

#### Scenario: Duplicate Plex IDs

- **WHEN** Plex lists `tmdb://0200` and `tmdb://200`
- **THEN** the Plex IDs of `tmdb` are the one value `200`

#### Scenario: No path ID

- **WHEN** the file paths of a matched movie name no ID
- **THEN** the movie is not `mismatched`

#### Scenario: Unmatched movie

- **WHEN** a listed movie has a `local://` GUID
- **THEN** it gets `unmatched` and not `mismatched`

## ADDED Requirements

### Requirement: A confirmed match is not mismatched

A matched movie whose GUID and path IDs equal its confirmation (see `manual-actions`) SHALL not be `mismatched`, also when no compared source agrees. A read SHALL then add no `mismatched` reason, and SHALL clear it on a cached row.

#### Scenario: Confirmed match

- **GIVEN** a confirmation of `plex://movie/50f4` with the path IDs `imdb-tt13444014`
- **WHEN** a read lists the movie matched to `plex://movie/50f4`, with a file that names `{imdb-tt13444014}` and with `imdb://tt2183014`
- **THEN** the movie is not `mismatched`

#### Scenario: Match changed after the confirmation

- **GIVEN** a confirmation of `plex://movie/50f4` with the path IDs `imdb-tt13444014`
- **WHEN** a read lists the movie matched to `plex://movie/9a1c` with the same file and `imdb://tt5`
- **THEN** the movie is `mismatched`

#### Scenario: Path IDs changed after the confirmation

- **GIVEN** a confirmation of `plex://movie/50f4` with the path IDs `imdb-tt13444014`
- **WHEN** a read lists the movie matched to `plex://movie/50f4` with a file that names `{imdb-tt7}` and with `imdb://tt2183014`
- **THEN** the movie is `mismatched`
