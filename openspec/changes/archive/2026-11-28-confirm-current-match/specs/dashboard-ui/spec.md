## ADDED Requirements

### Requirement: Confirmed match in the item detail

When the live Plex view of a movie reports the result `confirmed`, the item detail SHALL show an info note "Plex confirmed this match for the IDs in its paths", with each compared source as for a wrong match, and no wrong match warning.

#### Scenario: Confirmed movie

- **WHEN** the live view gives `mismatch` with the result `confirmed` and the source `imdb`, path `tt13444014`, and Plex `tt2183014`
- **THEN** the detail shows the note with the line "IMDb: path tt13444014, Plex tt2183014", and no wrong match warning
