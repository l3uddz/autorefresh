-- The match of a movie that Plex confirmed for the IDs in its paths: the GUID
-- of the match and the sorted path IDs ("source-value", joined by a newline).
-- A row belongs to the library and not to the item, so it outlives the item
-- row of a fixed movie, and goes with its library.
CREATE TABLE match_confirmation (
    server TEXT NOT NULL,
    section TEXT NOT NULL,
    rating_key TEXT NOT NULL,
    guid TEXT NOT NULL,
    path_ids TEXT NOT NULL,
    at INTEGER NOT NULL,
    PRIMARY KEY (server, rating_key),
    FOREIGN KEY (server, section) REFERENCES library (server, section) ON DELETE CASCADE
);
CREATE INDEX match_confirmation_section ON match_confirmation (server, section);
