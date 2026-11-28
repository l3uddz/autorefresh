## MODIFIED Requirements

### Requirement: Live wrong match result

For a matched movie, `mismatch` SHALL give the result of the wrong movie match rule for the live file paths and external IDs: `result` is `mismatched`, `confirmed` for a mismatched movie whose GUID and path IDs equal its confirmation, `agrees`, `undecided`, or `no-path-ids`. `sources` SHALL list each compared source as `{source, path, plex}` in the order `tmdb`, `imdb`, `tvdb`, and SHALL be `[]` when none is compared. It SHALL send no extra request.

#### Scenario: Wrong match

- **WHEN** the live movie has a path that names `{tmdb-100}` and Plex lists `tmdb://200`
- **THEN** `mismatch` is `{"result":"mismatched","sources":[{"source":"tmdb","path":"100","plex":["200"]}]}`

#### Scenario: No path ID

- **WHEN** the live movie paths name no ID
- **THEN** `mismatch` is `{"result":"no-path-ids","sources":[]}`

#### Scenario: Show or unmatched movie

- **WHEN** the item is a show, or a movie with a `local://` GUID
- **THEN** the answer has no `mismatch`

#### Scenario: Several compared sources

- **WHEN** the live movie path names `{imdb-tt5}` and `{tmdb-100}`, and Plex lists `imdb://tt6` and `tmdb://200`
- **THEN** `sources` lists `tmdb` first and then `imdb`

#### Scenario: Confirmed match

- **WHEN** the live movie has a path that names `{imdb-tt13444014}`, Plex lists `imdb://tt2183014`, and the GUID and path IDs equal the confirmation of the movie
- **THEN** `mismatch` is `{"result":"confirmed","sources":[{"source":"imdb","path":"tt13444014","plex":["tt2183014"]}]}`
